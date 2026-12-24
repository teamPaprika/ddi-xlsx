package main

import (
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/teamPaprika/ddi-xlsx/internal/datapackage"
	"github.com/teamPaprika/ddi-xlsx/kosac/check"
	ktemplate "github.com/teamPaprika/ddi-xlsx/kosac/template"
)

// Server serves the Hugo static docs site under BasePath and exposes the
// chunked validation/conversion/Ncloud upload API under BasePath/api/.
type Server struct {
	cfg          Config
	store        *transferStore
	uploader     Uploader
	xsdValidator check.Validator
	auditOut     io.Writer
	now          func() time.Time
	mux          *http.ServeMux
}

func newServer(cfg Config, uploader Uploader, xsdValidator check.Validator, auditOut io.Writer) (*Server, error) {
	store, err := newTransferStore(cfg.WorkDir, cfg.TransferTTL)
	if err != nil {
		return nil, err
	}
	if auditOut == nil {
		auditOut = os.Stdout
	}
	s := &Server{
		cfg:          cfg,
		store:        store,
		uploader:     uploader,
		xsdValidator: xsdValidator,
		auditOut:     auditOut,
		now:          time.Now,
		mux:          http.NewServeMux(),
	}
	s.registerRoutes()
	return s, nil
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mux.ServeHTTP(w, r)
}

func (s *Server) registerRoutes() {
	_ = mime.AddExtensionType(".wasm", "application/wasm")
	_ = mime.AddExtensionType(".js", "text/javascript; charset=utf-8")

	s.mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	})

	apiPrefix := s.cfg.BasePath + "/api"
	s.mux.HandleFunc("GET "+apiPrefix+"/config", s.handleConfig)
	s.mux.HandleFunc("GET "+apiPrefix+"/templates/kosac", s.handleDownloadKosacTemplate)
	s.mux.HandleFunc("POST "+apiPrefix+"/transfers", s.requireAuth(s.handleCreateTransfer))
	s.mux.HandleFunc("GET "+apiPrefix+"/transfers/{id}", s.requireAuth(s.handleGetTransfer))
	s.mux.HandleFunc("GET "+apiPrefix+"/transfers/{id}/manifest", s.requireAuth(s.handleDownloadManifest))
	s.mux.HandleFunc("POST "+apiPrefix+"/transfers/{id}/files", s.requireAuth(s.handleRegisterFile))
	s.mux.HandleFunc("PUT "+apiPrefix+"/transfers/{id}/files/{fileKey}/chunks/{index}", s.requireAuth(s.handlePutChunk))
	s.mux.HandleFunc("POST "+apiPrefix+"/transfers/{id}/files/{fileKey}/complete", s.requireAuth(s.handleCompleteFile))
	s.mux.HandleFunc("DELETE "+apiPrefix+"/transfers/{id}/files/{fileKey}", s.requireAuth(s.handleDeleteFile))
	s.mux.HandleFunc("POST "+apiPrefix+"/transfers/{id}/validate", s.requireAuth(s.handleValidate))
	s.mux.HandleFunc("POST "+apiPrefix+"/transfers/{id}/commit", s.requireAuth(s.handleCommit))

	// Static Hugo site serving under BasePath (public, no auth required).
	// Serve directory index files directly without trailing-slash redirects so
	// reverse proxies that normalize trailing slashes (e.g. Next.js 308) do not loop.
	siteHandler := s.staticSiteHandler()
	if s.cfg.BasePath != "" {
		s.mux.HandleFunc("GET /", func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/" {
				http.Redirect(w, r, s.cfg.BasePath+"/", http.StatusTemporaryRedirect)
				return
			}
			if r.URL.Path == s.cfg.BasePath {
				r2 := r.Clone(r.Context())
				r2.URL.Path = "/"
				siteHandler.ServeHTTP(w, r2)
				return
			}
			http.NotFound(w, r)
		})
		s.mux.HandleFunc("GET "+s.cfg.BasePath, func(w http.ResponseWriter, r *http.Request) {
			r2 := r.Clone(r.Context())
			r2.URL.Path = "/"
			siteHandler.ServeHTTP(w, r2)
		})
		s.mux.Handle("GET "+s.cfg.BasePath+"/", http.StripPrefix(s.cfg.BasePath, siteHandler))
	} else {
		s.mux.Handle("GET /", siteHandler)
	}
}

