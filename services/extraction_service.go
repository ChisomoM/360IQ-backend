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
	"strings"

	config "backend/pkg"

	"github.com/ledongthuc/pdf"
	"github.com/minio/minio-go/v7"
)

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

	bucketName := strings.ReplaceAll(tenantID, "_", "-") // MinIO does not allow underscores in bucket names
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
