package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/teamPaprika/ddi-xlsx/internal/datapackage"
	"github.com/teamPaprika/ddi-xlsx/kosac"
	"github.com/teamPaprika/ddi-xlsx/kosac/check"
)

// Uploader abstracts S3 object upload for testability.
type Uploader interface {
	PutBytes(ctx context.Context, key string, data []byte, contentType string) error
	PutFile(ctx context.Context, key string, filePath string, contentType string) error
}

type uploadedFile struct {
	Key           string `json:"key"`
	Role          string `json:"role"` // codebook | data | data_wide | data_long | doc
	OriginalName  string `json:"originalName"`
	ExpectedSize  int64  `json:"expectedSize"`
	ReceivedBytes int64  `json:"receivedBytes"`
	Complete      bool   `json:"complete"`
	FileID        string `json:"fileId,omitempty"`
	DocType       string `json:"docType,omitempty"`
	Target        string `json:"target,omitempty"`
	Source        string `json:"source,omitempty"`
	ResponseIDCol string `json:"responseIdCol,omitempty"`

	// Internal staging paths (not exposed in JSON).
	chunksDir     string
	assembledPath string
	chunkCount    int
}

type preparedArtifact struct {
	RelPath      string
	Kind         string // CODEBOOK | DATA_WIDE | DATA_LONG | DOC
	LocalPath    string
	ContentType  string
	FileID       string
	Rows         int64
	Cols         int
	DocType      string
	Target       string
	OriginalName string
	Source       string
}

type transferSession struct {
	mu           sync.Mutex
	ID           string
	User         string
	CreatedAt    time.Time
	UpdatedAt    time.Time
	WorkDir      string
	State        string // uploading | validating | validated | committing | committed | failed
	Stage        string
	Progress     int // 0..100
	ErrorMessage string

	Files     map[string]*uploadedFile
	FileOrder []string

	Codebook        *datapackage.CodebookInfo
	StudyIDOverride string
	DataRes         []datapackage.DataFileResult
	Issues   []kosac.Issue
	Rejects  int
	Warnings int
	Reports  int

	Artifacts  []preparedArtifact
	TransferID string
	S3Prefix   string
	Manifest   *datapackage.Manifest
}

type transferSnapshot struct {
	ID             string                       `json:"id"`
	State          string                       `json:"state"`
	Stage          string                       `json:"stage"`
	Progress       int                          `json:"progress"`
	Error          string                       `json:"error,omitempty"`
	CreatedAt      string                       `json:"createdAt"`
	UpdatedAt      string                       `json:"updatedAt"`
	Files          []*uploadedFile              `json:"files"`
	Codebook       *datapackage.CodebookInfo    `json:"codebook,omitempty"`
	DataResults    []datapackage.DataFileResult `json:"dataResults,omitempty"`
	Issues         []kosac.Issue                `json:"issues"`
	Rejections     int                          `json:"rejections"`
	Warnings       int                          `json:"warnings"`
	Reports        int                          `json:"reports"`
	CanCommit      bool                         `json:"canCommit"`
	CanForceCommit bool                         `json:"canForceCommit"`
	TransferID     string                       `json:"transferId,omitempty"`
	S3Prefix       string                       `json:"s3Prefix,omitempty"`
	Manifest       *datapackage.Manifest        `json:"manifest,omitempty"`
}

