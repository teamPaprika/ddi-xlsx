package datapackage

import (
	"bytes"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/parquet-go/parquet-go"
	"github.com/teamPaprika/ddi-xlsx/kosac"
	"github.com/xuri/excelize/v2"
)

// LongRow is the agreed 6-column long Parquet schema:
// study_id, file_id, response_id, variable_name, value_num DECIMAL(38,17), value_str.
type LongRow struct {
	StudyID      string    `parquet:"study_id"`
	FileID       string    `parquet:"file_id"`
	ResponseID   string    `parquet:"response_id"`
	VariableName string    `parquet:"variable_name"`
	ValueNum     []byte  `parquet:"value_num,decimal(17:38),optional"`
	ValueStr     *string   `parquet:"value_str,optional"`
}

// ConvertOptions configures response tabular conversion.
type ConvertOptions struct {
	ResponseIDCol string // optional override column name for response_id
	SheetName     string // optional Excel sheet name (defaults to first sheet)
}

// DataFileResult summarizes a converted or validated data file.
type DataFileResult struct {
	FileID        string `json:"fileId"`
	WideRows      int64  `json:"wideRows"`
	WideCols      int    `json:"wideCols"`
	LongRows      int64  `json:"longRows"`
	ResponseIDCol string `json:"responseIdCol,omitempty"`
}

const (
	wideBatchSize = 2048
	longBatchSize = 8192
	maxNumIssues  = 50
)

type tabularReader interface {
	Next() ([]string, error)
	Close() error
}

type csvTabReader struct {
	f *os.File
	r *csv.Reader
}

func openCSVReader(path string) (tabularReader, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	// Strip UTF-8 BOM if present.
	bom := make([]byte, 3)
	n, _ := io.ReadFull(f, bom)
	if !(n == 3 && bytes.Equal(bom, []byte{0xEF, 0xBB, 0xBF})) {
		if _, err := f.Seek(0, io.SeekStart); err != nil {
			_ = f.Close()
			return nil, err
		}
	}
	r := csv.NewReader(f)
	r.FieldsPerRecord = -1
	r.LazyQuotes = true
	return &csvTabReader{f: f, r: r}, nil
}

func (c *csvTabReader) Next() ([]string, error) { return c.r.Read() }
func (c *csvTabReader) Close() error            { return c.f.Close() }

type xlsxTabReader struct {
	f    *excelize.File
	rows *excelize.Rows
}

func openXLSXReader(path, sheet string) (tabularReader, error) {
	f, err := excelize.OpenFile(path)
	if err != nil {
		return nil, err
	}
	if sheet == "" {
		sheets := f.GetSheetList()
		if len(sheets) == 0 {
			_ = f.Close()
			return nil, errors.New("엑셀 파일에 시트가 없습니다")
		}
		sheet = sheets[0]
	}
	rows, err := f.Rows(sheet)
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	return &xlsxTabReader{f: f, rows: rows}, nil
}

func (x *xlsxTabReader) Next() ([]string, error) {
	if !x.rows.Next() {
		if err := x.rows.Error(); err != nil {
			return nil, err
		}
		return nil, io.EOF
	}
	return x.rows.Columns()
}

func (x *xlsxTabReader) Close() error {
	_ = x.rows.Close()
	return x.f.Close()
}

