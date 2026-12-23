package datapackage

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"github.com/teamPaprika/ddi-xlsx/ddi"
	"github.com/teamPaprika/ddi-xlsx/kosac"
	"github.com/teamPaprika/ddi-xlsx/kosac/check"
	ktemplate "github.com/teamPaprika/ddi-xlsx/kosac/template"
	ddixsd "github.com/teamPaprika/ddi-xlsx/xsd"
)

// VarSpec describes a single variable defined in the codebook for a data file.
type VarSpec struct {
	Name    string `json:"name"`
	Label   string `json:"label,omitempty"`
	Numeric bool   `json:"numeric"`
	KeyRole string `json:"keyRole,omitempty"`
}

// FileSpec describes one expected response data file declared in the codebook.
type FileSpec struct {
	FileID       string    `json:"fileId"`
	FileNo       string    `json:"fileNo,omitempty"`
	Name         string    `json:"name,omitempty"`
	Target       string    `json:"target,omitempty"`
	ExpectedRows int       `json:"expectedRows,omitempty"`
	ExpectedCols int       `json:"expectedCols,omitempty"`
	KeyVars      []string  `json:"keyVars,omitempty"`
	Vars         []VarSpec `json:"vars,omitempty"`
}

// CodebookInfo holds normalized metadata, converted XML/JSON, and check issues.
type CodebookInfo struct {
	Format          string        `json:"format"` // "kosac-xlsx" | "ddi-xml"
	StudyID         string        `json:"studyId"`
	Title           string        `json:"title,omitempty"`
	TemplateVersion string        `json:"templateVersion"`
	Files           []FileSpec    `json:"files"`
	Issues          []kosac.Issue `json:"issues"`
	XMLBytes        []byte        `json:"-"`
	JSONBytes       []byte        `json:"-"`
}

// XMLLintValidator runs xmllint against the embedded official DDI 2.5 XSD.
// Extracting the schema once avoids per-call temp dir overhead.
type XMLLintValidator struct {
	once      sync.Once
	dir       string
	schema    string
	initErr   error
	available bool
}

// NewXMLLintValidator prepares an xmllint validator if xmllint is on PATH.
func NewXMLLintValidator() *XMLLintValidator {
	_, err := exec.LookPath("xmllint")
	return &XMLLintValidator{available: err == nil}
}

// Available reports whether xmllint was found on PATH.
func (v *XMLLintValidator) Available() bool { return v != nil && v.available }

// Close cleans up the extracted XSD schema directory.
func (v *XMLLintValidator) Close() {
	if v != nil && v.dir != "" {
		_ = os.RemoveAll(v.dir)
	}
}

// Validate implements check.Validator.
func (v *XMLLintValidator) Validate(s check.Schema, doc []byte) ([]string, error) {
	if s != check.SchemaDDI {
		return nil, errors.New("DDI 2.5 공식 스키마만 지원합니다")
	}
	v.once.Do(func() {
		dir, err := os.MkdirTemp("", "ddi-xlsx-xsd-")
		if err != nil {
			v.initErr = err
			return
		}
		if err := os.CopyFS(dir, ddixsd.FS); err != nil {
			_ = os.RemoveAll(dir)
			v.initErr = err
			return
		}
		v.dir = dir
		v.schema = filepath.Join(dir, "ddi-codebook-2.5", "codebook.xsd")
	})
	if v.initErr != nil {
		return nil, v.initErr
	}

	cmd := exec.Command("xmllint", "--nonet", "--noout", "--schema", v.schema, "-")
	cmd.Stdin = bytes.NewReader(doc)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	err := cmd.Run()
	if err == nil {
		return nil, nil
	}
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 3 {
		return nil, fmt.Errorf("xmllint: %v: %s", err, strings.TrimSpace(stderr.String()))
	}
	var problems []string
	for _, line := range strings.Split(stderr.String(), "\n") {
		if line = strings.TrimSpace(line); line != "" && line != "- fails to validate" {
			problems = append(problems, line)
		}
	}
	if len(problems) == 0 {
		raw := strings.TrimSpace(stderr.String())
		if raw == "" {
			raw = "xmllint: " + err.Error()
		}
		problems = []string{raw}
	}
	return problems, nil
}

// InspectCodebook reads a KOSAC workbook (.xlsx) or a DDI 2.5 XML file,
// converts to canonical XML/JSON when needed, runs checks + optional XSD
// validation, and extracts file/variable metadata for Parquet conversion.
func InspectCodebook(data []byte, filename string, xsdValidator check.Validator) (*CodebookInfo, error) {
	ext := strings.ToLower(filepath.Ext(filename))
	switch ext {
	case ".xlsx":
		return inspectKosacXLSX(data, filename, xsdValidator)
	case ".xml":
		return inspectDDIXML(data, filename, xsdValidator)
	default:
		return nil, fmt.Errorf("지원하지 않는 코드북 형식입니다(%s). 재단 양식 .xlsx 또는 DDI 2.5 .xml 파일을 올려주세요", ext)
	}
}

