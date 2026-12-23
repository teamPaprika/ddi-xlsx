package s3upload

import (
	"bytes"
	"context"
	"crypto/md5"
	"encoding/base64"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func handlerClient(h http.HandlerFunc) *http.Client {
	return &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			rec := httptest.NewRecorder()
			h(rec, r)
			return rec.Result(), nil
		}),
	}
}

func TestPutBytesAndPathStyleSigV4(t *testing.T) {
	var mu sync.Mutex
	var gotPath, gotAuth, gotMD5, gotSHA string
	var gotBody []byte

	hc := handlerClient(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		gotMD5 = r.Header.Get("Content-MD5")
		gotSHA = r.Header.Get("X-Amz-Content-Sha256")
		gotBody, _ = io.ReadAll(r.Body)
		w.WriteHeader(http.StatusOK)
	})

	c, err := NewClient(Config{
		Endpoint:   "https://storage.example.internal",
		Bucket:     "example-bucket",
		Region:     "kr-standard",
		AccessKey:  "AKIA_TEST",
		SecretKey:  "SECRET_TEST",
		PathStyle:  true,
		HTTPClient: hc,
		Now:        func() time.Time { return time.Date(2026, 12, 23, 5, 0, 0, 0, time.UTC) },
	})
	if err != nil {
		t.Fatal(err)
	}

	payload := []byte(`{"studyId":"D0098-2025"}`)
	if err := c.PutBytes(context.Background(), "walla/inbound/D0098-2025/20261223T050000Z_abcd/_MANIFEST.json", payload, "application/json"); err != nil {
		t.Fatalf("PutBytes error: %v", err)
	}

	if gotPath != "/example-bucket/walla/inbound/D0098-2025/20261223T050000Z_abcd/_MANIFEST.json" {
		t.Errorf("gotPath = %q", gotPath)
	}
	if !strings.HasPrefix(gotAuth, "AWS4-HMAC-SHA256 Credential=AKIA_TEST/20261223/kr-standard/s3/aws4_request,") {
		t.Errorf("unexpected Authorization: %q", gotAuth)
	}
	wantMD5 := md5.Sum(payload)
	if gotMD5 != base64.StdEncoding.EncodeToString(wantMD5[:]) {
		t.Errorf("Content-MD5 mismatch: got %q", gotMD5)
	}
	if gotSHA != sha256Hex(payload) {
		t.Errorf("X-Amz-Content-Sha256 mismatch: got %q", gotSHA)
	}
	if !bytes.Equal(gotBody, payload) {
		t.Errorf("body mismatch")
	}
}

func TestVirtualHostedEndpointAlreadyHasBucket(t *testing.T) {
	c, err := NewClient(Config{
		Endpoint:  "https://example-bucket.s3.example.internal",
		Bucket:    "example-bucket",
		AccessKey: "k",
		SecretKey: "s",
	})
	if err != nil {
		t.Fatal(err)
	}
	reqURL, host, uri := c.targetURL("walla/inbound/D0098-2025/t1/_MANIFEST.json", nil)
	if host != "example-bucket.s3.example.internal" {
		t.Errorf("host = %q", host)
	}
	if uri != "/walla/inbound/D0098-2025/t1/_MANIFEST.json" {
		t.Errorf("uri = %q", uri)
	}
	if reqURL != "https://example-bucket.s3.example.internal/walla/inbound/D0098-2025/t1/_MANIFEST.json" {
		t.Errorf("reqURL = %q", reqURL)
	}
}

func TestPutFileMultipart(t *testing.T) {
	var mu sync.Mutex
	var steps []string
	parts := map[string][]byte{}

	hc := handlerClient(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		q := r.URL.Query()
		switch {
		case r.Method == http.MethodPost && q.Has("uploads"):
			steps = append(steps, "init")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`<InitiateMultipartUploadResult><UploadId>up-123</UploadId></InitiateMultipartUploadResult>`))
		case r.Method == http.MethodPut && q.Get("uploadId") == "up-123":
			pn := q.Get("partNumber")
			steps = append(steps, "part-"+pn)
			b, _ := io.ReadAll(r.Body)
			parts[pn] = b
			w.Header().Set("ETag", `"etag-`+pn+`"`)
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodPost && q.Get("uploadId") == "up-123":
			steps = append(steps, "complete")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`<CompleteMultipartUploadResult/>`))
		default:
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.String())
			w.WriteHeader(http.StatusBadRequest)
		}
	})

	dir := t.TempDir()
	fp := filepath.Join(dir, "big.parquet")
	data := bytes.Repeat([]byte("0123456789"), 25) // 250 bytes
	if err := os.WriteFile(fp, data, 0o600); err != nil {
		t.Fatal(err)
	}

	c, err := NewClient(Config{
		Endpoint:           "https://storage.example.internal",
		Bucket:             "example-bucket",
		AccessKey:          "k",
		SecretKey:          "s",
		PathStyle:          true,
		MultipartThreshold: 100,
		PartSize:           100,
		HTTPClient:         hc,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.PutFile(context.Background(), "walla/inbound/D1/T1/data/D1_F01_long.parquet", fp, "application/octet-stream"); err != nil {
		t.Fatalf("PutFile multipart error: %v", err)
	}
	wantSteps := "init,part-1,part-2,part-3,complete"
	if got := strings.Join(steps, ","); got != wantSteps {
		t.Errorf("steps = %q, want %q", got, wantSteps)
	}
	var reassembled []byte
	reassembled = append(reassembled, parts["1"]...)
	reassembled = append(reassembled, parts["2"]...)
	reassembled = append(reassembled, parts["3"]...)
	if !bytes.Equal(reassembled, data) {
		t.Errorf("reassembled length = %d, want %d", len(reassembled), len(data))
	}
}