func (s *Server) staticSiteHandler() http.Handler {
	rootAbs, _ := filepath.Abs(s.cfg.SiteDir)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		clean := path.Clean("/" + r.URL.Path)
		target := filepath.Join(rootAbs, filepath.FromSlash(clean))
		// Guard against path traversal outside SiteDir.
		if target != rootAbs && !strings.HasPrefix(target, rootAbs+string(filepath.Separator)) {
			http.NotFound(w, r)
			return
		}
		info, err := os.Stat(target)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		if info.IsDir() {
			target = filepath.Join(target, "index.html")
			info, err = os.Stat(target)
			if err != nil || info.IsDir() {
				http.NotFound(w, r)
				return
			}
		}
		if strings.HasSuffix(target, ".wasm") {
			w.Header().Set("Content-Type", "application/wasm")
		}
		f, err := os.Open(target)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		defer f.Close()
		// ServeContent avoids http.ServeFile's 301 redirect for .../index.html.
		http.ServeContent(w, r, filepath.Base(target), info.ModTime(), f)
	})
}

func (s *Server) extractUser(r *http.Request) (user string, proxyOK bool) {
	if s.cfg.InternalProxySecret != "" {
		got := r.Header.Get("X-Internal-Proxy-Secret")
		if subtle.ConstantTimeCompare([]byte(got), []byte(s.cfg.InternalProxySecret)) != 1 {
			return "", false
		}
	}
	user = firstStr(
		r.Header.Get("X-Walla-User-Email"),
		r.Header.Get("X-Walla-User-Id"),
		r.Header.Get("X-Forwarded-User"),
	)
	return user, true
}

func (s *Server) requireAuth(next func(http.ResponseWriter, *http.Request, string)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		user, proxyOK := s.extractUser(r)
		if !proxyOK {
			writeError(w, http.StatusUnauthorized, "인증된 대시보드 프록시를 통해서만 접근할 수 있습니다.")
			return
		}
		if s.cfg.RequireAuthUser && user == "" {
			writeError(w, http.StatusUnauthorized, "왈라 대시보드 로그인 후 이용할 수 있습니다.")
			return
		}
		if user == "" {
			user = "anonymous"
		}
		next(w, r, user)
	}
}

func (s *Server) handleConfig(w http.ResponseWriter, r *http.Request) {
	user, proxyOK := s.extractUser(r)
	authenticated := proxyOK && (!s.cfg.RequireAuthUser || user != "")
	writeJSON(w, http.StatusOK, map[string]any{
		"serverMode":       true,
		"uploadConfigured": s.uploader != nil,
		"basePath":         s.cfg.BasePath,
		"targetEnv":        s.cfg.TargetEnv,
		"targetEnvLabel":   s.cfg.TargetEnvLabel,
		"bucket":           s.cfg.S3Bucket,
		"prefix":           s.cfg.S3Prefix,
		"allowForceUpload": s.cfg.AllowForceUpload,
		"authenticated":    authenticated,
		"user":             user,
		"loginUrl":         s.cfg.LoginURL,
		"chunkBytes":       5 * 1024 * 1024,
		"maxFileBytes":     s.cfg.MaxFileBytes,
		"docTypes":         datapackage.AllowedDocTypes,
	})
}

func (s *Server) handleDownloadKosacTemplate(w http.ResponseWriter, r *http.Request) {
	data := ktemplate.Blank()
	w.Header().Set("Content-Type", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet")
	w.Header().Set("Content-Disposition", `attachment; filename="kosac-codebook-template-v4.2.3.xlsx"`)
	w.Header().Set("Cache-Control", "public, max-age=3600")
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

func (s *Server) handleCreateTransfer(w http.ResponseWriter, r *http.Request, user string) {
	sess, err := s.store.create(user)
	if err != nil {
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("전송 세션을 만들지 못했습니다: %v", err))
		return
	}
	writeJSON(w, http.StatusCreated, sess.snapshot(s.cfg.AllowForceUpload))
}

func (s *Server) handleGetTransfer(w http.ResponseWriter, r *http.Request, user string) {
	sess, ok := s.loadOwnedSession(w, r, user)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, sess.snapshot(s.cfg.AllowForceUpload))
}