func (s *transferSession) snapshot(allowForce bool) transferSnapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	files := make([]*uploadedFile, 0, len(s.FileOrder))
	for _, k := range s.FileOrder {
		if f, ok := s.Files[k]; ok {
			cp := *f
			files = append(files, &cp)
		}
	}
	issues := append([]kosac.Issue(nil), s.Issues...)
	if issues == nil {
		issues = []kosac.Issue{}
	}
	hasCodebookXML := s.Codebook != nil && len(s.Codebook.XMLBytes) > 0
	canCommit := s.State == "validated" && hasCodebookXML && s.Rejects == 0
	canForce := s.State == "validated" && hasCodebookXML && s.Rejects > 0 && allowForce
	return transferSnapshot{
		ID:             s.ID,
		State:          s.State,
		Stage:          s.Stage,
		Progress:       s.Progress,
		Error:          s.ErrorMessage,
		CreatedAt:      s.CreatedAt.UTC().Format(time.RFC3339),
		UpdatedAt:      s.UpdatedAt.UTC().Format(time.RFC3339),
		Files:          files,
		Codebook:       s.Codebook,
		DataResults:    append([]datapackage.DataFileResult(nil), s.DataRes...),
		Issues:         issues,
		Rejections:     s.Rejects,
		Warnings:       s.Warnings,
		Reports:        s.Reports,
		CanCommit:      canCommit,
		CanForceCommit: canForce,
		TransferID:     s.TransferID,
		S3Prefix:       s.S3Prefix,
		Manifest:       s.Manifest,
	}
}

type transferStore struct {
	mu       sync.RWMutex
	sessions map[string]*transferSession
	workDir  string
	ttl      time.Duration
	now      func() time.Time
}

func newTransferStore(workDir string, ttl time.Duration) (*transferStore, error) {
	if err := os.MkdirAll(workDir, 0o700); err != nil {
		return nil, err
	}
	return &transferStore{
		sessions: make(map[string]*transferSession),
		workDir:  workDir,
		ttl:      ttl,
		now:      time.Now,
	}, nil
}

func (st *transferStore) create(user string) (*transferSession, error) {
	id := randomHex(12)
	dir := filepath.Join(st.workDir, id)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	now := st.now().UTC()
	sess := &transferSession{
		ID:        id,
		User:      user,
		CreatedAt: now,
		UpdatedAt: now,
		WorkDir:   dir,
		State:     "uploading",
		Stage:     "파일을 업로드해 주세요.",
		Files:     make(map[string]*uploadedFile),
	}
	st.mu.Lock()
	st.sessions[id] = sess
	st.mu.Unlock()
	return sess, nil
}

func (st *transferStore) get(id string) (*transferSession, bool) {
	st.mu.RLock()
	defer st.mu.RUnlock()
	s, ok := st.sessions[id]
	return s, ok
}

func (st *transferStore) cleanupExpired() {
	cutoff := st.now().UTC().Add(-st.ttl)
	st.mu.Lock()
	defer st.mu.Unlock()
	for id, s := range st.sessions {
		s.mu.Lock()
		expired := s.UpdatedAt.Before(cutoff) && s.State != "validating" && s.State != "committing"
		dir := s.WorkDir
		s.mu.Unlock()
		if expired {
			_ = os.RemoveAll(dir)
			delete(st.sessions, id)
		}
	}
}

func (st *transferStore) startSweeper(ctx context.Context) {
	t := time.NewTicker(10 * time.Minute)
	go func() {
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				st.cleanupExpired()
			}
		}
	}()
}

