package s3upload

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/md5"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	DefaultRegion             = "kr-standard"
	DefaultMultipartThreshold = 32 * 1024 * 1024 // 32 MiB
	DefaultPartSize           = 16 * 1024 * 1024 // 16 MiB
)

// Config holds S3-compatible Ncloud Storage client settings.
type Config struct {
	Endpoint           string
	Bucket             string
	Region             string
	AccessKey          string
	SecretKey          string
	PathStyle          bool
	MultipartThreshold int64
	PartSize           int64
	HTTPClient         *http.Client
	Now                func() time.Time
}

// Client uploads objects to an S3-compatible endpoint (including Ncloud Storage
// virtual-hosted and path-style buckets) using AWS Signature Version 4.
type Client struct {
	endpoint           *url.URL
	bucket             string
	region             string
	accessKey          string
	secretKey          string
	pathStyle          bool
	endpointHasBucket  bool
	multipartThreshold int64
	partSize           int64
	httpClient         *http.Client
	now                func() time.Time
}

// NewClient validates cfg and returns an initialized Client.
func NewClient(cfg Config) (*Client, error) {
	if strings.TrimSpace(cfg.Endpoint) == "" {
		return nil, fmt.Errorf("S3 엔드포인트가 비어 있습니다")
	}
	u, err := url.Parse(strings.TrimRight(strings.TrimSpace(cfg.Endpoint), "/"))
	if err != nil || u.Scheme == "" || u.Host == "" {
		return nil, fmt.Errorf("S3 엔드포인트 URL이 올바르지 않습니다: %q", cfg.Endpoint)
	}
	if strings.TrimSpace(cfg.AccessKey) == "" || strings.TrimSpace(cfg.SecretKey) == "" {
		return nil, fmt.Errorf("S3 인증 키가 설정되지 않았습니다")
	}
	region := strings.TrimSpace(cfg.Region)
	if region == "" {
		region = DefaultRegion
	}
	threshold := cfg.MultipartThreshold
	if threshold <= 0 {
		threshold = DefaultMultipartThreshold
	}
	partSize := cfg.PartSize
	if partSize <= 0 {
		partSize = DefaultPartSize
	}
	hc := cfg.HTTPClient
	if hc == nil {
		hc = &http.Client{Timeout: 10 * time.Minute}
	}
	nowFn := cfg.Now
	if nowFn == nil {
		nowFn = time.Now
	}

	bucket := strings.TrimSpace(cfg.Bucket)
	hostOnly := u.Hostname()
	endpointHasBucket := bucket != "" && strings.HasPrefix(strings.ToLower(hostOnly), strings.ToLower(bucket)+".")

	return &Client{
		endpoint:           u,
		bucket:             bucket,
		region:             region,
		accessKey:          strings.TrimSpace(cfg.AccessKey),
		secretKey:          strings.TrimSpace(cfg.SecretKey),
		pathStyle:          cfg.PathStyle,
		endpointHasBucket:  endpointHasBucket,
		multipartThreshold: threshold,
		partSize:           partSize,
		httpClient:         hc,
		now:                nowFn,
	}, nil
}