// ConvertTabularToParquet streams a CSV or Excel response file and writes both
// wide.parquet and 6-column long.parquet (value_num DECIMAL(38,17)) according
// to the codebook variable definitions.
func ConvertTabularToParquet(
	spec FileSpec,
	studyID string,
	inputPath string,
	wideOutPath string,
	longOutPath string,
	opts ConvertOptions,
) (*DataFileResult, []kosac.Issue, error) {
	ext := strings.ToLower(filepath.Ext(inputPath))
	var reader tabularReader
	var err error
	switch ext {
	case ".csv":
		reader, err = openCSVReader(inputPath)
	case ".xlsx":
		reader, err = openXLSXReader(inputPath, opts.SheetName)
	default:
		return nil, nil, fmt.Errorf("지원하지 않는 응답데이터 형식입니다: %s", ext)
	}
	if err != nil {
		return nil, nil, err
	}
	defer reader.Close()

	header, err := reader.Next()
	if err != nil {
		return nil, nil, fmt.Errorf("헤더 행을 읽을 수 없습니다: %w", err)
	}
	for i := range header {
		header[i] = strings.TrimSpace(header[i])
	}
	if len(header) == 0 {
		return nil, nil, errors.New("응답데이터 헤더가 비어 있습니다")
	}

	var issues []kosac.Issue
	headerIdx := make(map[string]int, len(header))
	for i, h := range header {
		if h == "" {
			issues = append(issues, kosac.Issue{
				Rule:    "DATA-COL-EMPTY",
				Level:   kosac.R,
				FileNo:  spec.FileID,
				Message: fmt.Sprintf("%d번째 열의 헤더 이름이 비어 있습니다.", i+1),
			})
			continue
		}
		if _, dup := headerIdx[h]; dup {
			issues = append(issues, kosac.Issue{
				Rule:    "DATA-COL-DUP",
				Level:   kosac.R,
				FileNo:  spec.FileID,
				VarName: h,
				Message: fmt.Sprintf("응답데이터에 열 이름 %q가 중복되어 있습니다.", h),
			})
			continue
		}
		headerIdx[h] = i
	}

	// Build variable metadata lookup from codebook.
	varByName := make(map[string]VarSpec, len(spec.Vars))
	for _, v := range spec.Vars {
		varByName[v.Name] = v
	}

	// Cross-check columns against codebook variables when defined.
	if len(spec.Vars) > 0 {
		for _, v := range spec.Vars {
			if _, ok := headerIdx[v.Name]; !ok {
				issues = append(issues, kosac.Issue{
					Rule:    "DATA-COL-MISSING",
					Level:   kosac.R,
					FileNo:  spec.FileID,
					VarName: v.Name,
					Message: fmt.Sprintf("코드북에 정의된 변수 %q가 응답데이터 열에 없습니다.", v.Name),
				})
			}
		}
		for _, h := range header {
			if h == "" {
				continue
			}
			if _, ok := varByName[h]; !ok && !kosac.IsSystemVar(h) {
				issues = append(issues, kosac.Issue{
					Rule:    "DATA-COL-EXTRA",
					Level:   kosac.W,
					FileNo:  spec.FileID,
					VarName: h,
					Message: fmt.Sprintf("응답데이터 열 %q가 코드북 변수 정의에 없습니다.", h),
				})
			}
		}
	}

	// Determine response_id extraction columns.
	keyIndices, keyLabel := resolveResponseIDCols(header, headerIdx, spec, opts.ResponseIDCol)
	if len(keyIndices) == 0 {
		issues = append(issues, kosac.Issue{
			Rule:    "DATA-KEY-FALLBACK",
			Level:   kosac.W,
			FileNo:  spec.FileID,
			Message: "코드북의 행 키 변수를 찾지 못해 1부터 시작하는 행 번호를 response_id로 사용합니다.",
		})
	}

	// Build dynamic wide Parquet schema: numeric codebook vars -> optional DECIMAL(38,17), others -> optional STRING.
	wideGroup := parquet.Group{}
	colNumeric := make([]bool, len(header))
	validCols := make([]int, 0, len(header))
	for i, h := range header {
		if h == "" {
			continue
		}
		if firstIdx, ok := headerIdx[h]; !ok || firstIdx != i {
			continue
		}
		validCols = append(validCols, i)
		if v, ok := varByName[h]; ok && v.Numeric {
			colNumeric[i] = true
			wideGroup[h] = parquet.Optional(parquet.Decimal(DecimalScale, DecimalPrecision, parquet.FixedLenByteArrayType(16)))
		} else {
			wideGroup[h] = parquet.Optional(parquet.String())
		}
	}
	wideSchema := parquet.NewSchema("wide", wideGroup)
	schemaColIdx := make([]int, len(header))
	for _, i := range validCols {
		leaf, ok := wideSchema.Lookup(header[i])
		if !ok {
			return nil, issues, fmt.Errorf("wide 스키마 열 조회 실패: %s", header[i])
		}
		schemaColIdx[i] = leaf.ColumnIndex
	}

	// Determine which columns are emitted into long.parquet:
	// if codebook declares vars, emit codebook vars present in header in codebook order
	// (so longRows matches caseQnty * varQnty). Otherwise emit all valid header columns.
	type longCol struct {
		inputIdx int
		name     string
		numeric  bool
	}
	var longCols []longCol
	if len(spec.Vars) > 0 {
		for _, v := range spec.Vars {
			if idx, ok := headerIdx[v.Name]; ok {
				longCols = append(longCols, longCol{inputIdx: idx, name: v.Name, numeric: v.Numeric})
			}
		}
	} else {
		for _, i := range validCols {
			longCols = append(longCols, longCol{inputIdx: i, name: header[i], numeric: colNumeric[i]})
		}
	}

	wideFile, err := os.Create(wideOutPath)
	if err != nil {
		return nil, issues, err
	}
	defer wideFile.Close()

	longFile, err := os.Create(longOutPath)
	if err != nil {
		return nil, issues, err
	}
	defer longFile.Close()

	longSchema := parquet.SchemaOf(new(LongRow))
	wideWriter := parquet.NewWriter(wideFile, wideSchema, parquet.Compression(&parquet.Snappy))
	longWriter := parquet.NewWriter(longFile, longSchema, parquet.Compression(&parquet.Snappy))

	wideBatch := make([]parquet.Row, 0, wideBatchSize)
	longBatch := make([]parquet.Row, 0, longBatchSize)
	numWideCols := len(validCols)

	var rowCount int64
	var longRowCount int64
	numParseErrors := 0

	for {
		rec, err := reader.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, issues, fmt.Errorf("%d행 읽기 오류: %w", rowCount+2, err)
		}
		// Skip completely empty trailing rows.
		if isAllEmpty(rec) {
			continue
		}
		rowCount++

		// Compute response_id.
		respID := buildResponseID(rec, keyIndices, rowCount)

		// Build wide row.
		pRow := make(parquet.Row, numWideCols)
		for _, i := range validCols {
			cIdx := schemaColIdx[i]
			raw := ""
			if i < len(rec) {
				raw = rec[i]
			}
			trimmed := strings.TrimSpace(raw)
			if trimmed == "" {
				pRow[cIdx] = parquet.NullValue().Level(0, 0, cIdx)
				continue
			}
			if colNumeric[i] {
				dec, ok, derr := ParseDecimal38_17(trimmed)
				if derr != nil || !ok {
					numParseErrors++
					if numParseErrors <= maxNumIssues {
						issues = append(issues, kosac.Issue{
							Rule:    "DATA-NUM-PARSE",
							Level:   kosac.R,
							FileNo:  spec.FileID,
							VarName: header[i],
							Actual:  trimmed,
							Message: fmt.Sprintf("%d행의 수치형 변수 %q 값 %q을 숫자로 변환할 수 없습니다.", rowCount+1, header[i], trimmed),
						})
					}
					pRow[cIdx] = parquet.NullValue().Level(0, 0, cIdx)
				} else {
					b := make([]byte, 16)
					copy(b, dec[:])
					pRow[cIdx] = parquet.FixedLenByteArrayValue(b).Level(0, 1, cIdx)
				}
			} else {
				pRow[cIdx] = parquet.ByteArrayValue([]byte(raw)).Level(0, 1, cIdx)
			}
		}
		wideBatch = append(wideBatch, pRow)
		if len(wideBatch) >= wideBatchSize {
			if _, err := wideWriter.WriteRows(wideBatch); err != nil {
				return nil, issues, fmt.Errorf("wide parquet 쓰기 오류: %w", err)
			}
			wideBatch = wideBatch[:0]
		}

		// Build long rows (UNPIVOT INCLUDE NULLS).
		// Column order matches LongRow: 0=study_id, 1=file_id, 2=response_id, 3=variable_name, 4=value_num, 5=value_str.
		studyVal := parquet.ByteArrayValue([]byte(studyID)).Level(0, 0, 0)
		fileVal := parquet.ByteArrayValue([]byte(spec.FileID)).Level(0, 0, 1)
		respVal := parquet.ByteArrayValue([]byte(respID)).Level(0, 0, 2)
		for _, lc := range longCols {
			raw := ""
			if lc.inputIdx < len(rec) {
				raw = rec[lc.inputIdx]
			}
			trimmed := strings.TrimSpace(raw)
			lRow := make(parquet.Row, 6)
			lRow[0] = studyVal
			lRow[1] = fileVal
			lRow[2] = respVal
			lRow[3] = parquet.ByteArrayValue([]byte(lc.name)).Level(0, 0, 3)
			lRow[4] = parquet.NullValue().Level(0, 0, 4)
			lRow[5] = parquet.NullValue().Level(0, 0, 5)
			if trimmed != "" {
				lRow[5] = parquet.ByteArrayValue([]byte(raw)).Level(0, 1, 5)
				if lc.numeric {
					if dec, ok, derr := ParseDecimal38_17(trimmed); derr == nil && ok {
						b := make([]byte, 16)
						copy(b, dec[:])
						lRow[4] = parquet.FixedLenByteArrayValue(b).Level(0, 1, 4)
					}
				}
			}
			longBatch = append(longBatch, lRow)
			longRowCount++
			if len(longBatch) >= longBatchSize {
				if _, err := longWriter.WriteRows(longBatch); err != nil {
					return nil, issues, fmt.Errorf("long parquet 쓰기 오류: %w", err)
				}
				longBatch = longBatch[:0]
			}
		}
	}

	if numParseErrors > maxNumIssues {
		issues = append(issues, kosac.Issue{
			Rule:    "DATA-NUM-PARSE",
			Level:   kosac.R,
			FileNo:  spec.FileID,
			Message: fmt.Sprintf("수치형 변환 오류가 추가로 %d건 더 발생했습니다.", numParseErrors-maxNumIssues),
		})
	}

	if len(wideBatch) > 0 {
		if _, err := wideWriter.WriteRows(wideBatch); err != nil {
			return nil, issues, fmt.Errorf("wide parquet 쓰기 오류: %w", err)
		}
	}
	if len(longBatch) > 0 {
		if _, err := longWriter.WriteRows(longBatch); err != nil {
			return nil, issues, fmt.Errorf("long parquet 쓰기 오류: %w", err)
		}
	}
	if err := wideWriter.Close(); err != nil {
		return nil, issues, fmt.Errorf("wide parquet 마무리 오류: %w", err)
	}
	if err := longWriter.Close(); err != nil {
		return nil, issues, fmt.Errorf("long parquet 마무리 오류: %w", err)
	}

	if rowCount == 0 {
		issues = append(issues, kosac.Issue{
			Rule:    "DATA-EMPTY",
			Level:   kosac.R,
			FileNo:  spec.FileID,
			Message: "응답데이터에 데이터 행이 없습니다.",
		})
	}
	if spec.ExpectedRows > 0 && rowCount != int64(spec.ExpectedRows) {
		issues = append(issues, kosac.Issue{
			Rule:     "DATA-ROW-COUNT",
			Level:    kosac.R,
			FileNo:   spec.FileID,
			Expected: fmt.Sprintf("%d", spec.ExpectedRows),
			Actual:   fmt.Sprintf("%d", rowCount),
			Message:  fmt.Sprintf("응답데이터 행 수(%d)가 코드북 사례 수(%d)와 다릅니다.", rowCount, spec.ExpectedRows),
		})
	}
	if spec.ExpectedRows > 0 && spec.ExpectedCols > 0 {
		expectedLong := int64(spec.ExpectedRows) * int64(spec.ExpectedCols)
		if longRowCount != expectedLong {
			issues = append(issues, kosac.Issue{
				Rule:     "DATA-LONG-COUNT",
				Level:    kosac.R,
				FileNo:   spec.FileID,
				Expected: fmt.Sprintf("%d", expectedLong),
				Actual:   fmt.Sprintf("%d", longRowCount),
				Message:  fmt.Sprintf("long 행 수(%d)가 코드북 caseQnty×varQnty(%d)와 다릅니다.", longRowCount, expectedLong),
			})
		}
	}

	return &DataFileResult{
		FileID:        spec.FileID,
		WideRows:      rowCount,
		WideCols:      numWideCols,
		LongRows:      longRowCount,
		ResponseIDCol: keyLabel,
	}, issues, nil
}