func inspectKosacXLSX(data []byte, filename string, xsdValidator check.Validator) (*CodebookInfo, error) {
	info := &CodebookInfo{
		Format: "kosac-xlsx",
		Issues: []kosac.Issue{},
	}
	cb, readIssues, err := ktemplate.Read(data, ktemplate.ReadOptions{})
	info.Issues = append(info.Issues, readIssues...)
	if err != nil {
		info.Issues = append(info.Issues, kosac.Issue{
			Rule:    "READ",
			Level:   kosac.R,
			Actual:  err.Error(),
			Message: "재단 코드북 워크북을 읽을 수 없습니다.",
		})
		return info, nil
	}
	if cb == nil {
		return info, nil
	}

	info.TemplateVersion = strings.TrimSpace(cb.Template.Version.Value)
	if info.TemplateVersion == "" {
		info.TemplateVersion = kosac.Profile423
	}
	info.Title = strings.TrimSpace(cb.Study.Get("TITLE"))
	info.StudyID = firstNonEmpty(
		strings.TrimSpace(cb.Study.Get("STUDY_ID")),
		strings.TrimSpace(cb.Study.Get("DATA_NO")),
		stemFilename(filename),
	)

	// Run content & profile checks.
	checkIssues := check.Check(cb, kosac.RefData{})
	info.Issues = append(info.Issues, checkIssues...)

	// Extract files and variables from the codebook model.
	info.Files = extractKosacFiles(cb)

	// Build DDI 2.5 XML/JSON if possible.
	xmlBytes, err := cb.XML()
	if err != nil {
		info.Issues = append(info.Issues, kosac.Issue{
			Rule:    "BUILD-XML",
			Level:   kosac.R,
			Actual:  err.Error(),
			Message: "DDI 2.5 XML을 생성하지 못했습니다.",
		})
		return info, nil
	}
	info.XMLBytes = xmlBytes
	if jsonBytes, jerr := cb.JSON(); jerr == nil {
		info.JSONBytes = jsonBytes
	}

	// Run XML ref + XSD validation.
	xmlIssues := check.ValidateXML(xmlBytes, xsdValidator)
	info.Issues = append(info.Issues, xmlIssues...)
	return info, nil
}

func inspectDDIXML(data []byte, filename string, xsdValidator check.Validator) (*CodebookInfo, error) {
	info := &CodebookInfo{
		Format:          "ddi-xml",
		TemplateVersion: "2.5",
		Issues:          []kosac.Issue{},
		XMLBytes:        data,
	}
	root, warnings, err := ddi.Parse(data)
	for _, w := range warnings {
		info.Issues = append(info.Issues, kosac.Issue{Rule: "READ", Level: kosac.W, Message: w})
	}
	if err != nil {
		info.Issues = append(info.Issues, kosac.Issue{
			Rule:    "READ",
			Level:   kosac.R,
			Actual:  err.Error(),
			Message: "DDI XML을 읽을 수 없습니다.",
		})
		return info, nil
	}
	info.JSONBytes = ddi.WriteJSON(root)
	info.Issues = append(info.Issues, check.ValidateXML(data, xsdValidator)...)
	extractDDIInfo(root, filename, info)
	return info, nil
}

