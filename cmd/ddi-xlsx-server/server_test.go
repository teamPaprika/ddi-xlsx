package main

import (
	"bytes"
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/teamPaprika/ddi-xlsx/internal/datapackage"
)

type mockUploader struct {
	mu    sync.Mutex
	order []string
	data  map[string][]byte
}

func newMockUploader() *mockUploader {
	return &mockUploader{data: make(map[string][]byte)}
}

func (m *mockUploader) PutBytes(_ context.Context, key string, data []byte, _ string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.order = append(m.order, key)
	m.data[key] = append([]byte(nil), data...)
	return nil
}

func (m *mockUploader) PutFile(_ context.Context, key string, filePath string, _ string) error {
	b, err := os.ReadFile(filePath)
	if err != nil {
		return err
	}
	return m.PutBytes(context.Background(), key, b, "")
}

const sampleCodebookXML = `<?xml version="1.0" encoding="UTF-8"?>
<codeBook xmlns="ddi:codebook:2_5" version="2.5">
  <stdyDscr>
    <citation>
      <titlStmt>
        <titl>테스트 연구조사</titl>
        <IDNo agency="KOSAC-ID">D0098-2025</IDNo>
      </titlStmt>
    </citation>
    <notes type="KOSAC:TEMPLATE_VERSION">4.2.3</notes>
  </stdyDscr>
  <fileDscr ID="F01">
    <fileTxt>
      <fileName>student.csv</fileName>
      <fileCont>학생</fileCont>
      <fileStrc><recGrp keyvar="V_ID"/></fileStrc>
      <dimensns><caseQnty>2</caseQnty><varQnty>3</varQnty></dimensns>
    </fileTxt>
  </fileDscr>
  <dataDscr>
    <var ID="V_ID" name="resp_id" files="F01"><labl>응답ID</labl><varFormat type="character"/></var>
    <var ID="V_REG" name="region" files="F01"><labl>지역</labl><varFormat type="character"/></var>
    <var ID="V_Q1" name="q1" files="F01"><labl>점수</labl><varFormat type="numeric"/></var>
  </dataDscr>
</codeBook>`

func doReq(t *testing.T, srv *Server, method, target string, body []byte, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	var r io.Reader
	if body != nil {
		r = bytes.NewReader(body)
	}
	req := httptest.NewRequest(method, target, r)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	return rec
}