// ValidateExistingParquet inspects a user-supplied wide or long Parquet file
// against the agreed KOSAC Ncloud schema and codebook counts.
func ValidateExistingParquet(spec FileSpec, kind string, path string) (rows int64, cols int, issues []kosac.Issue, err error) {
	f, err := os.Open(path)
	if err != nil {
		return 0, 0, nil, err
	}
	defer f.Close()
	stat, err := f.Stat()
	if err != nil {
		return 0, 0, nil, err
	}
	pf, err := parquet.OpenFile(f, stat.Size())
	if err != nil {
		issues = append(issues, kosac.Issue{
			Rule:    "PARQUET-READ",
			Level:   kosac.R,
			FileNo:  spec.FileID,
			Actual:  err.Error(),
			Message: "Parquet 파일을 읽을 수 없습니다.",
		})
		return 0, 0, issues, nil
	}
	rows = pf.NumRows()
	schema := pf.Schema()
	fields := schema.Fields()
	cols = len(fields)

	colMap := make(map[string]parquet.Field, len(fields))
	for _, fld := range fields {
		colMap[fld.Name()] = fld
	}

	switch kind {
	case "DATA_LONG":
		required := []string{"study_id", "file_id", "response_id", "variable_name", "value_num", "value_str"}
		for _, req := range required {
			if _, ok := colMap[req]; !ok {
				issues = append(issues, kosac.Issue{
					Rule:    "PARQUET-LONG-SCHEMA",
					Level:   kosac.R,
					FileNo:  spec.FileID,
					VarName: req,
					Message: fmt.Sprintf("long Parquet에 필수 열 %q가 없습니다.", req),
				})
			}
		}
		if vf, ok := colMap["value_num"]; ok {
			lt := vf.Type().LogicalType()
			if lt == nil || lt.Decimal == nil || lt.Decimal.Precision != DecimalPrecision || lt.Decimal.Scale != DecimalScale {
				issues = append(issues, kosac.Issue{
					Rule:     "PARQUET-LONG-DECIMAL",
					Level:    kosac.R,
					FileNo:   spec.FileID,
					VarName:  "value_num",
					Expected: "DECIMAL(38,17)",
					Actual:   vf.Type().String(),
					Message:  "long Parquet의 value_num 열은 DECIMAL(38,17) 타입이어야 합니다.",
				})
			}
		}
		if spec.ExpectedRows > 0 && spec.ExpectedCols > 0 {
			expected := int64(spec.ExpectedRows) * int64(spec.ExpectedCols)
			if rows != expected {
				issues = append(issues, kosac.Issue{
					Rule:     "DATA-LONG-COUNT",
					Level:    kosac.R,
					FileNo:   spec.FileID,
					Expected: fmt.Sprintf("%d", expected),
					Actual:   fmt.Sprintf("%d", rows),
					Message:  fmt.Sprintf("long Parquet 행 수(%d)가 코드북 caseQnty×varQnty(%d)와 다릅니다.", rows, expected),
				})
			}
		}
	case "DATA_WIDE":
		if spec.ExpectedRows > 0 && rows != int64(spec.ExpectedRows) {
			issues = append(issues, kosac.Issue{
				Rule:     "DATA-ROW-COUNT",
				Level:    kosac.R,
				FileNo:   spec.FileID,
				Expected: fmt.Sprintf("%d", spec.ExpectedRows),
				Actual:   fmt.Sprintf("%d", rows),
				Message:  fmt.Sprintf("wide Parquet 행 수(%d)가 코드북 사례 수(%d)와 다릅니다.", rows, spec.ExpectedRows),
			})
		}
		for _, v := range spec.Vars {
			if _, ok := colMap[v.Name]; !ok {
				issues = append(issues, kosac.Issue{
					Rule:    "DATA-COL-MISSING",
					Level:   kosac.R,
					FileNo:  spec.FileID,
					VarName: v.Name,
					Message: fmt.Sprintf("코드북에 정의된 변수 %q가 wide Parquet 열에 없습니다.", v.Name),
				})
			}
		}
	}
	return rows, cols, issues, nil
}

