package services

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/csv"
	"encoding/xml"
	"fmt"
	"io"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"backend/models"
	config "backend/pkg"

	"github.com/ledongthuc/pdf"
	"github.com/minio/minio-go/v7"
	"github.com/xuri/excelize/v2"
)

// ColumnKind indicates whether a spreadsheet column contains numeric or categorical data.
type ColumnKind string

const (
	ColumnNumeric     ColumnKind = "numeric"
	ColumnCategorical ColumnKind = "categorical"
)

// ColumnMeta holds metadata for a single column header.
type ColumnMeta struct {
	Name string     `json:"name"`
	Kind ColumnKind `json:"kind"`
}

// SheetData holds the parsed content of one worksheet.
type SheetData struct {
	Name    string          `json:"name"`
	Columns []ColumnMeta    `json:"columns"`
	Rows    [][]interface{} `json:"rows"`
}

// SpreadsheetData is the structured response returned by ExtractTableData.
type SpreadsheetData struct {
	Sheets []SheetData `json:"sheets"`
}

// ComparisonSeries holds projected row data for one document in a side-by-side comparison.
type ComparisonSeries struct {
	DocumentID string          `json:"document_id"`
	Title      string          `json:"title"`
	FileName   string          `json:"file_name"`
	Rows       [][]interface{} `json:"rows"`
}

// ComparisonData is the structured response for a multi-document comparison.
type ComparisonData struct {
	SharedColumns []ColumnMeta       `json:"shared_columns"`
	Series        []ComparisonSeries `json:"series"`
}

// ExtractionService downloads files from MinIO and extracts their text content
// for use by the AI service.
type ExtractionService struct {
	minioClient *minio.Client
	cfg         *config.Config
}

func NewExtractionService(minioClient *minio.Client, cfg *config.Config) *ExtractionService {
	return &ExtractionService{
		minioClient: minioClient,
		cfg:         cfg,
	}
}

// ExtractText fetches an object from MinIO (using tenantID as the bucket) and
// returns its plain-text content based on the file extension.
func (s *ExtractionService) ExtractText(tenantID, filePath string) (string, error) {
	if s.minioClient == nil {
		return "", fmt.Errorf("storage client not initialised")
	}

	bucketName, err := sanitizeBucketName(tenantID)
	if err != nil {
		return "", fmt.Errorf("invalid bucket name: %w", err)
	}
	obj, err := s.minioClient.GetObject(context.Background(), bucketName, filePath, minio.GetObjectOptions{})
	if err != nil {
		return "", fmt.Errorf("fetching file from storage: %w", err)
	}
	defer obj.Close()

	data, err := io.ReadAll(obj)
	if err != nil {
		return "", fmt.Errorf("reading file data: %w", err)
	}

	ext := strings.ToLower(filepath.Ext(filePath))
	switch ext {
	case ".txt":
		return string(data), nil
	case ".csv":
		return extractCSV(data)
	case ".docx", ".doc":
		return extractDOCX(data)
	case ".xlsx", ".xls":
		return extractXLSX(data)
	case ".pdf":
		return extractPDF(data)
	default:
		return "", fmt.Errorf("text extraction not supported for file type: %s", ext)
	}
}

func extractCSV(data []byte) (string, error) {
	reader := csv.NewReader(bytes.NewReader(data))
	records, err := reader.ReadAll()
	if err != nil {
		return "", fmt.Errorf("parsing CSV: %w", err)
	}
	var sb strings.Builder
	for _, row := range records {
		sb.WriteString(strings.Join(row, " | "))
		sb.WriteString("\n")
	}
	return sb.String(), nil
}

// extractDOCX unzips a .docx file and parses text from word/document.xml.
func extractDOCX(data []byte) (string, error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return "", fmt.Errorf("opening docx archive: %w", err)
	}
	for _, f := range zr.File {
		if f.Name == "word/document.xml" {
			rc, err := f.Open()
			if err != nil {
				return "", err
			}
			defer rc.Close()
			return xmlCharData(rc)
		}
	}
	return "", fmt.Errorf("word/document.xml not found inside docx")
}