// runValidation executes codebook parsing/XSD check + tabular-to-Parquet conversion
// + existing Parquet validation in the background.
func (srv *Server) runValidation(sess *transferSession) {
	sess.mu.Lock()
	if sess.State == "validating" || sess.State == "committing" {
		sess.mu.Unlock()
		return
	}
	sess.State = "validating"
	sess.Stage = "코드북을 검사하고 변환하는 중입니다."
	sess.Progress = 10
	sess.ErrorMessage = ""
	sess.Issues = nil
	sess.DataRes = nil
	sess.Artifacts = nil
	sess.UpdatedAt = srv.now().UTC()

	// Snapshot uploaded files.
	files := make([]*uploadedFile, 0, len(sess.FileOrder))
	for _, k := range sess.FileOrder {
		if f, ok := sess.Files[k]; ok && f.Complete {
			cp := *f
			files = append(files, &cp)
		}
	}
	workDir := sess.WorkDir
	studyIDOverride := strings.TrimSpace(sess.StudyIDOverride)
	sess.mu.Unlock()

	outDir := filepath.Join(workDir, "out")
	_ = os.RemoveAll(outDir)
	if err := os.MkdirAll(outDir, 0o700); err != nil {
		srv.failSession(sess, fmt.Sprintf("작업 디렉터리 생성 실패: %v", err))
		return
	}

	var codebookFile *uploadedFile
	var dataFiles []*uploadedFile
	var docFiles []*uploadedFile
	for _, f := range files {
		switch f.Role {
		case "codebook":
			codebookFile = f
		case "data", "data_wide", "data_long":
			dataFiles = append(dataFiles, f)
		case "doc":
			docFiles = append(docFiles, f)
		}
	}

	if codebookFile == nil {
		srv.finishValidation(sess, nil, nil, nil, []kosac.Issue{{
			Rule:    "CODEBOOK-MISSING",
			Level:   kosac.R,
			Message: "코드북 파일(.xlsx 또는 .xml)을 먼저 올려 주세요.",
		}})
		return
	}

	rawCB, err := os.ReadFile(codebookFile.assembledPath)
	if err != nil {
		srv.failSession(sess, fmt.Sprintf("코드북 읽기 실패: %v", err))
		return
	}

	var xsdFn check.Validator
	if srv.xsdValidator != nil {
		xsdFn = srv.xsdValidator
	}
	cbInfo, err := datapackage.InspectCodebook(rawCB, codebookFile.OriginalName, xsdFn)
	if err != nil {
		srv.finishValidation(sess, nil, nil, nil, []kosac.Issue{{
			Rule:    "CODEBOOK-READ",
			Level:   kosac.R,
			Actual:  err.Error(),
			Message: err.Error(),
		}})
		return
	}
	if studyIDOverride != "" {
		cbInfo.StudyID = studyIDOverride
	}

	issues := append([]kosac.Issue(nil), cbInfo.Issues...)
	var artifacts []preparedArtifact
	var dataResults []datapackage.DataFileResult

	// Write codebook XML artifact if generated.
	if len(cbInfo.XMLBytes) > 0 {
		cbRel := datapackage.CodebookRelPath(cbInfo.StudyID, cbInfo.TemplateVersion)
		cbOutPath := filepath.Join(outDir, "codebook.xml")
		if err := os.WriteFile(cbOutPath, cbInfo.XMLBytes, 0o600); err != nil {
			srv.failSession(sess, fmt.Sprintf("코드북 XML 저장 실패: %v", err))
			return
		}
		artifacts = append(artifacts, preparedArtifact{
			RelPath:      cbRel,
			Kind:         "CODEBOOK",
			LocalPath:    cbOutPath,
			ContentType:  "application/xml",
			OriginalName: codebookFile.OriginalName,
		})
	}

	sess.mu.Lock()
	sess.Codebook = cbInfo
	sess.Stage = "응답데이터를 Parquet으로 변환·검증하는 중입니다."
	sess.Progress = 35
	sess.UpdatedAt = srv.now().UTC()
	sess.mu.Unlock()

	// Group uploaded data files by FileID.
	type slotUploads struct {
		tabular *uploadedFile
		wide    *uploadedFile
		long    *uploadedFile
	}
	byFileID := make(map[string]*slotUploads)
	for _, df := range dataFiles {
		fid := df.FileID
		if fid == "" {
			if len(cbInfo.Files) > 0 {
				fid = cbInfo.Files[0].FileID
			} else {
				fid = "F01"
			}
		}
		su := byFileID[fid]
		if su == nil {
			su = &slotUploads{}
			byFileID[fid] = su
		}
		switch df.Role {
		case "data":
			su.tabular = df
		case "data_wide":
			su.wide = df
		case "data_long":
			su.long = df
		}
	}

	fileSpecs := cbInfo.Files
	if len(fileSpecs) == 0 {
		fileSpecs = []datapackage.FileSpec{{FileID: "F01", Name: "F01"}}
	}

	for idx, spec := range fileSpecs {
		su := byFileID[spec.FileID]
		if su == nil || (su.tabular == nil && su.wide == nil && su.long == nil) {
			issues = append(issues, kosac.Issue{
				Rule:    "DATA-FILE-MISSING",
				Level:   kosac.R,
				FileNo:  spec.FileID,
				Message: fmt.Sprintf("코드북에 정의된 응답데이터 파일(%s)이 첨부되지 않았습니다.", spec.FileID),
			})
			continue
		}

		wideRel := datapackage.DataRelPath(cbInfo.StudyID, spec.FileID, false)
		longRel := datapackage.DataRelPath(cbInfo.StudyID, spec.FileID, true)

		if su.tabular != nil {
			widePath := filepath.Join(outDir, spec.FileID+"_wide.parquet")
			longPath := filepath.Join(outDir, spec.FileID+"_long.parquet")
			res, convIssues, cerr := datapackage.ConvertTabularToParquet(
				spec, cbInfo.StudyID, su.tabular.assembledPath, widePath, longPath,
				datapackage.ConvertOptions{ResponseIDCol: su.tabular.ResponseIDCol},
			)
			issues = append(issues, convIssues...)
			if cerr != nil {
				issues = append(issues, kosac.Issue{
					Rule:    "DATA-CONVERT",
					Level:   kosac.R,
					FileNo:  spec.FileID,
					Actual:  cerr.Error(),
					Message: fmt.Sprintf("응답데이터(%s) Parquet 변환에 실패했습니다.", spec.FileID),
				})
				continue
			}
			dataResults = append(dataResults, *res)
			artifacts = append(artifacts,
				preparedArtifact{
					RelPath:      wideRel,
					Kind:         "DATA_WIDE",
					LocalPath:    widePath,
					ContentType:  "application/octet-stream",
					FileID:       spec.FileID,
					Rows:         res.WideRows,
					Cols:         res.WideCols,
					Target:       firstStr(su.tabular.Target, spec.Target),
					OriginalName: su.tabular.OriginalName,
				},
				preparedArtifact{
					RelPath:      longRel,
					Kind:         "DATA_LONG",
					LocalPath:    longPath,
					ContentType:  "application/octet-stream",
					FileID:       spec.FileID,
					Rows:         res.LongRows,
					Cols:         6,
					Target:       firstStr(su.tabular.Target, spec.Target),
					OriginalName: su.tabular.OriginalName,
				},
			)
		} else {
			// Existing Parquet mode: require both wide and long.
			var wRows, lRows int64
			var wCols int
			if su.wide == nil {
				issues = append(issues, kosac.Issue{
					Rule:    "DATA-WIDE-MISSING",
					Level:   kosac.R,
					FileNo:  spec.FileID,
					Message: fmt.Sprintf("%s의 wide Parquet 파일이 없습니다.", spec.FileID),
				})
			} else {
				rows, cols, pIssues, perr := datapackage.ValidateExistingParquet(spec, "DATA_WIDE", su.wide.assembledPath)
				issues = append(issues, pIssues...)
				if perr != nil {
					issues = append(issues, kosac.Issue{Rule: "PARQUET-READ", Level: kosac.R, FileNo: spec.FileID, Actual: perr.Error(), Message: "wide Parquet 검증 중 오류가 발생했습니다."})
				} else {
					wRows, wCols = rows, cols
					artifacts = append(artifacts, preparedArtifact{
						RelPath:      wideRel,
						Kind:         "DATA_WIDE",
						LocalPath:    su.wide.assembledPath,
						ContentType:  "application/octet-stream",
						FileID:       spec.FileID,
						Rows:         rows,
						Cols:         cols,
						Target:       firstStr(su.wide.Target, spec.Target),
						OriginalName: su.wide.OriginalName,
					})
				}
			}
			if su.long == nil {
				issues = append(issues, kosac.Issue{
					Rule:    "DATA-LONG-MISSING",
					Level:   kosac.R,
					FileNo:  spec.FileID,
					Message: fmt.Sprintf("%s의 long Parquet 파일이 없습니다.", spec.FileID),
				})
			} else {
				rows, _, pIssues, perr := datapackage.ValidateExistingParquet(spec, "DATA_LONG", su.long.assembledPath)
				issues = append(issues, pIssues...)
				if perr != nil {
					issues = append(issues, kosac.Issue{Rule: "PARQUET-READ", Level: kosac.R, FileNo: spec.FileID, Actual: perr.Error(), Message: "long Parquet 검증 중 오류가 발생했습니다."})
				} else {
					lRows = rows
					artifacts = append(artifacts, preparedArtifact{
						RelPath:      longRel,
						Kind:         "DATA_LONG",
						LocalPath:    su.long.assembledPath,
						ContentType:  "application/octet-stream",
						FileID:       spec.FileID,
						Rows:         rows,
						Cols:         6,
						Target:       firstStr(su.long.Target, spec.Target),
						OriginalName: su.long.OriginalName,
					})
				}
			}
			dataResults = append(dataResults, datapackage.DataFileResult{
				FileID:   spec.FileID,
				WideRows: wRows,
				WideCols: wCols,
				LongRows: lRows,
			})
		}

		progress := 35 + ((idx + 1) * 50 / max(1, len(fileSpecs)))
		sess.mu.Lock()
		sess.Progress = progress
		sess.UpdatedAt = srv.now().UTC()
		sess.mu.Unlock()
	}

	// Process optional supplementary documents.
	docSeqByType := make(map[string]int)
	hasQSTN := false
	for _, doc := range docFiles {
		dt := strings.ToUpper(strings.TrimSpace(doc.DocType))
		if _, ok := datapackage.AllowedDocTypes[dt]; !ok {
			issues = append(issues, kosac.Issue{
				Rule:    "DOC-TYPE-INVALID",
				Level:   kosac.R,
				Actual:  doc.DocType,
				Message: fmt.Sprintf("부속문서 %q의 문서유형 코드가 올바르지 않습니다(REPORT/QSTN/VARGUIDE/RESULT/ETC).", doc.OriginalName),
			})
			continue
		}
		if dt == "QSTN" {
			hasQSTN = true
		}
		docSeqByType[dt]++
		rel := datapackage.DocRelPath(cbInfo.StudyID, dt, docSeqByType[dt], doc.OriginalName)
		artifacts = append(artifacts, preparedArtifact{
			RelPath:      rel,
			Kind:         "DOC",
			LocalPath:    doc.assembledPath,
			ContentType:  "application/octet-stream",
			DocType:      dt,
			Target:       doc.Target,
			OriginalName: doc.OriginalName,
			Source:       doc.Source,
		})
	}
	if !hasQSTN {
		issues = append(issues, kosac.Issue{
			Rule:    "DOC-QSTN-RECOMMENDED",
			Level:   kosac.W,
			Message: "설문지(QSTN) 부속문서가 첨부되지 않았습니다. 운영 제출 시 설문지 포함 여부를 확인하세요.",
		})
	}

	srv.finishValidation(sess, cbInfo, dataResults, artifacts, issues)
}