func resolveResponseIDCols(header []string, headerIdx map[string]int, spec FileSpec, override string) ([]int, string) {
	if override != "" {
		if idx, ok := headerIdx[override]; ok {
			return []int{idx}, override
		}
	}
	var idxs []int
	var names []string
	for _, k := range spec.KeyVars {
		if idx, ok := headerIdx[k]; ok {
			idxs = append(idxs, idx)
			names = append(names, k)
		}
	}
	if len(idxs) > 0 {
		return idxs, strings.Join(names, "+")
	}
	for _, candidate := range []string{"walla_response_id", "response_id", "RESPONSE_ID", "ID", "id", "CASEID", "case_id"} {
		if idx, ok := headerIdx[candidate]; ok {
			return []int{idx}, candidate
		}
	}
	return nil, "(row_number)"
}

func buildResponseID(rec []string, keyIndices []int, rowNum int64) string {
	if len(keyIndices) == 0 {
		return fmt.Sprintf("%d", rowNum)
	}
	if len(keyIndices) == 1 {
		idx := keyIndices[0]
		if idx < len(rec) && strings.TrimSpace(rec[idx]) != "" {
			return strings.TrimSpace(rec[idx])
		}
		return fmt.Sprintf("%d", rowNum)
	}
	parts := make([]string, 0, len(keyIndices))
	for _, idx := range keyIndices {
		if idx < len(rec) {
			parts = append(parts, strings.TrimSpace(rec[idx]))
		} else {
			parts = append(parts, "")
		}
	}
	joined := strings.Join(parts, "|")
	if strings.Trim(joined, "|") == "" {
		return fmt.Sprintf("%d", rowNum)
	}
	return joined
}

func isAllEmpty(rec []string) bool {
	for _, cell := range rec {
		if strings.TrimSpace(cell) != "" {
			return false
		}
	}
	return true
}