// extractXLSX unzips an .xlsx file and pulls text from the shared strings table.
// This is the lightweight text-only path used by the AI summarizer.
func extractXLSX(data []byte) (string, error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return "", fmt.Errorf("opening xlsx archive: %w", err)
	}
	for _, f := range zr.File {
		if f.Name == "xl/sharedStrings.xml" {
			rc, err := f.Open()
			if err != nil {
				return "", err
			}
			defer rc.Close()
			return xmlCharData(rc)
		}
	}
	// No shared strings means the file may only have inline numbers — return empty gracefully.
	return "", nil
}

// ParseFormattedNumber attempts to parse a string into a float64, handling common
// Excel/CSV number formats like comma separators, currency symbols, and percentages.
func ParseFormattedNumber(s string) (float64, error) {
	if s == "" {
		return 0, fmt.Errorf("empty string")
	}

	// Remove common formatting characters
	cleaned := strings.TrimSpace(s)
	cleaned = strings.ReplaceAll(cleaned, ",", "")     // Remove comma separators
	cleaned = strings.ReplaceAll(cleaned, "$", "")     // Remove dollar signs
	cleaned = strings.ReplaceAll(cleaned, "€", "")     // Remove euro signs
	cleaned = strings.ReplaceAll(cleaned, "£", "")     // Remove pound signs
	cleaned = strings.ReplaceAll(cleaned, "¥", "")     // Remove yen signs
	cleaned = strings.ReplaceAll(cleaned, "%", "")     // Remove percentage signs
	cleaned = strings.TrimSpace(cleaned)

	// Handle parentheses for negative numbers (accounting format)
	if strings.HasPrefix(cleaned, "(") && strings.HasSuffix(cleaned, ")") {
		cleaned = "-" + cleaned[1:len(cleaned)-1]
	}

	// Parse the cleaned string
	return strconv.ParseFloat(cleaned, 64)
}

// ─── Structured table extraction ────────────────────────────────────────────

// ExtractTableData fetches a spreadsheet from MinIO and returns structured
// row/column data suitable for chart rendering. Supports .xlsx, .xls, and .csv.
func (s *ExtractionService) ExtractTableData(tenantID, filePath string) (*SpreadsheetData, error) {
	if s.minioClient == nil {
		return nil, fmt.Errorf("storage client not initialised")
	}

	ext := strings.ToLower(filepath.Ext(filePath))
	if ext != ".xlsx" && ext != ".xls" && ext != ".csv" {
		return nil, fmt.Errorf("chart data extraction not supported for file type: %s", ext)
	}

	bucketName, err := sanitizeBucketName(tenantID)
	if err != nil {
		return nil, fmt.Errorf("invalid bucket name: %w", err)
	}

	obj, err := s.minioClient.GetObject(context.Background(), bucketName, filePath, minio.GetObjectOptions{})
	if err != nil {
		return nil, fmt.Errorf("fetching file from storage: %w", err)
	}
	defer obj.Close()

	data, err := io.ReadAll(obj)
	if err != nil {
		return nil, fmt.Errorf("reading file data: %w", err)
	}

	if ext == ".csv" {
		return extractCSVTableData(data)
	}
	return extractXLSXTableData(data)
}

// extractXLSXTableData parses an xlsx/xls byte slice into a SpreadsheetData using excelize.
func extractXLSXTableData(data []byte) (*SpreadsheetData, error) {
	f, err := excelize.OpenReader(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("opening xlsx: %w", err)
	}
	defer f.Close()

	var result SpreadsheetData

	for _, sheetName := range f.GetSheetList() {
		rows, err := f.GetRows(sheetName)
		if err != nil || len(rows) == 0 {
			continue
		}

		headers := rows[0]
		dataRows := rows[1:]
		colCount := len(headers)
		if colCount == 0 {
			continue
		}

		kinds := inferColumnKinds(headers, dataRows)

		var parsedRows [][]interface{}
		for _, row := range dataRows {
			// Skip completely blank rows
			blank := true
			for _, cell := range row {
				if strings.TrimSpace(cell) != "" {
					blank = false
					break
				}
			}
			if blank {
				continue
			}

			parsed := make([]interface{}, colCount)
			for i := 0; i < colCount; i++ {
				var cell string
				if i < len(row) {
					cell = strings.TrimSpace(row[i])
				}
				if kinds[i] == ColumnNumeric {
					if v, err := ParseFormattedNumber(cell); err == nil {
						parsed[i] = v
					} else {
						parsed[i] = nil
					}
				} else {
					parsed[i] = cell
				}
			}
			parsedRows = append(parsedRows, parsed)
		}

		columns := make([]ColumnMeta, colCount)
		for i, h := range headers {
			columns[i] = ColumnMeta{Name: h, Kind: kinds[i]}
		}

		result.Sheets = append(result.Sheets, SheetData{
			Name:    sheetName,
			Columns: columns,
			Rows:    parsedRows,
		})
	}

	if len(result.Sheets) == 0 {
		return nil, fmt.Errorf("no readable sheets found in spreadsheet")
	}
	return &result, nil
}