func (srv *Server) finishValidation(
	sess *transferSession,
	cbInfo *datapackage.CodebookInfo,
	dataResults []datapackage.DataFileResult,
	artifacts []preparedArtifact,
	issues []kosac.Issue,
) {
	var rejects, warns, reports int
	for _, iss := range issues {
		switch iss.Level {
		case kosac.R:
			rejects++
		case kosac.W:
			warns++
		case kosac.I:
			reports++
		}
	}
	sess.mu.Lock()
	defer sess.mu.Unlock()
	sess.Codebook = cbInfo
	sess.DataRes = dataResults
	sess.Artifacts = artifacts
	sess.Issues = issues
	sess.Rejects = rejects
	sess.Warnings = warns
	sess.Reports = reports
	sess.State = "validated"
	sess.Progress = 100
	if rejects > 0 {
		sess.Stage = fmt.Sprintf("검사 완료: 반려 %d건, 경고 %d건이 발견되었습니다.", rejects, warns)
	} else {
		sess.Stage = fmt.Sprintf("검사 통과: 경고 %d건. Ncloud Storage로 전송할 수 있습니다.", warns)
	}
	sess.UpdatedAt = srv.now().UTC()
}

// runCommit computes exact MD5/SHA256 for every artifact, uploads all package
// objects to Ncloud Storage, uploads _MANIFEST.json strictly last, and writes a
// structured JSON audit log entry to stdout.
func (srv *Server) runCommit(sess *transferSession, forced bool, forceReason string) {
	sess.mu.Lock()
	cbInfo := sess.Codebook
	artifacts := append([]preparedArtifact(nil), sess.Artifacts...)
	user := sess.User
	rejects := sess.Rejects
	warnings := sess.Warnings
	sess.State = "committing"
	sess.Stage = "파일 해시(MD5) 계산 및 Ncloud Storage 업로드를 시작합니다."
	sess.Progress = 5
	sess.ErrorMessage = ""
	sess.UpdatedAt = srv.now().UTC()
	sess.mu.Unlock()

	if srv.uploader == nil {
		srv.failSession(sess, "Ncloud Storage 업로드 설정(S3_ENDPOINT/키)이 구성되지 않았습니다.")
		return
	}

	now := srv.now().UTC()
	transferID := datapackage.NewTransferID(now)
	prefix := datapackage.PackagePrefix(srv.cfg.S3Prefix, cbInfo.StudyID, transferID)

	manifest := &datapackage.Manifest{
		StudyID:         cbInfo.StudyID,
		TransferID:      transferID,
		TemplateVersion: cbInfo.TemplateVersion,
		CreatedAt:       now.Format(time.RFC3339),
		UploadedBy:      user,
		Forced:          forced,
		ForceReason:     forceReason,
		Files:           make([]datapackage.ManifestFile, 0, len(artifacts)),
	}

	ctx := context.Background()
	total := len(artifacts) + 1 // +1 for _MANIFEST.json uploaded strictly last

	for i, art := range artifacts {
		size, md5Hex, shaHex, err := datapackage.HashFile(art.LocalPath)
		if err != nil {
			srv.auditLog("commit_failed", sess.ID, user, cbInfo.StudyID, transferID, prefix, forced, forceReason, rejects, warnings, len(manifest.Files), err.Error())
			srv.failSession(sess, fmt.Sprintf("해시 계산 실패(%s): %v", art.RelPath, err))
			return
		}
		sess.mu.Lock()
		sess.Stage = fmt.Sprintf("업로드 중 (%d/%d): %s", i+1, total, art.RelPath)
		sess.Progress = 10 + (i * 80 / max(1, total))
		sess.UpdatedAt = srv.now().UTC()
		sess.mu.Unlock()

		fullKey := prefix + art.RelPath
		if err := srv.uploader.PutFile(ctx, fullKey, art.LocalPath, art.ContentType); err != nil {
			srv.auditLog("commit_failed", sess.ID, user, cbInfo.StudyID, transferID, prefix, forced, forceReason, rejects, warnings, len(manifest.Files), err.Error())
			srv.failSession(sess, fmt.Sprintf("Ncloud 업로드 실패(%s): %v", art.RelPath, err))
			return
		}
		manifest.Files = append(manifest.Files, datapackage.ManifestFile{
			Path:         art.RelPath,
			Kind:         art.Kind,
			FileID:       art.FileID,
			Rows:         art.Rows,
			Cols:         art.Cols,
			DocType:      art.DocType,
			Target:       art.Target,
			OriginalName: art.OriginalName,
			Source:       art.Source,
			Size:         size,
			MD5:          md5Hex,
			SHA256:       shaHex,
		})
	}

	// Upload _MANIFEST.json strictly last as the completion marker.
	manifestBytes, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		srv.failSession(sess, fmt.Sprintf("_MANIFEST.json 직렬화 실패: %v", err))
		return
	}
	sess.mu.Lock()
	sess.Stage = fmt.Sprintf("업로드 중 (%d/%d): _MANIFEST.json", total, total)
	sess.Progress = 95
	sess.UpdatedAt = srv.now().UTC()
	sess.mu.Unlock()

	if err := srv.uploader.PutBytes(ctx, prefix+"_MANIFEST.json", manifestBytes, "application/json"); err != nil {
		srv.auditLog("commit_failed", sess.ID, user, cbInfo.StudyID, transferID, prefix, forced, forceReason, rejects, warnings, len(manifest.Files), err.Error())
		srv.failSession(sess, fmt.Sprintf("_MANIFEST.json 업로드 실패: %v", err))
		return
	}

	sess.mu.Lock()
	sess.TransferID = transferID
	sess.S3Prefix = prefix
	sess.Manifest = manifest
	sess.State = "committed"
	sess.Progress = 100
	sess.Stage = fmt.Sprintf("Ncloud Storage 전송 완료 (%s)", prefix)
	sess.UpdatedAt = srv.now().UTC()
	sess.mu.Unlock()

	srv.auditLog("commit_succeeded", sess.ID, user, cbInfo.StudyID, transferID, prefix, forced, forceReason, rejects, warnings, len(manifest.Files), "")
}