func extractKosacFiles(cb *kosac.Codebook) []FileSpec {
	varsByFile := make(map[string][]VarSpec)
	keyVarsByFile := make(map[string][]string)

	for _, v := range cb.Vars {
		fno := strings.TrimSpace(v.Rec.Get("FILE_NO"))
		name := strings.TrimSpace(v.Rec.Get("VAR_NAME"))
		if name == "" {
			continue
		}
		keyRole := strings.TrimSpace(v.Rec.Get("KEY_ROLE"))
		numeric := isKosacVarNumeric(v)
		varsByFile[fno] = append(varsByFile[fno], VarSpec{
			Name:    name,
			Label:   strings.TrimSpace(v.Rec.Get("VAR_LABEL")),
			Numeric: numeric,
			KeyRole: keyRole,
		})
		if keyRole == "참여번호" || strings.EqualFold(keyRole, "PART_NO") || strings.EqualFold(keyRole, "ID") {
			keyVarsByFile[fno] = append(keyVarsByFile[fno], name)
		}
	}

	out := make([]FileSpec, 0, len(cb.Files))
	for _, f := range cb.Files {
		fno := strings.TrimSpace(f.Rec.Get("FILE_NO"))
		fid := normalizeFileID(fno)
		target := firstNonEmpty(
			strings.TrimSpace(f.Rec.Get("CONTENT")),
			strings.TrimSpace(f.Rec.Get("FILE_TARGET")),
			strings.TrimSpace(f.Rec.Get("TARGET")),
			strings.TrimSpace(f.Rec.Get("FILE_LABEL")),
			strings.TrimSpace(f.Rec.Get("FILE_DESC")),
		)
		name := firstNonEmpty(
			strings.TrimSpace(f.Rec.Get("FILE_NAME")),
			fid,
		)
		rawRows := firstNonEmpty(
			strings.TrimSpace(f.Rec.Get("VALID_N")),
			strings.TrimSpace(f.Rec.Get("CASE_N")),
		)
		expRows, _ := strconv.Atoi(strings.ReplaceAll(rawRows, ",", ""))
		if expRows == 0 && len(cb.Files) == 1 {
			expRows, _ = strconv.Atoi(strings.ReplaceAll(strings.TrimSpace(cb.Study.Get("VALID_N")), ",", ""))
		}
		expCols, _ := strconv.Atoi(strings.ReplaceAll(strings.TrimSpace(f.Rec.Get("VARIABLE_N")), ",", ""))

		// Key vars declared on 02 sheet (v4.2.3 UNIQUE_KEY / ID_VAR, legacy ROW_KEY / KEY_VAR) take priority.
		var keys []string
		for _, kfield := range []string{"UNIQUE_KEY", "ID_VAR", "ROW_KEY", "KEY_VAR", "KEY_VARS", "CASE_ID_VAR"} {
			if raw := strings.TrimSpace(f.Rec.Get(kfield)); raw != "" && !kosac.V4Absent(raw) {
				for _, part := range splitRefNames(raw) {
					keys = append(keys, part)
				}
			}
		}
		if len(keys) == 0 {
			keys = append(keys, keyVarsByFile[fno]...)
		}

		vars := varsByFile[fno]
		if expCols == 0 && len(vars) > 0 {
			expCols = len(vars)
		}
		out = append(out, FileSpec{
			FileID:       fid,
			FileNo:       fno,
			Name:         name,
			Target:       target,
			ExpectedRows: expRows,
			ExpectedCols: expCols,
			KeyVars:      uniqueStrings(keys),
			Vars:         vars,
		})
	}
	return out
}

// isKosacVarNumeric determines whether a variable is numeric per KOSAC v3.2/v4.0/v4.2.3 rules.
func isKosacVarNumeric(v *kosac.Var) bool {
	// Check explicit DATA_TYPE / VAR_TYPE / FORMAT fields.
	for _, key := range []string{"DATA_TYPE", "VAR_TYPE", "VAR_FORMAT", "TYPE"} {
		val := strings.TrimSpace(v.Rec.Get(key))
		if val == "" {
			continue
		}
		lower := strings.ToLower(val)
		switch {
		case strings.Contains(lower, "char") || strings.Contains(lower, "str") || strings.Contains(lower, "text") ||
			strings.Contains(val, "문자") || strings.Contains(val, "날짜") || strings.Contains(val, "일시"):
			return false
		case strings.Contains(lower, "num") || strings.Contains(lower, "int") || strings.Contains(lower, "float") ||
			strings.Contains(lower, "dec") || strings.Contains(val, "숫자") || strings.Contains(val, "수치") ||
			strings.Contains(val, "정수") || strings.Contains(val, "실수"):
			return true
		}
	}
	// Fallback: inspect measurement level if present.
	meas := strings.TrimSpace(v.Rec.Get("MEAS_LEVEL"))
	switch meas {
	case "등간", "비율", "interval", "ratio", "scale":
		return true
	}
	return false
}