func (s *Server) handleDownloadManifest(w http.ResponseWriter, r *http.Request, user string) {
	sess, ok := s.loadOwnedSession(w, r, user)
	if !ok {
		return
	}
	sess.mu.Lock()
	manifest := sess.Manifest
	tid := sess.TransferID
	sess.mu.Unlock()
	if manifest == nil {
		writeError(w, http.StatusNotFound, "아직 전송 완료된 _MANIFEST.json이 없습니다.")
		return
	}
	b, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s_%s_MANIFEST.json"`, manifest.StudyID, tid))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(b)
}

type registerFileReq struct {
	Role          string `json:"role"` // codebook | data | data_wide | data_long | doc
	Name          string `json:"name"`
	Size          int64  `json:"size"`
	FileID        string `json:"fileId,omitempty"`
	DocType       string `json:"docType,omitempty"`
	Target        string `json:"target,omitempty"`
	Source        string `json:"source,omitempty"`
	ResponseIDCol string `json:"responseIdCol,omitempty"`
}

func (s *Server) handleRegisterFile(w http.ResponseWriter, r *http.Request, user string) {
	sess, ok := s.loadOwnedSession(w, r, user)
	if !ok {
		return
	}
	var req registerFileReq
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "요청 JSON을 읽을 수 없습니다.")
		return
	}
	req.Name = filepath.Base(strings.TrimSpace(req.Name))
	if req.Name == "" || req.Name == "." || req.Name == "/" {
		writeError(w, http.StatusBadRequest, "파일 이름이 비어 있습니다.")
		return
	}
	if req.Size < 0 || req.Size > s.cfg.MaxFileBytes {
		writeError(w, http.StatusRequestEntityTooLarge, "파일 크기가 허용 한도를 초과했습니다.")
		return
	}

	ext := strings.ToLower(filepath.Ext(req.Name))
	switch req.Role {
	case "codebook":
		if ext != ".xlsx" && ext != ".xml" {
			writeError(w, http.StatusBadRequest, "코드북은 .xlsx 또는 .xml 파일만 올릴 수 있습니다.")
			return
		}
	case "data":
		if ext != ".csv" && ext != ".xlsx" {
			writeError(w, http.StatusBadRequest, "원본 응답데이터는 .csv 또는 .xlsx 파일만 올릴 수 있습니다.")
			return
		}
	case "data_wide", "data_long":
		if ext != ".parquet" {
			writeError(w, http.StatusBadRequest, "Parquet 슬롯에는 .parquet 파일만 올릴 수 있습니다.")
			return
		}
	case "doc":
		if !datapackage.AllowedDocExts[ext] {
			writeError(w, http.StatusBadRequest, "부속문서는 .pdf, .hwp, .hwpx, .xlsx, .docx 파일만 올릴 수 있습니다.")
			return
		}
		dt := strings.ToUpper(strings.TrimSpace(req.DocType))
		if _, ok := datapackage.AllowedDocTypes[dt]; !ok {
			writeError(w, http.StatusBadRequest, "부속문서의 문서유형(REPORT/QSTN/VARGUIDE/RESULT/ETC)을 선택해 주세요.")
			return
		}
		req.DocType = dt
	default:
		writeError(w, http.StatusBadRequest, "지원하지 않는 파일 역할입니다.")
		return
	}

	fileKey := randomHex(8)
	chunksDir := filepath.Join(sess.WorkDir, "chunks_"+fileKey)
	if err := os.MkdirAll(chunksDir, 0o700); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	assembledPath := filepath.Join(sess.WorkDir, "file_"+fileKey+ext)

	f := &uploadedFile{
		Key:           fileKey,
		Role:          req.Role,
		OriginalName:  req.Name,
		ExpectedSize:  req.Size,
		FileID:        strings.TrimSpace(req.FileID),
		DocType:       req.DocType,
		Target:        strings.TrimSpace(req.Target),
		Source:        strings.TrimSpace(req.Source),
		ResponseIDCol: strings.TrimSpace(req.ResponseIDCol),
		chunksDir:     chunksDir,
		assembledPath: assembledPath,
	}

	sess.mu.Lock()
	if sess.State == "validating" || sess.State == "committing" || sess.State == "committed" {
		sess.mu.Unlock()
		_ = os.RemoveAll(chunksDir)
		writeError(w, http.StatusConflict, "현재 상태에서는 파일을 추가할 수 없습니다.")
		return
	}
	// Replacing single-slot files cleanly (codebook, or same role+fileId).
	for oldKey, old := range sess.Files {
		sameSlot := (req.Role == "codebook" && old.Role == "codebook") ||
			((req.Role == "data" || req.Role == "data_wide" || req.Role == "data_long") && old.Role == req.Role && old.FileID == f.FileID)
		if sameSlot {
			_ = os.RemoveAll(old.chunksDir)
			_ = os.Remove(old.assembledPath)
			delete(sess.Files, oldKey)
		}
	}
	if req.Role == "codebook" {
		sess.Codebook = nil
		sess.StudyIDOverride = ""
	}
	sess.Files[fileKey] = f
	sess.FileOrder = append(sess.FileOrder, fileKey)
	sess.State = "uploading"
	sess.UpdatedAt = s.now().UTC()
	sess.mu.Unlock()

	writeJSON(w, http.StatusCreated, map[string]any{
		"fileKey":    fileKey,
		"chunkBytes": 5 * 1024 * 1024,
	})
}

