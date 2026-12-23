package datapackage

import (
	"os"
	"path/filepath"
	"regexp"
	"testing"
	"time"

	"github.com/parquet-go/parquet-go"
	"github.com/teamPaprika/ddi-xlsx/kosac"
	ktemplate "github.com/teamPaprika/ddi-xlsx/kosac/template"
	"github.com/xuri/excelize/v2"
)

func TestDecimal38_17Roundtrip(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"0", "0"},
		{"1", "1"},
		{"-8", "-8"},
		{"59.11", "59.11"},
		{"-0.00000000000000001", "-0.00000000000000001"},
		{"123456789012345678901.12345678901234567", "123456789012345678901.12345678901234567"},
		{"  42.5000  ", "42.5"},
	}
	for _, tc := range cases {
		b, ok, err := ParseDecimal38_17(tc.in)
		if err != nil || !ok {
			t.Fatalf("ParseDecimal38_17(%q) failed: ok=%v err=%v", tc.in, ok, err)
		}
		if got := FormatDecimal38_17(b); got != tc.want {
			t.Errorf("FormatDecimal38_17(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}

	if _, ok, err := ParseDecimal38_17("   "); err != nil || ok {
		t.Fatalf("expected blank to return ok=false err=nil, got ok=%v err=%v", ok, err)
	}
	if _, _, err := ParseDecimal38_17("abc"); err == nil {
		t.Fatalf("expected error for non-numeric input")
	}
}

func TestConvertCSVAndXLSXToParquet(t *testing.T) {
	dir := t.TempDir()
	spec := FileSpec{
		FileID:       "F01",
		ExpectedRows: 3,
		ExpectedCols: 4,
		KeyVars:      []string{"resp_id"},
		Vars: []VarSpec{
			{Name: "resp_id", Numeric: false},
			{Name: "region", Numeric: false}, // leading-zero character code -> value_num NULL
			{Name: "score", Numeric: true},   // numeric -> DECIMAL(38,17)
			{Name: "q1", Numeric: true},      // numeric with missing code -8 and empty cell
		},
	}

	// Write CSV with UTF-8 BOM.
	csvPath := filepath.Join(dir, "f01.csv")
	csvContent := "\xEF\xBB\xBFresp_id,region,score,q1\n" +
		"R001,01,59.11,4\n" +
		"R002,02,-8,\n" +
		"R003,11,100,5\n"
	if err := os.WriteFile(csvPath, []byte(csvContent), 0o600); err != nil {
		t.Fatal(err)
	}

	widePath := filepath.Join(dir, "wide.parquet")
	longPath := filepath.Join(dir, "long.parquet")
	res, issues, err := ConvertTabularToParquet(spec, "D0098-2025", csvPath, widePath, longPath, ConvertOptions{})
	if err != nil {
		t.Fatalf("ConvertTabularToParquet(csv) error: %v", err)
	}
	for _, iss := range issues {
		if iss.Level == kosac.R {
			t.Fatalf("unexpected rejection issue: %+v", iss)
		}
	}
	if res.WideRows != 3 || res.WideCols != 4 || res.LongRows != 12 {
		t.Fatalf("unexpected counts: %+v", res)
	}
	if res.ResponseIDCol != "resp_id" {
		t.Fatalf("ResponseIDCol = %q, want resp_id", res.ResponseIDCol)
	}

	// Verify long Parquet contents directly via raw rows to assert exact DECIMAL(38,17) bytes.
	lf, err := os.Open(longPath)
	if err != nil {
		t.Fatal(err)
	}
	defer lf.Close()
	lstat, err := lf.Stat()
	if err != nil {
		t.Fatal(err)
	}
	lpf, err := parquet.OpenFile(lf, lstat.Size())
	if err != nil {
		t.Fatal(err)
	}
	lr := parquet.NewReader(lpf)
	defer lr.Close()
	rawRows := make([]parquet.Row, 32)
	nRead, err := lr.ReadRows(rawRows)
	if err != nil && err.Error() != "EOF" {
		t.Fatalf("lr.ReadRows error: %v", err)
	}
	if nRead != 12 {
		t.Fatalf("nRead = %d, want 12", nRead)
	}
	byKey := make(map[string]LongRow)
	for _, row := range rawRows[:nRead] {
		var r LongRow
		r.StudyID = string(row[0].ByteArray())
		r.FileID = string(row[1].ByteArray())
		r.ResponseID = string(row[2].ByteArray())
		r.VariableName = string(row[3].ByteArray())
		if !row[4].IsNull() {
			r.ValueNum = append([]byte(nil), row[4].ByteArray()...)
		}
		if !row[5].IsNull() {
			s := string(row[5].ByteArray())
			r.ValueStr = &s
		}
		byKey[r.ResponseID+"/"+r.VariableName] = r
	}
	rRegion := byKey["R001/region"]
	if rRegion.StudyID != "D0098-2025" || rRegion.FileID != "F01" {
		t.Errorf("unexpected metadata: %+v", rRegion)
	}
	if rRegion.ValueNum != nil {
		t.Errorf("character variable region should have nil ValueNum, got %v", rRegion.ValueNum)
	}
	if rRegion.ValueStr == nil || *rRegion.ValueStr != "01" {
		t.Errorf("region ValueStr = %v, want 01", rRegion.ValueStr)
	}

	// Check R001/score ("59.11" numeric -> ValueNum 59.11, ValueStr "59.11").
	rScore := byKey["R001/score"]
	if len(rScore.ValueNum) != 16 || FormatDecimal38_17([16]byte(rScore.ValueNum)) != "59.11" {
		t.Errorf("score ValueNum mismatch: %v", rScore.ValueNum)
	}
	if rScore.ValueStr == nil || *rScore.ValueStr != "59.11" {
		t.Errorf("score ValueStr mismatch: %v", rScore.ValueStr)
	}

	// Check R002/score ("-8" numeric missing code -> ValueNum -8, ValueStr "-8").
	rNeg := byKey["R002/score"]
	if len(rNeg.ValueNum) != 16 || FormatDecimal38_17([16]byte(rNeg.ValueNum)) != "-8" {
		t.Errorf("-8 ValueNum mismatch: %v", rNeg.ValueNum)
	}

	// Check R002/q1 (unanswered -> both nil).
	rEmpty := byKey["R002/q1"]
	if rEmpty.ValueNum != nil || rEmpty.ValueStr != nil {
		t.Errorf("blank cell must have both ValueNum and ValueStr nil, got %+v", rEmpty)
	}

	// Verify ValidateExistingParquet passes on both outputs.
	wRows, wCols, wIssues, err := ValidateExistingParquet(spec, "DATA_WIDE", widePath)
	if err != nil || wRows != 3 || wCols != 4 || len(wIssues) != 0 {
		t.Fatalf("ValidateExistingParquet(wide): rows=%d cols=%d issues=%+v err=%v", wRows, wCols, wIssues, err)
	}
	lRows, lCols, lIssues, err := ValidateExistingParquet(spec, "DATA_LONG", longPath)
	if err != nil || lRows != 12 || lCols != 6 || len(lIssues) != 0 {
		t.Fatalf("ValidateExistingParquet(long): rows=%d cols=%d issues=%+v err=%v", lRows, lCols, lIssues, err)
	}

	// Also test Excel (.xlsx) input conversion.
	xlsxPath := filepath.Join(dir, "f01.xlsx")
	xf := excelize.NewFile()
	sheet := xf.GetSheetName(0)
	grid := [][]any{
		{"resp_id", "region", "score", "q1"},
		{"R001", "01", "59.11", "4"},
		{"R002", "02", "-8", ""},
		{"R003", "11", "100", "5"},
	}
	for rIdx, row := range grid {
		for cIdx, val := range row {
			cell, _ := excelize.CoordinatesToCellName(cIdx+1, rIdx+1)
			_ = xf.SetCellValue(sheet, cell, val)
		}
	}
	if err := xf.SaveAs(xlsxPath); err != nil {
		t.Fatal(err)
	}
	_ = xf.Close()

	wideX := filepath.Join(dir, "wide_x.parquet")
	longX := filepath.Join(dir, "long_x.parquet")
	resX, issuesX, err := ConvertTabularToParquet(spec, "D0098-2025", xlsxPath, wideX, longX, ConvertOptions{})
	if err != nil {
		t.Fatalf("ConvertTabularToParquet(xlsx) error: %v", err)
	}
	for _, iss := range issuesX {
		if iss.Level == kosac.R {
			t.Fatalf("unexpected xlsx rejection issue: %+v", iss)
		}
	}
	if resX.WideRows != 3 || resX.LongRows != 12 {
		t.Fatalf("unexpected xlsx counts: %+v", resX)
	}
}

func TestConvertTabularValidationErrors(t *testing.T) {
	dir := t.TempDir()
	spec := FileSpec{
		FileID:       "F01",
		ExpectedRows: 2,
		ExpectedCols: 2,
		KeyVars:      []string{"id"},
		Vars: []VarSpec{
			{Name: "id", Numeric: false},
			{Name: "age", Numeric: true},
		},
	}
	csvPath := filepath.Join(dir, "bad.csv")
	if err := os.WriteFile(csvPath, []byte("id,age\n1,not_a_number\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, issues, err := ConvertTabularToParquet(spec, "D0001-2026", csvPath, filepath.Join(dir, "w.parquet"), filepath.Join(dir, "l.parquet"), ConvertOptions{})
	if err != nil {
		t.Fatal(err)
	}
	rules := map[string]bool{}
	for _, iss := range issues {
		if iss.Level == kosac.R {
			rules[iss.Rule] = true
		}
	}
	if !rules["DATA-NUM-PARSE"] {
		t.Errorf("expected DATA-NUM-PARSE rejection, got %+v", issues)
	}
	if !rules["DATA-ROW-COUNT"] {
		t.Errorf("expected DATA-ROW-COUNT rejection, got %+v", issues)
	}
}

func TestInspectDDIXMLAndManifestPaths(t *testing.T) {
	sample := `<?xml version="1.0" encoding="UTF-8"?>
<codeBook xmlns="ddi:codebook:2_5" version="2.5">
  <stdyDscr>
    <citation>
      <titlStmt>
        <titl>테스트 조사</titl>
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
      <dimensns><caseQnty>2</caseQnty><varQnty>2</varQnty></dimensns>
    </fileTxt>
  </fileDscr>
  <dataDscr>
    <var ID="V_ID" name="resp_id" files="F01"><labl>응답번호</labl><varFormat type="character"/></var>
    <var ID="V_Q1" name="q1" files="F01"><labl>문항1</labl><varFormat type="numeric"/></var>
  </dataDscr>
</codeBook>`

	v := NewXMLLintValidator()
	defer v.Close()
	var validatorFn func(s any)
	_ = validatorFn

	var xsdVal func()
	_ = xsdVal

	var info *CodebookInfo
	var err error
	if v.Available() {
		info, err = InspectCodebook([]byte(sample), "D0098-2025.xml", v.Validate)
	} else {
		info, err = InspectCodebook([]byte(sample), "D0098-2025.xml", nil)
	}
	if err != nil {
		t.Fatalf("InspectCodebook error: %v", err)
	}
	if info.StudyID != "D0098-2025" || info.TemplateVersion != "4.2.3" {
		t.Fatalf("unexpected study info: %+v", info)
	}
	if len(info.Files) != 1 || info.Files[0].FileID != "F01" || len(info.Files[0].KeyVars) != 1 || info.Files[0].KeyVars[0] != "resp_id" {
		t.Fatalf("unexpected files: %+v", info.Files)
	}
	if len(info.Files[0].Vars) != 2 || info.Files[0].Vars[0].Numeric || !info.Files[0].Vars[1].Numeric {
		t.Fatalf("unexpected vars: %+v", info.Files[0].Vars)
	}

	tid := NewTransferID(time.Date(2026, 12, 10, 5, 30, 0, 0, time.UTC))
	if !regexp.MustCompile(`^20261210T053000Z_[a-z0-9]{4}$`).MatchString(tid) {
		t.Errorf("unexpected transferId format: %q", tid)
	}
	if got := CodebookRelPath("D0098-2025", "4.2.3"); got != "codebook/D0098-2025_codebook_v4.2.3.xml" {
		t.Errorf("CodebookRelPath = %q", got)
	}
	if got := DataRelPath("D0098-2025", "F01", false); got != "data/D0098-2025_F01_wide.parquet" {
		t.Errorf("DataRelPath wide = %q", got)
	}
	if got := DataRelPath("D0098-2025", "1", true); got != "data/D0098-2025_F01_long.parquet" {
		t.Errorf("DataRelPath long = %q", got)
	}
	if got := DocRelPath("D0098-2025", "QSTN", 1, "설문지_초등.pdf"); got != "docs/D0098-2025_QSTN_01.pdf" {
		t.Errorf("DocRelPath = %q", got)
	}
	if got := PackagePrefix("walla/inbound/", "D0098-2025", tid); got != "walla/inbound/D0098-2025/"+tid+"/" {
		t.Errorf("PackagePrefix = %q", got)
	}
}

func TestInspectKosacV423Workbook(t *testing.T) {
	cb, readIssues, err := ktemplate.Read(ktemplate.Blank(), ktemplate.ReadOptions{})
	if err != nil || cb == nil || len(readIssues) != 0 {
		t.Fatalf("read blank v4.2.3 failed: cb=%v issues=%+v err=%v", cb, readIssues, err)
	}
	cb.Study.Set("STUDY_ID", "D0098-2025")
	cb.Study.Set("TITLE", "v4.2.3 테스트 조사")
	cb.Files = []*kosac.File{{
		Rec: kosac.Record{
			"FILE_NO":    {Value: "1"},
			"FILE_NAME":  {Value: "student.csv"},
			"CONTENT":    {Value: "학생"},
			"VALID_N":    {Value: "2"},
			"VARIABLE_N": {Value: "2"},
			"UNIQUE_KEY": {Value: "resp_id"},
		},
	}}
	cb.Vars = []*kosac.Var{
		{Rec: kosac.Record{"FILE_NO": {Value: "1"}, "VAR_NAME": {Value: "resp_id"}, "VAR_LABEL": {Value: "응답번호"}, "DATA_TYPE": {Value: "문자"}}},
		{Rec: kosac.Record{"FILE_NO": {Value: "1"}, "VAR_NAME": {Value: "q1"}, "VAR_LABEL": {Value: "점수"}, "DATA_TYPE": {Value: "숫자"}}},
	}
	xlsxBytes, err := ktemplate.Write(cb)
	if err != nil {
		t.Fatalf("write v4.2.3 workbook failed: %v", err)
	}

	info, err := InspectCodebook(xlsxBytes, "D0098-2025.xlsx", nil)
	if err != nil {
		t.Fatalf("InspectCodebook(v4.2.3) failed: %v", err)
	}
	if info.StudyID != "D0098-2025" || info.TemplateVersion != kosac.Profile423 {
		t.Fatalf("unexpected study info: studyId=%q version=%q", info.StudyID, info.TemplateVersion)
	}
	if len(info.Files) != 1 {
		t.Fatalf("expected 1 file slot, got %d", len(info.Files))
	}
	f := info.Files[0]
	if f.FileID != "F01" || f.Target != "학생" || f.ExpectedRows != 2 || f.ExpectedCols != 2 {
		t.Fatalf("unexpected file spec: %+v", f)
	}
	if len(f.KeyVars) != 1 || f.KeyVars[0] != "resp_id" {
		t.Fatalf("unexpected key vars: %+v", f.KeyVars)
	}
	if len(f.Vars) != 2 || f.Vars[0].Numeric || !f.Vars[1].Numeric {
		t.Fatalf("unexpected var specs: %+v", f.Vars)
	}
}