// extractCSVTableData parses a CSV byte slice into a single-sheet SpreadsheetData.
func extractCSVTableData(data []byte) (*SpreadsheetData, error) {
	reader := csv.NewReader(bytes.NewReader(data))
	records, err := reader.ReadAll()
	if err != nil {
		return nil, fmt.Errorf("parsing CSV: %w", err)
	}
	if len(records) == 0 {
		return nil, fmt.Errorf("CSV file is empty")
	}

	headers := records[0]
	dataRows := records[1:]
	colCount := len(headers)

	kinds := inferColumnKinds(headers, dataRows)

	var parsedRows [][]interface{}
	for _, row := range dataRows {
		parsed := make([]interface{}, colCount)
		for i := 0; i < colCount; i++ {
			var cell string
			if i < len(row) {
				cell = strings.TrimSpace(row[i])
			}
			if kinds[i] == ColumnNumeric {
				if v, err := ParseFormattedNumber(cell); err == nil {
					parsed[i] = v
				} else {
					parsed[i] = nil
				}
			} else {
				parsed[i] = cell
			}
		}
		parsedRows = append(parsedRows, parsed)
	}

	columns := make([]ColumnMeta, colCount)
	for i, h := range headers {
		columns[i] = ColumnMeta{Name: h, Kind: kinds[i]}
	}

	return &SpreadsheetData{
		Sheets: []SheetData{{
			Name:    "Sheet1",
			Columns: columns,
			Rows:    parsedRows,
		}},
	}, nil
}

// CompareDocuments extracts and aligns tabular data from multiple spreadsheet documents
// for side-by-side chart rendering. Uses only the first sheet from each document.
// Only columns whose names appear in ALL documents (case-insensitive) are returned.
func (s *ExtractionService) CompareDocuments(tenantID string, docs []models.Document) (*ComparisonData, error) {
	type sheetResult struct {
		sheet *SheetData
		err   error
	}

	results := make([]sheetResult, len(docs))
	var wg sync.WaitGroup
	for i, doc := range docs {
		wg.Add(1)
		go func(i int, doc models.Document) {
			defer wg.Done()
			data, err := s.ExtractTableData(tenantID, doc.FilePath)
			if err != nil {
				results[i] = sheetResult{err: err}
				return
			}
			if len(data.Sheets) == 0 {
				results[i] = sheetResult{err: fmt.Errorf("document %q has no readable sheets", doc.Title)}
				return
			}
			first := data.Sheets[0]
			results[i] = sheetResult{sheet: &first}
		}(i, doc)
	}
	wg.Wait()

	for _, r := range results {
		if r.err != nil {
			return nil, r.err
		}
	}

	// Build per-document column lookup: lowercase name → ColumnMeta
	colMaps := make([]map[string]ColumnMeta, len(results))
	for i, r := range results {
		m := make(map[string]ColumnMeta, len(r.sheet.Columns))
		for _, c := range r.sheet.Columns {
			m[strings.ToLower(c.Name)] = c
		}
		colMaps[i] = m
	}

	// Intersection: keep columns from the first doc that are present in all others
	var sharedCols []ColumnMeta
	for _, col := range results[0].sheet.Columns {
		lower := strings.ToLower(col.Name)
		inAll := true
		for j := 1; j < len(colMaps); j++ {
			if _, ok := colMaps[j][lower]; !ok {
				inAll = false
				break
			}
		}
		if inAll {
			sharedCols = append(sharedCols, col)
		}
	}
	if len(sharedCols) == 0 {
		return nil, fmt.Errorf("no matching column names found across the selected documents")
	}

	// Map shared column lower-name → index in sharedCols slice
	sharedIdx := make(map[string]int, len(sharedCols))
	for i, c := range sharedCols {
		sharedIdx[strings.ToLower(c.Name)] = i
	}

	// Project each document's rows to the shared column set
	series := make([]ComparisonSeries, len(docs))
	for i, doc := range docs {
		sheet := results[i].sheet

		// Map: shared-column index → original column index in this sheet
		colIndexMap := make(map[int]int, len(sharedCols))
		for j, c := range sheet.Columns {
			if si, ok := sharedIdx[strings.ToLower(c.Name)]; ok {
				colIndexMap[si] = j
			}
		}

		projected := make([][]interface{}, 0, len(sheet.Rows))
		for _, row := range sheet.Rows {
			projRow := make([]interface{}, len(sharedCols))
			for si := range sharedCols {
				if origIdx, ok := colIndexMap[si]; ok && origIdx < len(row) {
					projRow[si] = row[origIdx]
				}
			}
			projected = append(projected, projRow)
		}

		series[i] = ComparisonSeries{
			DocumentID: doc.ID.String(),
			Title:      doc.Title,
			FileName:   doc.FileName,
			Rows:       projected,
		}
	}

	return &ComparisonData{
		SharedColumns: sharedCols,
		Series:        series,
	}, nil
}