func (s *Server) handlePutChunk(w http.ResponseWriter, r *http.Request, user string) {
	sess, ok := s.loadOwnedSession(w, r, user)
	if !ok {
		return
	}
	fileKey := r.PathValue("fileKey")
	idxStr := r.PathValue("index")
	idx, err := strconv.Atoi(idxStr)
	if err != nil || idx < 0 || idx > 100000 {
		writeError(w, http.StatusBadRequest, "청크 번호가 올바르지 않습니다.")
		return
	}

	sess.mu.Lock()
	f, exists := sess.Files[fileKey]
	if !exists || f.Complete {
		sess.mu.Unlock()
		writeError(w, http.StatusNotFound, "업로드 대상 파일을 찾을 수 없습니다.")
		return
	}
	chunksDir := f.chunksDir
	sess.mu.Unlock()

	limited := io.LimitReader(r.Body, s.cfg.MaxChunkBytes+1)
	data, err := io.ReadAll(limited)
	if err != nil {
		writeError(w, http.StatusBadRequest, "청크 본문을 읽을 수 없습니다.")
		return
	}
	if int64(len(data)) > s.cfg.MaxChunkBytes {
		writeError(w, http.StatusRequestEntityTooLarge, "단일 청크 크기가 허용 한도를 초과했습니다.")
		return
	}
	chunkPath := filepath.Join(chunksDir, strconv.Itoa(idx))
	if err := os.WriteFile(chunkPath, data, 0o600); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	sess.mu.Lock()
	f.ReceivedBytes += int64(len(data))
	sess.UpdatedAt = s.now().UTC()
	sess.mu.Unlock()

	writeJSON(w, http.StatusOK, map[string]any{"index": idx, "bytes": len(data)})
}

func (s *Server) handleCompleteFile(w http.ResponseWriter, r *http.Request, user string) {
	sess, ok := s.loadOwnedSession(w, r, user)
	if !ok {
		return
	}
	fileKey := r.PathValue("fileKey")
	sess.mu.Lock()
	f, exists := sess.Files[fileKey]
	if !exists {
		sess.mu.Unlock()
		writeError(w, http.StatusNotFound, "파일을 찾을 수 없습니다.")
		return
	}
	err := assembleChunks(f, s.cfg.MaxFileBytes)
	role := f.Role
	assembledPath := f.assembledPath
	origName := f.OriginalName
	sess.UpdatedAt = s.now().UTC()
	sess.mu.Unlock()

	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	// If a codebook just finished uploading, inspect it right away so the UI can
	// render the exact studyId and F01/F02 response data slots immediately.
	if role == "codebook" {
		raw, rerr := os.ReadFile(assembledPath)
		if rerr == nil {
			if cbInfo, ierr := datapackage.InspectCodebook(raw, origName, nil); ierr == nil {
				sess.mu.Lock()
				sess.Codebook = cbInfo
				sess.UpdatedAt = s.now().UTC()
				sess.mu.Unlock()
			}
		}
	}

	writeJSON(w, http.StatusOK, sess.snapshot(s.cfg.AllowForceUpload))
}