func uploadFileChunked(t *testing.T, srv *Server, transferID string, meta registerFileReq, content []byte, chunkSize int, headers map[string]string) transferSnapshot {
	t.Helper()
	meta.Size = int64(len(content))
	mb, _ := json.Marshal(meta)
	rec := doReq(t, srv, http.MethodPost, "/ddi-xlsx/api/transfers/"+transferID+"/files", mb, headers)
	if rec.Code != http.StatusCreated {
		t.Fatalf("register file failed (%d): %s", rec.Code, rec.Body.String())
	}
	var reg struct {
		FileKey string `json:"fileKey"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &reg)

	idx := 0
	for off := 0; off < len(content); off += chunkSize {
		end := min(off+chunkSize, len(content))
		crec := doReq(t, srv, http.MethodPut, "/ddi-xlsx/api/transfers/"+transferID+"/files/"+reg.FileKey+"/chunks/"+itoa(idx), content[off:end], headers)
		if crec.Code != http.StatusOK {
			t.Fatalf("put chunk %d failed (%d): %s", idx, crec.Code, crec.Body.String())
		}
		idx++
	}
	doneRec := doReq(t, srv, http.MethodPost, "/ddi-xlsx/api/transfers/"+transferID+"/files/"+reg.FileKey+"/complete", nil, headers)
	if doneRec.Code != http.StatusOK {
		t.Fatalf("complete file failed (%d): %s", doneRec.Code, doneRec.Body.String())
	}
	var snap transferSnapshot
	_ = json.Unmarshal(doneRec.Body.Bytes(), &snap)
	return snap
}

func pollUntilState(t *testing.T, srv *Server, transferID string, headers map[string]string, wantStates ...string) transferSnapshot {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		rec := doReq(t, srv, http.MethodGet, "/ddi-xlsx/api/transfers/"+transferID, nil, headers)
		if rec.Code != http.StatusOK {
			t.Fatalf("poll failed (%d): %s", rec.Code, rec.Body.String())
		}
		var snap transferSnapshot
		_ = json.Unmarshal(rec.Body.Bytes(), &snap)
		for _, ws := range wantStates {
			if snap.State == ws {
				return snap
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for states %v", wantStates)
	return transferSnapshot{}
}

func itoa(n int) string {
	b, _ := json.Marshal(n)
	return string(b)
}

func TestEndToEndChunkedTransferAndAuth(t *testing.T) {
	siteDir := t.TempDir()
	_ = os.WriteFile(filepath.Join(siteDir, "index.html"), []byte("<html>ddi-xlsx docs</html>"), 0o600)

	up := newMockUploader()
	var auditBuf bytes.Buffer
	cfg := Config{
		BasePath:            "/ddi-xlsx",
		SiteDir:             siteDir,
		WorkDir:             t.TempDir(),
		TransferTTL:         time.Hour,
		TargetEnv:           "dev",
		TargetEnvLabel:      "개발 환경",
		S3Bucket:            "example-bucket",
		S3Prefix:            "walla/inbound",
		AllowForceUpload:    true,
		InternalProxySecret: "shared-secret",
		RequireAuthUser:     true,
		MaxChunkBytes:       1024 * 1024,
		MaxFileBytes:        50 * 1024 * 1024,
	}
	srv, err := newServer(cfg, up, nil, &auditBuf)
	if err != nil {
		t.Fatal(err)
	}

	// 1. Public docs work without authentication and never redirect on slash variants.
	submitDir := filepath.Join(siteDir, "docs", "submit")
	_ = os.MkdirAll(submitDir, 0o700)
	_ = os.WriteFile(filepath.Join(submitDir, "index.html"), []byte("<html>submit page</html>"), 0o600)
	for _, tc := range []struct {
		path string
		want string
	}{
		{"/ddi-xlsx", "ddi-xlsx docs"},
		{"/ddi-xlsx/", "ddi-xlsx docs"},
		{"/ddi-xlsx/docs/submit", "submit page"},
		{"/ddi-xlsx/docs/submit/", "submit page"},
		{"/ddi-xlsx/docs/submit/index.html", "submit page"},
	} {
		docRec := doReq(t, srv, http.MethodGet, tc.path, nil, nil)
		if docRec.Code != http.StatusOK || !strings.Contains(docRec.Body.String(), tc.want) {
			t.Fatalf("public docs %s failed (%d, loc=%q): %s", tc.path, docRec.Code, docRec.Header().Get("Location"), docRec.Body.String())
		}
	}

	// 2. Protected API rejects missing secret or missing user.
	if rec := doReq(t, srv, http.MethodPost, "/ddi-xlsx/api/transfers", nil, nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 without secret, got %d", rec.Code)
	}
	if rec := doReq(t, srv, http.MethodPost, "/ddi-xlsx/api/transfers", nil, map[string]string{"X-Internal-Proxy-Secret": "shared-secret"}); rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 without user, got %d", rec.Code)
	}

	authHeaders := map[string]string{
		"X-Internal-Proxy-Secret": "shared-secret",
		"X-Walla-User-Email":      "researcher@example.com",
	}

	// 3. Create transfer session.
	createRec := doReq(t, srv, http.MethodPost, "/ddi-xlsx/api/transfers", nil, authHeaders)
	if createRec.Code != http.StatusCreated {
		t.Fatalf("create transfer failed (%d): %s", createRec.Code, createRec.Body.String())
	}
	var created transferSnapshot
	_ = json.Unmarshal(createRec.Body.Bytes(), &created)

	// 4. Upload codebook XML in small 128-byte chunks.
	cbSnap := uploadFileChunked(t, srv, created.ID, registerFileReq{
		Role: "codebook",
		Name: "D0098-2025.xml",
	}, []byte(sampleCodebookXML), 128, authHeaders)
	if cbSnap.Codebook == nil || cbSnap.Codebook.StudyID != "D0098-2025" || len(cbSnap.Codebook.Files) != 1 {
		t.Fatalf("codebook inspection on complete failed: %+v", cbSnap.Codebook)
	}

	// 5. Upload CSV response data for F01 + QSTN PDF doc.
	csvBytes := []byte("resp_id,region,q1\nR1,01,5\nR2,02,-8\n")
	uploadFileChunked(t, srv, created.ID, registerFileReq{
		Role:   "data",
		Name:   "student.csv",
		FileID: "F01",
		Target: "학생",
	}, csvBytes, 16, authHeaders)
	pdfBytes := []byte("%PDF-1.4 fake survey pdf content")
	uploadFileChunked(t, srv, created.ID, registerFileReq{
		Role:    "doc",
		Name:    "설문지_학생.pdf",
		DocType: "QSTN",
		Target:  "학생",
		Source:  "최종보고서 부록 12~20쪽 분리",
	}, pdfBytes, 16, authHeaders)

	// 6. Validate asynchronously with optional studyIdOverride.
	valRec := doReq(t, srv, http.MethodPost, "/ddi-xlsx/api/transfers/"+created.ID+"/validate", []byte(`{"studyIdOverride":"D9999-2026"}`), authHeaders)
	if valRec.Code != http.StatusAccepted {
		t.Fatalf("validate failed (%d): %s", valRec.Code, valRec.Body.String())
	}
	valSnap := pollUntilState(t, srv, created.ID, authHeaders, "validated", "failed")
	if valSnap.State != "validated" || !valSnap.CanCommit || valSnap.Rejections != 0 {
		t.Fatalf("expected clean validation, got state=%s canCommit=%v rejects=%d issues=%+v",
			valSnap.State, valSnap.CanCommit, valSnap.Rejections, valSnap.Issues)
	}
	if valSnap.Codebook == nil || valSnap.Codebook.StudyID != "D9999-2026" {
		t.Fatalf("expected studyIdOverride D9999-2026, got %+v", valSnap.Codebook)
	}

	// Verify blank v4.2.3 template endpoint is publicly downloadable.
	tplRec := doReq(t, srv, http.MethodGet, "/ddi-xlsx/api/templates/kosac", nil, nil)
	if tplRec.Code != http.StatusOK || !bytes.HasPrefix(tplRec.Body.Bytes(), []byte("PK")) {
		t.Fatalf("template download failed (%d, len=%d)", tplRec.Code, tplRec.Body.Len())
	}

	// 7. Commit to mock S3.
	comRec := doReq(t, srv, http.MethodPost, "/ddi-xlsx/api/transfers/"+created.ID+"/commit", []byte(`{}`), authHeaders)
	if comRec.Code != http.StatusAccepted {
		t.Fatalf("commit failed (%d): %s", comRec.Code, comRec.Body.String())
	}
	comSnap := pollUntilState(t, srv, created.ID, authHeaders, "committed", "failed")
	if comSnap.State != "committed" || comSnap.Manifest == nil {
		t.Fatalf("expected committed, got %+v", comSnap)
	}
	if comSnap.Manifest.StudyID != "D9999-2026" || !strings.HasPrefix(comSnap.S3Prefix, "walla/inbound/D9999-2026/") {
		t.Fatalf("expected overridden studyId in manifest/prefix, got studyId=%q prefix=%q", comSnap.Manifest.StudyID, comSnap.S3Prefix)
	}

	// 8. Verify S3 upload order: _MANIFEST.json MUST be last, and every file's MD5 matches!
	if len(up.order) != 5 {
		t.Fatalf("expected 5 uploaded objects, got %d: %v", len(up.order), up.order)
	}
	lastKey := up.order[len(up.order)-1]
	if !strings.HasSuffix(lastKey, "/_MANIFEST.json") {
		t.Fatalf("last uploaded object must be _MANIFEST.json, got %q", lastKey)
	}
	var manifest datapackage.Manifest
	if err := json.Unmarshal(up.data[lastKey], &manifest); err != nil {
		t.Fatal(err)
	}
	if len(manifest.Files) != 4 {
		t.Fatalf("manifest files len = %d, want 4", len(manifest.Files))
	}
	for _, mf := range manifest.Files {
		raw, ok := up.data[comSnap.S3Prefix+mf.Path]
		if !ok {
			t.Fatalf("manifest file missing from S3: %s", mf.Path)
		}
		sum := md5.Sum(raw)
		if hex.EncodeToString(sum[:]) != mf.MD5 {
			t.Errorf("MD5 mismatch for %s", mf.Path)
		}
	}
	if !strings.Contains(auditBuf.String(), `"event":"commit_succeeded"`) || !strings.Contains(auditBuf.String(), `"user":"researcher@example.com"`) {
		t.Errorf("audit log missing expected fields: %s", auditBuf.String())
	}
}

func TestForceUploadGatePolicy(t *testing.T) {
	for _, allowForce := range []bool{false, true} {
		up := newMockUploader()
		cfg := Config{
			BasePath:         "/ddi-xlsx",
			SiteDir:          t.TempDir(),
			WorkDir:          t.TempDir(),
			TransferTTL:      time.Hour,
			TargetEnv:        "dev",
			S3Bucket:         "example-bucket",
			S3Prefix:         "walla/inbound",
			AllowForceUpload: allowForce,
			RequireAuthUser:  true,
			MaxChunkBytes:    1024 * 1024,
			MaxFileBytes:     10 * 1024 * 1024,
		}
		srv, err := newServer(cfg, up, nil, io.Discard)
		if err != nil {
			t.Fatal(err)
		}
		h := map[string]string{"X-Walla-User-Email": "dev@example.com"}
		cRec := doReq(t, srv, http.MethodPost, "/ddi-xlsx/api/transfers", nil, h)
		var created transferSnapshot
		_ = json.Unmarshal(cRec.Body.Bytes(), &created)

		uploadFileChunked(t, srv, created.ID, registerFileReq{Role: "codebook", Name: "D0098-2025.xml"}, []byte(sampleCodebookXML), 1024, h)
		// Deliberately wrong row count (1 row instead of 2) + non-numeric q1.
		uploadFileChunked(t, srv, created.ID, registerFileReq{Role: "data", Name: "bad.csv", FileID: "F01"}, []byte("resp_id,region,q1\nR1,01,BAD\n"), 1024, h)

		doReq(t, srv, http.MethodPost, "/ddi-xlsx/api/transfers/"+created.ID+"/validate", nil, h)
		valSnap := pollUntilState(t, srv, created.ID, h, "validated", "failed")
		if valSnap.Rejections == 0 || valSnap.CanCommit {
			t.Fatalf("expected rejections and canCommit=false, got %+v", valSnap)
		}

		// Without force flag -> always 422.
		if rec := doReq(t, srv, http.MethodPost, "/ddi-xlsx/api/transfers/"+created.ID+"/commit", []byte(`{}`), h); rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("expected 422 without force, got %d", rec.Code)
		}

		// With force flag + reason -> blocked if allowForce=false, accepted if allowForce=true.
		rec := doReq(t, srv, http.MethodPost, "/ddi-xlsx/api/transfers/"+created.ID+"/commit", []byte(`{"force":true,"forceReason":"개발 테스트 검증용"}`), h)
		if !allowForce {
			if rec.Code != http.StatusUnprocessableEntity {
				t.Fatalf("expected 422 when AllowForceUpload=false, got %d", rec.Code)
			}
		} else {
			if rec.Code != http.StatusAccepted {
				t.Fatalf("expected 202 when AllowForceUpload=true, got %d: %s", rec.Code, rec.Body.String())
			}
			fin := pollUntilState(t, srv, created.ID, h, "committed", "failed")
			if fin.State != "committed" || fin.Manifest == nil || !fin.Manifest.Forced || fin.Manifest.ForceReason != "개발 테스트 검증용" {
				t.Fatalf("expected forced manifest commit, got %+v", fin)
			}
		}
	}
}

func TestCodebookReplacementResetsMetadataAndStudyIDOverride(t *testing.T) {
	cfg := Config{
		BasePath:        "/ddi-xlsx",
		SiteDir:         t.TempDir(),
		WorkDir:         t.TempDir(),
		TransferTTL:     time.Hour,
		TargetEnv:       "dev",
		S3Bucket:        "example-bucket",
		S3Prefix:        "walla/inbound",
		RequireAuthUser: true,
		MaxChunkBytes:   1024 * 1024,
		MaxFileBytes:    10 * 1024 * 1024,
	}
	srv, err := newServer(cfg, newMockUploader(), nil, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	h := map[string]string{"X-Walla-User-Email": "dev@example.com"}

	cRec := doReq(t, srv, http.MethodPost, "/ddi-xlsx/api/transfers", nil, h)
	if cRec.Code != http.StatusCreated {
		t.Fatalf("create transfer failed (%d): %s", cRec.Code, cRec.Body.String())
	}
	var created transferSnapshot
	_ = json.Unmarshal(cRec.Body.Bytes(), &created)

	// 1. Upload codebook A and validate with a manual studyIdOverride.
	cbASnap := uploadFileChunked(t, srv, created.ID, registerFileReq{Role: "codebook", Name: "A.xml"}, []byte(sampleCodebookXML), 1024, h)
	if cbASnap.Codebook == nil || cbASnap.Codebook.StudyID != "D0098-2025" {
		t.Fatalf("expected codebook A studyId D0098-2025, got %+v", cbASnap.Codebook)
	}
	valARec := doReq(t, srv, http.MethodPost, "/ddi-xlsx/api/transfers/"+created.ID+"/validate", []byte(`{"studyIdOverride":"A-CUSTOM"}`), h)
	if valARec.Code != http.StatusAccepted {
		t.Fatalf("validate A failed (%d): %s", valARec.Code, valARec.Body.String())
	}
	valASnap := pollUntilState(t, srv, created.ID, h, "validated", "failed")
	if valASnap.Codebook == nil || valASnap.Codebook.StudyID != "A-CUSTOM" {
		t.Fatalf("expected overridden studyId A-CUSTOM, got %+v", valASnap.Codebook)
	}

	// 2. Register a replacement codebook: previous codebook metadata and studyIdOverride must be cleared immediately.
	//    When an unparseable XML finishes uploading, InspectCodebook returns an empty StudyID with a READ issue (never A's metadata).
	regRec := doReq(t, srv, http.MethodPost, "/ddi-xlsx/api/transfers/"+created.ID+"/files", []byte(`{"role":"codebook","name":"broken.xml","size":7}`), h)
	if regRec.Code != http.StatusCreated {
		t.Fatalf("register broken codebook failed (%d): %s", regRec.Code, regRec.Body.String())
	}
	sess, ok := srv.store.get(created.ID)
	if !ok {
		t.Fatal("missing session")
	}
	sess.mu.Lock()
	gotCB, gotOverride := sess.Codebook, sess.StudyIDOverride
	sess.mu.Unlock()
	if gotCB != nil || gotOverride != "" {
		t.Fatalf("expected codebook and studyIdOverride cleared on register, got codebook=%+v override=%q", gotCB, gotOverride)
	}
	var regResp struct {
		FileKey string `json:"fileKey"`
	}
	_ = json.Unmarshal(regRec.Body.Bytes(), &regResp)
	if crec := doReq(t, srv, http.MethodPut, "/ddi-xlsx/api/transfers/"+created.ID+"/files/"+regResp.FileKey+"/chunks/0", []byte("not-xml"), h); crec.Code != http.StatusOK {
		t.Fatalf("put broken chunk failed (%d): %s", crec.Code, crec.Body.String())
	}
	doneRec := doReq(t, srv, http.MethodPost, "/ddi-xlsx/api/transfers/"+created.ID+"/files/"+regResp.FileKey+"/complete", nil, h)
	if doneRec.Code != http.StatusOK {
		t.Fatalf("complete broken codebook failed (%d): %s", doneRec.Code, doneRec.Body.String())
	}
	var brokenSnap transferSnapshot
	_ = json.Unmarshal(doneRec.Body.Bytes(), &brokenSnap)
	if brokenSnap.Codebook != nil && brokenSnap.Codebook.StudyID != "" {
		t.Fatalf("expected previous studyId cleared after broken replacement, got %+v", brokenSnap.Codebook)
	}

	// 3. Replace with valid codebook B and validate without override: must use B's own studyId, not A-CUSTOM.
	codebookBXML := strings.ReplaceAll(sampleCodebookXML, "D0098-2025", "D0100-2025")
	cbBSnap := uploadFileChunked(t, srv, created.ID, registerFileReq{Role: "codebook", Name: "B.xml"}, []byte(codebookBXML), 1024, h)
	if cbBSnap.Codebook == nil || cbBSnap.Codebook.StudyID != "D0100-2025" {
		t.Fatalf("expected codebook B studyId D0100-2025, got %+v", cbBSnap.Codebook)
	}
	valBRec := doReq(t, srv, http.MethodPost, "/ddi-xlsx/api/transfers/"+created.ID+"/validate", []byte(`{}`), h)
	if valBRec.Code != http.StatusAccepted {
		t.Fatalf("validate B failed (%d): %s", valBRec.Code, valBRec.Body.String())
	}
	valBSnap := pollUntilState(t, srv, created.ID, h, "validated", "failed")
	if valBSnap.Codebook == nil || valBSnap.Codebook.StudyID != "D0100-2025" {
		t.Fatalf("expected codebook B studyId D0100-2025 after replacement, got %+v", valBSnap.Codebook)
	}

	// 4. Validate B with override, delete codebook, re-upload B, and validate with empty body: override must be cleared.
	valBCustomRec := doReq(t, srv, http.MethodPost, "/ddi-xlsx/api/transfers/"+created.ID+"/validate", []byte(`{"studyIdOverride":"B-CUSTOM"}`), h)
	if valBCustomRec.Code != http.StatusAccepted {
		t.Fatalf("validate B custom failed (%d): %s", valBCustomRec.Code, valBCustomRec.Body.String())
	}
	valBCustomSnap := pollUntilState(t, srv, created.ID, h, "validated", "failed")
	if valBCustomSnap.Codebook == nil || valBCustomSnap.Codebook.StudyID != "B-CUSTOM" {
		t.Fatalf("expected overridden studyId B-CUSTOM, got %+v", valBCustomSnap.Codebook)
	}

	var cbKey string
	for _, f := range valBCustomSnap.Files {
		if f.Role == "codebook" {
			cbKey = f.Key
		}
	}
	if cbKey == "" {
		t.Fatal("missing codebook file key")
	}
	delRec := doReq(t, srv, http.MethodDelete, "/ddi-xlsx/api/transfers/"+created.ID+"/files/"+cbKey, nil, h)
	if delRec.Code != http.StatusOK {
		t.Fatalf("delete codebook failed (%d): %s", delRec.Code, delRec.Body.String())
	}
	var delSnap transferSnapshot
	_ = json.Unmarshal(delRec.Body.Bytes(), &delSnap)
	if delSnap.Codebook != nil {
		t.Fatalf("expected nil codebook after delete, got %+v", delSnap.Codebook)
	}

	uploadFileChunked(t, srv, created.ID, registerFileReq{Role: "codebook", Name: "B-again.xml"}, []byte(codebookBXML), 1024, h)
	valBAgainRec := doReq(t, srv, http.MethodPost, "/ddi-xlsx/api/transfers/"+created.ID+"/validate", []byte(`{}`), h)
	if valBAgainRec.Code != http.StatusAccepted {
		t.Fatalf("validate B again failed (%d): %s", valBAgainRec.Code, valBAgainRec.Body.String())
	}
	valBAgainSnap := pollUntilState(t, srv, created.ID, h, "validated", "failed")
	if valBAgainSnap.Codebook == nil || valBAgainSnap.Codebook.StudyID != "D0100-2025" {
		t.Fatalf("expected codebook B studyId D0100-2025 after delete+reupload, got %+v", valBAgainSnap.Codebook)
	}
}
