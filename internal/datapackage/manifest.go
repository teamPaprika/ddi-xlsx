package datapackage

import (
	"crypto/md5"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// AllowedDocTypes lists the agreed KOSAC supplementary document codes.
var AllowedDocTypes = map[string]string{
	"REPORT":   "최종보고서",
	"QSTN":     "설문지",
	"VARGUIDE": "변수가이드",
	"RESULT":   "결과표",
	"ETC":      "기타 부가자료",
}

// AllowedDocExts lists allowed extensions for supplementary documents.
var AllowedDocExts = map[string]bool{
	".pdf":  true,
	".hwp":  true,
	".hwpx": true,
	".xlsx": true,
	".docx": true,
}

// Manifest matches the agreed _MANIFEST.json contract for walla/inbound/{studyId}/{transferId}/.
type Manifest struct {
	StudyID         string         `json:"studyId"`
	TransferID      string         `json:"transferId"`
	TemplateVersion string         `json:"templateVersion"`
	CreatedAt       string         `json:"createdAt"`
	UploadedBy      string         `json:"uploadedBy,omitempty"`
	Forced          bool           `json:"forced,omitempty"`
	ForceReason     string         `json:"forceReason,omitempty"`
	Files           []ManifestFile `json:"files"`
}

// ManifestFile describes one uploaded file within a transfer package.
type ManifestFile struct {
	Path         string `json:"path"`
	Kind         string `json:"kind"` // CODEBOOK | DATA_WIDE | DATA_LONG | DOC
	FileID       string `json:"fileId,omitempty"`
	Rows         int64  `json:"rows,omitempty"`
	Cols         int    `json:"cols,omitempty"`
	DocType      string `json:"docType,omitempty"`
	Target       string `json:"target,omitempty"`
	OriginalName string `json:"originalName,omitempty"`
	Source       string `json:"source,omitempty"`
	Size         int64  `json:"size"`
	MD5          string `json:"md5"`
	SHA256       string `json:"sha256,omitempty"`
}

const alnumLower = "abcdefghijklmnopqrstuvwxyz0123456789"

// NewTransferID generates a UTC transfer ID in the agreed fixed format:
// YYYYMMDDTHHMMSSZ_{4 lowercase alnum} (e.g. 20261210T053000Z_a1b2).
func NewTransferID(now time.Time) string {
	var b [4]byte
	if _, err := rand.Read(b[:]); err != nil {
		// Fallback to timestamp nanoseconds if crypto/rand fails.
		ns := uint32(now.UnixNano())
		b = [4]byte{byte(ns), byte(ns >> 8), byte(ns >> 16), byte(ns >> 24)}
	}
	suffix := make([]byte, 4)
	for i := range suffix {
		suffix[i] = alnumLower[int(b[i])%len(alnumLower)]
	}
	return fmt.Sprintf("%s_%s", now.UTC().Format("20060102T150405Z"), string(suffix))
}

// CodebookRelPath returns the ASCII relative path for the codebook XML.
func CodebookRelPath(studyID, templateVersion string) string {
	sid := sanitizeASCII(studyID)
	ver := sanitizeASCII(templateVersion)
	if ver == "" {
		ver = "4.2.3"
	}
	return fmt.Sprintf("codebook/%s_codebook_v%s.xml", sid, ver)
}

// DataRelPath returns the ASCII relative path for wide or long Parquet data.
func DataRelPath(studyID, fileID string, long bool) string {
	sid := sanitizeASCII(studyID)
	fid := normalizeFileID(fileID)
	kind := "wide"
	if long {
		kind = "long"
	}
	return fmt.Sprintf("data/%s_%s_%s.parquet", sid, fid, kind)
}

// DocRelPath returns the ASCII relative path for a supplementary document.
func DocRelPath(studyID, docType string, seq int, originalName string) string {
	sid := sanitizeASCII(studyID)
	dt := sanitizeASCII(strings.ToUpper(docType))
	if _, ok := AllowedDocTypes[dt]; !ok {
		dt = "ETC"
	}
	ext := strings.ToLower(filepath.Ext(originalName))
	if !AllowedDocExts[ext] {
		ext = ".bin"
	}
	return fmt.Sprintf("docs/%s_%s_%02d%s", sid, dt, seq, ext)
}

// PackagePrefix returns the full S3 prefix ending with '/'.
func PackagePrefix(basePrefix, studyID, transferID string) string {
	base := strings.Trim(basePrefix, "/")
	sid := sanitizeASCII(studyID)
	tid := sanitizeASCII(transferID)
	if base == "" {
		return fmt.Sprintf("%s/%s/", sid, tid)
	}
	return fmt.Sprintf("%s/%s/%s/", base, sid, tid)
}

// HashFile computes exact whole-file size, MD5 hex, and SHA-256 hex in one stream pass.
func HashFile(path string) (size int64, md5Hex string, sha256Hex string, err error) {
	f, err := os.Open(path)
	if err != nil {
		return 0, "", "", err
	}
	defer f.Close()
	hMD5 := md5.New()
	hSHA := sha256.New()
	size, err = io.Copy(io.MultiWriter(hMD5, hSHA), f)
	if err != nil {
		return 0, "", "", err
	}
	return size, hex.EncodeToString(hMD5.Sum(nil)), hex.EncodeToString(hSHA.Sum(nil)), nil
}

// HashBytes computes exact size, MD5 hex, and SHA-256 hex of an in-memory buffer.
func HashBytes(b []byte) (size int64, md5Hex string, sha256Hex string) {
	m := md5.Sum(b)
	s := sha256.Sum256(b)
	return int64(len(b)), hex.EncodeToString(m[:]), hex.EncodeToString(s[:])
}

func sanitizeASCII(s string) string {
	var b strings.Builder
	for _, r := range strings.TrimSpace(s) {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' || r == '.':
			b.WriteRune(r)
		case r == ' ':
			b.WriteByte('_')
		}
	}
	out := strings.Trim(b.String(), "._-")
	if out == "" {
		return "UNKNOWN"
	}
	return out
}