func extractDDIInfo(root *ddi.Node, filename string, info *CodebookInfo) {
	var fallbackID string
	var kosacID string
	fileByID := make(map[string]*FileSpec)
	var fileOrder []string
	varIDToName := make(map[string]string)

	// Pass 1: find StudyID, title, template version, fileDscr, and var ID->name map.
	kosac.Walk(root, func(n, parent *ddi.Node, path string) bool {
		switch n.Name {
		case "IDNo":
			if parent != nil && parent.Name == "titlStmt" {
				agency := attr(n, "agency")
				val := strings.TrimSpace(n.Text)
				if agency == "KOSAC-ID" && val != "" {
					kosacID = val
				} else if fallbackID == "" && val != "" {
					fallbackID = val
				}
			}
		case "titl":
			if parent != nil && parent.Name == "titlStmt" && info.Title == "" {
				info.Title = strings.TrimSpace(n.Text)
			}
		case "notes":
			if attr(n, "type") == "KOSAC:TEMPLATE_VERSION" && strings.TrimSpace(n.Text) != "" {
				info.TemplateVersion = strings.TrimSpace(n.Text)
			}
		case "fileDscr":
			fid := attr(n, "ID")
			if fid == "" {
				fid = fmt.Sprintf("F%02d", len(fileOrder)+1)
			}
			fs := &FileSpec{FileID: normalizeFileID(fid)}
			kosac.Walk(n, func(c, _ *ddi.Node, _ string) bool {
				switch c.Name {
				case "fileName":
					if fs.Name == "" {
						fs.Name = strings.TrimSpace(c.Text)
					}
				case "fileCont":
					if fs.Target == "" {
						fs.Target = strings.TrimSpace(c.Text)
					}
				case "caseQnty":
					fs.ExpectedRows, _ = strconv.Atoi(strings.TrimSpace(c.Text))
				case "varQnty":
					fs.ExpectedCols, _ = strconv.Atoi(strings.TrimSpace(c.Text))
				case "recGrp":
					if kv := strings.TrimSpace(attr(c, "keyvar")); kv != "" {
						fs.KeyVars = append(fs.KeyVars, strings.Fields(kv)...)
					}
				}
				return true
			})
			fileByID[fid] = fs
			fileOrder = append(fileOrder, fid)
		case "var":
			if vid := attr(n, "ID"); vid != "" {
				varIDToName[vid] = attr(n, "name")
			}
		}
		return true
	})

	info.StudyID = firstNonEmpty(kosacID, fallbackID, stemFilename(filename))

	// Resolve recGrp@keyvar IDs to variable names.
	for _, fid := range fileOrder {
		fs := fileByID[fid]
		resolved := make([]string, 0, len(fs.KeyVars))
		for _, id := range fs.KeyVars {
			if name, ok := varIDToName[id]; ok && name != "" {
				resolved = append(resolved, name)
			} else {
				resolved = append(resolved, id)
			}
		}
		fs.KeyVars = uniqueStrings(resolved)
	}

	// Pass 2: attach variables to their files.
	kosac.Walk(root, func(n, _ *ddi.Node, _ string) bool {
		if n.Name != "var" {
			return true
		}
		name := attr(n, "name")
		if name == "" {
			return true
		}
		var label string
		numeric := false
		for _, c := range n.Children {
			switch c.Name {
			case "labl":
				if label == "" {
					label = strings.TrimSpace(c.Text)
				}
			case "varFormat":
				if strings.EqualFold(attr(c, "type"), "numeric") {
					numeric = true
				}
			}
		}
		spec := VarSpec{Name: name, Label: label, Numeric: numeric}
		filesAttr := strings.Fields(attr(n, "files"))
		if len(filesAttr) == 0 && len(fileOrder) == 1 {
			filesAttr = []string{fileOrder[0]}
		}
		for _, fid := range filesAttr {
			if fs, ok := fileByID[fid]; ok {
				fs.Vars = append(fs.Vars, spec)
			}
		}
		return true
	})

	for _, fid := range fileOrder {
		fs := fileByID[fid]
		if fs.ExpectedCols == 0 && len(fs.Vars) > 0 {
			fs.ExpectedCols = len(fs.Vars)
		}
		info.Files = append(info.Files, *fs)
	}
	if len(info.Files) == 0 {
		info.Files = []FileSpec{{FileID: "F01", Name: "F01"}}
	}
}

func normalizeFileID(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "F01"
	}
	if strings.HasPrefix(s, "F") || strings.HasPrefix(s, "f") {
		rest := s[1:]
		if n, err := strconv.Atoi(rest); err == nil && n > 0 {
			return fmt.Sprintf("F%02d", n)
		}
		return strings.ToUpper(s)
	}
	if n, err := strconv.Atoi(s); err == nil && n > 0 {
		return fmt.Sprintf("F%02d", n)
	}
	return sanitizeASCII(strings.ToUpper(s))
}

func attr(n *ddi.Node, name string) string {
	for _, a := range n.Attrs {
		if a.Name == name {
			return a.Value
		}
	}
	return ""
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func stemFilename(name string) string {
	base := filepath.Base(name)
	ext := filepath.Ext(base)
	stem := strings.TrimSuffix(base, ext)
	clean := sanitizeASCII(stem)
	if clean == "" {
		return "STUDY"
	}
	return clean
}

func splitRefNames(s string) []string {
	var out []string
	for _, p := range strings.FieldsFunc(s, func(r rune) bool {
		return r == ' ' || r == ',' || r == ';' || r == '+' || r == '\t' || r == '\n'
	}) {
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

func uniqueStrings(in []string) []string {
	seen := make(map[string]struct{}, len(in))
	out := make([]string, 0, len(in))
	for _, s := range in {
		if _, ok := seen[s]; ok {
			continue
		}
		seen[s] = struct{}{}
		out = append(out, s)
	}
	return out
}