func (s *Server) handleDeleteFile(w http.ResponseWriter, r *http.Request, user string) {
	sess, ok := s.loadOwnedSession(w, r, user)
	if !ok {
		return
	}
	fileKey := r.PathValue("fileKey")
	sess.mu.Lock()
	if f, exists := sess.Files[fileKey]; exists {
		_ = os.RemoveAll(f.chunksDir)
		_ = os.Remove(f.assembledPath)
		delete(sess.Files, fileKey)
		if f.Role == "codebook" {
			sess.Codebook = nil
			sess.StudyIDOverride = ""
		}
		sess.State = "uploading"
		sess.UpdatedAt = s.now().UTC()
	}
	sess.mu.Unlock()
	writeJSON(w, http.StatusOK, sess.snapshot(s.cfg.AllowForceUpload))
}

type validateReq struct {
	StudyIDOverride string `json:"studyIdOverride"`
}

func (s *Server) handleValidate(w http.ResponseWriter, r *http.Request, user string) {
	sess, ok := s.loadOwnedSession(w, r, user)
	if !ok {
		return
	}
	var req validateReq
	if r.Body != nil {
		_ = json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&req)
	}
	sess.mu.Lock()
	if sess.State == "validating" || sess.State == "committing" {
		sess.mu.Unlock()
		writeError(w, http.StatusConflict, "이미 작업이 실행 중입니다.")
		return
	}
	sess.StudyIDOverride = strings.TrimSpace(req.StudyIDOverride)
	sess.State = "validating"
	sess.Stage = "코드북을 검사하고 변환하는 중입니다."
	sess.Progress = 10
	sess.ErrorMessage = ""
	sess.Issues = nil
	sess.DataRes = nil
	sess.Artifacts = nil
	sess.UpdatedAt = s.now().UTC()
	sess.mu.Unlock()

	go s.runValidation(sess)
	writeJSON(w, http.StatusAccepted, sess.snapshot(s.cfg.AllowForceUpload))
}

type commitReq struct {
	Force       bool   `json:"force"`
	ForceReason string `json:"forceReason"`
}

func (s *Server) handleCommit(w http.ResponseWriter, r *http.Request, user string) {
	sess, ok := s.loadOwnedSession(w, r, user)
	if !ok {
		return
	}
	var req commitReq
	if r.Body != nil {
		_ = json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&req)
	}
	if s.uploader == nil {
		writeError(w, http.StatusServiceUnavailable, "Ncloud Storage 업로드 설정이 비활성화되어 있습니다.")
		return
	}

	sess.mu.Lock()
	state := sess.State
	rejects := sess.Rejects
	hasXML := sess.Codebook != nil && len(sess.Codebook.XMLBytes) > 0
	sess.mu.Unlock()

	if state != "validated" {
		writeError(w, http.StatusConflict, "먼저 변환·검증을 완료한 뒤 전송할 수 있습니다.")
		return
	}
	if !hasXML {
		writeError(w, http.StatusUnprocessableEntity, "유효한 코드북 DDI XML이 생성되지 않아 전송할 수 없습니다.")
		return
	}
	forced := false
	forceReason := strings.TrimSpace(req.ForceReason)
	if rejects > 0 {
		if !s.cfg.AllowForceUpload {
			writeError(w, http.StatusUnprocessableEntity, "이 환경에서는 반려 오류가 있는 패키지를 강제 전송할 수 없습니다.")
			return
		}
		if !req.Force || forceReason == "" {
			writeError(w, http.StatusUnprocessableEntity, "반려 오류가 있습니다. 강제 전송을 진행하려면 확인 체크와 사유를 입력해 주세요.")
			return
		}
		forced = true
	}

	go s.runCommit(sess, forced, forceReason)
	writeJSON(w, http.StatusAccepted, sess.snapshot(s.cfg.AllowForceUpload))
}

func (s *Server) loadOwnedSession(w http.ResponseWriter, r *http.Request, user string) (*transferSession, bool) {
	id := r.PathValue("id")
	sess, ok := s.store.get(id)
	if !ok {
		writeError(w, http.StatusNotFound, "전송 세션을 찾을 수 없거나 만료되었습니다.")
		return nil, false
	}
	if sess.User != user {
		writeError(w, http.StatusForbidden, "다른 사용자의 전송 세션에는 접근할 수 없습니다.")
		return nil, false
	}
	return sess, true
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]any{"error": msg})
}