func (srv *Server) failSession(sess *transferSession, msg string) {
	sess.mu.Lock()
	defer sess.mu.Unlock()
	sess.State = "failed"
	sess.ErrorMessage = msg
	sess.Stage = "오류가 발생했습니다."
	sess.UpdatedAt = srv.now().UTC()
}

func (srv *Server) auditLog(event, sessionID, user, studyID, transferID, prefix string, forced bool, forceReason string, rejects, warnings, fileCount int, errMsg string) {
	entry := map[string]any{
		"ts":          srv.now().UTC().Format(time.RFC3339),
		"event":       event,
		"env":         srv.cfg.TargetEnv,
		"bucket":      srv.cfg.S3Bucket,
		"sessionId":   sessionID,
		"user":        user,
		"studyId":     studyID,
		"transferId":  transferID,
		"s3Prefix":    prefix,
		"forced":      forced,
		"forceReason": forceReason,
		"rejections":  rejects,
		"warnings":    warnings,
		"fileCount":   fileCount,
	}
	if errMsg != "" {
		entry["error"] = errMsg
	}
	b, _ := json.Marshal(entry)
	_, _ = fmt.Fprintln(srv.auditOut, string(b))
}

// assembleChunks concatenates sequentially numbered chunk files into one file.
func assembleChunks(f *uploadedFile, maxFileBytes int64) error {
	entries, err := os.ReadDir(f.chunksDir)
	if err != nil {
		return err
	}
	type indexed struct {
		idx  int
		name string
	}
	var list []indexed
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		n, err := strconv.Atoi(e.Name())
		if err != nil || n < 0 {
			continue
		}
		list = append(list, indexed{idx: n, name: e.Name()})
	}
	if len(list) == 0 {
		return errors.New("업로드된 파일 조각이 없습니다")
	}
	sort.Slice(list, func(i, j int) bool { return list[i].idx < list[j].idx })
	for i, item := range list {
		if item.idx != i {
			return fmt.Errorf("파일 조각 #%d가 누락되었습니다", i)
		}
	}

	out, err := os.Create(f.assembledPath)
	if err != nil {
		return err
	}
	defer out.Close()

	var total int64
	for _, item := range list {
		cp := filepath.Join(f.chunksDir, item.name)
		cf, err := os.Open(cp)
		if err != nil {
			return err
		}
		n, cerr := io.Copy(out, cf)
		_ = cf.Close()
		if cerr != nil {
			return cerr
		}
		total += n
		if total > maxFileBytes {
			return fmt.Errorf("파일 크기가 최대 한도(%d 바이트)를 초과했습니다", maxFileBytes)
		}
	}
	f.ReceivedBytes = total
	f.chunkCount = len(list)
	f.Complete = true
	_ = os.RemoveAll(f.chunksDir)
	return nil
}

func randomHex(nBytes int) string {
	b := make([]byte, nBytes)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func firstStr(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}