// inferColumnKinds samples up to 10 rows per column and tags each as numeric or
// categorical based on whether ≥60% of non-empty values parse as float64.
func inferColumnKinds(headers []string, rows [][]string) []ColumnKind {
	const sampleSize = 10
	colCount := len(headers)
	kinds := make([]ColumnKind, colCount)

	for i := 0; i < colCount; i++ {
		numericCount := 0
		totalCount := 0
		for _, row := range rows {
			if totalCount >= sampleSize {
				break
			}
			if i >= len(row) {
				continue
			}
			cell := strings.TrimSpace(row[i])
			if cell == "" {
				continue
			}
			totalCount++
			if _, err := ParseFormattedNumber(cell); err == nil {
				numericCount++
			}
		}
		if totalCount > 0 && float64(numericCount)/float64(totalCount) >= 0.6 {
			kinds[i] = ColumnNumeric
		} else {
			kinds[i] = ColumnCategorical
		}
	}
	return kinds
}

// xmlCharData decodes an XML stream and concatenates all character data tokens.
func xmlCharData(r io.Reader) (string, error) {
	var sb strings.Builder
	dec := xml.NewDecoder(r)
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			break // return what we have so far
		}
		if cd, ok := tok.(xml.CharData); ok {
			text := strings.TrimSpace(string(cd))
			if text != "" {
				sb.WriteString(text)
				sb.WriteString(" ")
			}
		}
	}
	return sb.String(), nil
}

// extractPDF extracts plain text from a PDF using ledongthuc/pdf.
func extractPDF(data []byte) (string, error) {
	r, err := pdf.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return "", fmt.Errorf("reading pdf: %w", err)
	}
	var sb strings.Builder
	for i := 1; i <= r.NumPage(); i++ {
		page := r.Page(i)
		if page.V.IsNull() {
			continue
		}
		text, err := page.GetPlainText(nil)
		if err != nil {
			continue
		}
		sb.WriteString(text)
		sb.WriteString("\n")
	}
	return sb.String(), nil
}

// ExtractPages returns the text of a file page by page, for callers that need to
// say where something was found (ContractIQ citations). PDFs give one entry per
// page; .docx and .txt have no pages and give one entry. ExtractText is unchanged.
func ExtractPages(data []byte, ext string) (pages []string, err error) {
	switch strings.ToLower(ext) {
	case ".pdf":
		defer func() {
			if r := recover(); r != nil { // a damaged PDF can make the reader panic
				pages, err = nil, fmt.Errorf("reading pdf: %v", r)
			}
		}()
		r, err := pdf.NewReader(bytes.NewReader(data), int64(len(data)))
		if err != nil {
			return nil, fmt.Errorf("reading pdf: %w", err)
		}
		out := make([]string, 0, r.NumPage())
		for i := 1; i <= r.NumPage(); i++ {
			page := r.Page(i)
			text := ""
			if !page.V.IsNull() {
				if t, err := page.GetPlainText(nil); err == nil {
					text = t
				}
			}
			out = append(out, text)
		}
		return out, nil
	case ".docx":
		t, err := extractDOCX(data)
		if err != nil {
			return nil, err
		}
		return []string{t}, nil
	case ".txt":
		return []string{string(data)}, nil
	}
	return nil, fmt.Errorf("text extraction not supported for file type: %s", ext)
}