// PutBytes uploads an in-memory byte slice as a single PutObject call.
func (c *Client) PutBytes(ctx context.Context, key string, data []byte, contentType string) error {
	md5Sum := md5.Sum(data)
	shaSum := sha256.Sum256(data)
	headers := map[string]string{
		"content-md5": base64.StdEncoding.EncodeToString(md5Sum[:]),
	}
	if contentType != "" {
		headers["content-type"] = contentType
	}
	resp, body, err := c.do(ctx, http.MethodPut, key, nil, data, hex.EncodeToString(shaSum[:]), headers)
	if err != nil {
		return err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("S3 PutObject 실패(%d): %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	return nil
}

// PutFile uploads a file from disk, automatically choosing single PUT or
// multipart upload based on MultipartThreshold.
func (c *Client) PutFile(ctx context.Context, key string, filePath string, contentType string) error {
	f, err := os.Open(filePath)
	if err != nil {
		return err
	}
	defer f.Close()
	stat, err := f.Stat()
	if err != nil {
		return err
	}
	if stat.Size() <= c.multipartThreshold {
		data, err := io.ReadAll(f)
		if err != nil {
			return err
		}
		return c.PutBytes(ctx, key, data, contentType)
	}
	return c.putMultipart(ctx, key, f, stat.Size(), contentType)
}

type initMultipartResult struct {
	UploadID string `xml:"UploadId"`
}

type completeMultipartReq struct {
	XMLName xml.Name       `xml:"CompleteMultipartUpload"`
	Parts   []completePart `xml:"Part"`
}

type completePart struct {
	PartNumber int    `xml:"PartNumber"`
	ETag       string `xml:"ETag"`
}

func (c *Client) putMultipart(ctx context.Context, key string, r io.Reader, totalSize int64, contentType string) error {
	initHeaders := map[string]string{}
	if contentType != "" {
		initHeaders["content-type"] = contentType
	}
	emptyHash := sha256Hex(nil)
	resp, body, err := c.do(ctx, http.MethodPost, key, url.Values{"uploads": {""}}, nil, emptyHash, initHeaders)
	if err != nil {
		return err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("S3 CreateMultipartUpload 실패(%d): %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var initRes initMultipartResult
	if err := xml.Unmarshal(body, &initRes); err != nil || initRes.UploadID == "" {
		return fmt.Errorf("S3 UploadId 파싱 실패: %w (%s)", err, strings.TrimSpace(string(body)))
	}
	uploadID := initRes.UploadID

	var parts []completePart
	buf := make([]byte, c.partSize)
	partNum := 1
	for {
		n, rerr := io.ReadFull(r, buf)
		if rerr == io.EOF {
			break
		}
		if rerr != nil && rerr != io.ErrUnexpectedEOF {
			c.abortBestEffort(ctx, key, uploadID)
			return rerr
		}
		chunk := buf[:n]
		md5Sum := md5.Sum(chunk)
		shaSum := sha256.Sum256(chunk)
		q := url.Values{
			"partNumber": {strconv.Itoa(partNum)},
			"uploadId":   {uploadID},
		}
		pResp, pBody, perr := c.do(ctx, http.MethodPut, key, q, chunk, hex.EncodeToString(shaSum[:]), map[string]string{
			"content-md5": base64.StdEncoding.EncodeToString(md5Sum[:]),
		})
		if perr != nil {
			c.abortBestEffort(ctx, key, uploadID)
			return perr
		}
		if pResp.StatusCode < 200 || pResp.StatusCode >= 300 {
			c.abortBestEffort(ctx, key, uploadID)
			return fmt.Errorf("S3 UploadPart #%d 실패(%d): %s", partNum, pResp.StatusCode, strings.TrimSpace(string(pBody)))
		}
		etag := strings.TrimSpace(pResp.Header.Get("ETag"))
		if etag == "" {
			etag = `"` + hex.EncodeToString(md5Sum[:]) + `"`
		}
		parts = append(parts, completePart{PartNumber: partNum, ETag: etag})
		partNum++
		if rerr == io.ErrUnexpectedEOF {
			break
		}
	}

	payload, err := xml.Marshal(completeMultipartReq{Parts: parts})
	if err != nil {
		c.abortBestEffort(ctx, key, uploadID)
		return err
	}
	cResp, cBody, cerr := c.do(ctx, http.MethodPost, key, url.Values{"uploadId": {uploadID}}, payload, sha256Hex(payload), map[string]string{
		"content-type": "application/xml",
	})
	if cerr != nil {
		c.abortBestEffort(ctx, key, uploadID)
		return cerr
	}
	if cResp.StatusCode < 200 || cResp.StatusCode >= 300 {
		c.abortBestEffort(ctx, key, uploadID)
		return fmt.Errorf("S3 CompleteMultipartUpload 실패(%d): %s", cResp.StatusCode, strings.TrimSpace(string(cBody)))
	}
	return nil
}

// abortBestEffort tries to abort an incomplete multipart upload. Write-only
// credentials may deny DELETE, so errors are intentionally ignored.
func (c *Client) abortBestEffort(ctx context.Context, key, uploadID string) {
	_, _, _ = c.do(ctx, http.MethodDelete, key, url.Values{"uploadId": {uploadID}}, nil, sha256Hex(nil), nil)
}

func (c *Client) targetURL(key string, query url.Values) (reqURL string, host string, canonicalURI string) {
	cleanKey := strings.TrimLeft(key, "/")
	var rawPath string
	switch {
	case c.pathStyle && c.bucket != "":
		rawPath = "/" + c.bucket + "/" + cleanKey
		host = c.endpoint.Host
	case !c.pathStyle && c.bucket != "" && !c.endpointHasBucket:
		rawPath = "/" + cleanKey
		host = c.bucket + "." + c.endpoint.Host
	default:
		// Virtual-hosted endpoint already contains the bucket (e.g.
		// https://example-bucket.s3.example.internal).
		rawPath = "/" + cleanKey
		host = c.endpoint.Host
	}
	canonicalURI = encodeS3Path(rawPath)
	reqURL = c.endpoint.Scheme + "://" + host + canonicalURI
	if len(query) > 0 {
		reqURL += "?" + canonicalQuery(query)
	}
	return reqURL, host, canonicalURI
}

func (c *Client) do(
	ctx context.Context,
	method string,
	key string,
	query url.Values,
	payload []byte,
	payloadHash string,
	extraHeaders map[string]string,
) (*http.Response, []byte, error) {
	reqURL, host, canonicalURI := c.targetURL(key, query)
	var bodyReader io.Reader
	if len(payload) > 0 {
		bodyReader = bytes.NewReader(payload)
	}
	req, err := http.NewRequestWithContext(ctx, method, reqURL, bodyReader)
	if err != nil {
		return nil, nil, err
	}
	req.Host = host
	if len(payload) > 0 {
		req.ContentLength = int64(len(payload))
	}

	now := c.now().UTC()
	amzDate := now.Format("20060102T150405Z")
	dateStamp := now.Format("20060102")

	// Collect headers to sign (lowercase keys).
	signHeaders := map[string]string{
		"host":                 host,
		"x-amz-content-sha256": payloadHash,
		"x-amz-date":           amzDate,
	}
	for k, v := range extraHeaders {
		lk := strings.ToLower(strings.TrimSpace(k))
		if lk == "" || v == "" {
			continue
		}
		req.Header.Set(k, v)
		if lk == "content-md5" || lk == "content-type" || strings.HasPrefix(lk, "x-amz-") {
			signHeaders[lk] = strings.TrimSpace(v)
		}
	}
	req.Header.Set("X-Amz-Date", amzDate)
	req.Header.Set("X-Amz-Content-Sha256", payloadHash)

	authHeader := c.signV4(method, canonicalURI, canonicalQuery(query), signHeaders, payloadHash, amzDate, dateStamp)
	req.Header.Set("Authorization", authHeader)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()
	respBody, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return resp, nil, err
	}
	return resp, respBody, nil
}

func (c *Client) signV4(
	method, canonicalURI, canonicalQS string,
	headers map[string]string,
	payloadHash, amzDate, dateStamp string,
) string {
	keys := make([]string, 0, len(headers))
	for k := range headers {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	var canonHeaders strings.Builder
	for _, k := range keys {
		canonHeaders.WriteString(k)
		canonHeaders.WriteByte(':')
		canonHeaders.WriteString(headers[k])
		canonHeaders.WriteByte('\n')
	}
	signedHeaders := strings.Join(keys, ";")

	canonicalReq := strings.Join([]string{
		method,
		canonicalURI,
		canonicalQS,
		canonHeaders.String(),
		signedHeaders,
		payloadHash,
	}, "\n")

	scope := fmt.Sprintf("%s/%s/s3/aws4_request", dateStamp, c.region)
	stringToSign := strings.Join([]string{
		"AWS4-HMAC-SHA256",
		amzDate,
		scope,
		sha256Hex([]byte(canonicalReq)),
	}, "\n")

	kDate := hmacSHA256([]byte("AWS4"+c.secretKey), dateStamp)
	kRegion := hmacSHA256(kDate, c.region)
	kService := hmacSHA256(kRegion, "s3")
	kSigning := hmacSHA256(kService, "aws4_request")
	signature := hex.EncodeToString(hmacSHA256(kSigning, stringToSign))

	return fmt.Sprintf("AWS4-HMAC-SHA256 Credential=%s/%s, SignedHeaders=%s, Signature=%s",
		c.accessKey, scope, signedHeaders, signature)
}

func hmacSHA256(key []byte, data string) []byte {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(data))
	return mac.Sum(nil)
}

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func encodeS3Path(p string) string {
	segments := strings.Split(p, "/")
	for i, seg := range segments {
		segments[i] = awsURIEncode(seg)
	}
	return strings.Join(segments, "/")
}

func canonicalQuery(q url.Values) string {
	if len(q) == 0 {
		return ""
	}
	keys := make([]string, 0, len(q))
	for k := range q {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var parts []string
	for _, k := range keys {
		vals := append([]string(nil), q[k]...)
		sort.Strings(vals)
		ek := awsURIEncode(k)
		for _, v := range vals {
			parts = append(parts, ek+"="+awsURIEncode(v))
		}
	}
	return strings.Join(parts, "&")
}

func awsURIEncode(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') ||
			c == '-' || c == '_' || c == '.' || c == '~' {
			b.WriteByte(c)
		} else {
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}
