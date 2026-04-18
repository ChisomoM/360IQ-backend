package handlers

import (
	"backend/models"
	"backend/pkg/response"
	"backend/services"
	"bytes"
	"encoding/csv"
	"fmt"
	"net/http"
	"time"

	"github.com/go-pdf/fpdf"
	"github.com/labstack/echo/v4"
	"gorm.io/gorm"
)

type AnalyticsHandler struct {
	analyticsService *services.AnalyticsService
}

func NewAnalyticsHandler(as *services.AnalyticsService) *AnalyticsHandler {
	return &AnalyticsHandler{
		analyticsService: as,
	}
}

// GetDashboardStats returns aggregated document analytics.
// GET /api/v1/analytics/dashboard
func (h *AnalyticsHandler) GetDashboardStats(c echo.Context) error {
	db, ok := c.Get("db").(*gorm.DB)
	if !ok {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}
	actor, ok := c.Get("user").(*models.User)
	if !ok {
		return c.JSON(http.StatusUnauthorized, response.Error("Unauthorized"))
	}
	tenantID, _ := c.Get("tenantID").(string)
	stats, err := h.analyticsService.GetDashboardStats(db, tenantID, actor)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error(err.Error()))
	}
	return c.JSON(http.StatusOK, response.Success(stats))
}

// ExportDocumentsCSV exports the scoped document list as a CSV file.
// GET /api/v1/analytics/export/csv
func (h *AnalyticsHandler) ExportDocumentsCSV(c echo.Context) error {
	db, ok := c.Get("db").(*gorm.DB)
	if !ok {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}
	actor, ok := c.Get("user").(*models.User)
	if !ok {
		return c.JSON(http.StatusUnauthorized, response.Error("Unauthorized"))
	}
	filters, err := parseAnalyticsFilters(c)
	if err != nil {
		return c.JSON(http.StatusBadRequest, response.Error(err.Error()))
	}
	docs, err := h.analyticsService.GetDocumentList(db, actor, filters)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error(err.Error()))
	}

	c.Response().Header().Set(echo.HeaderContentType, "text/csv")
	c.Response().Header().Set(echo.HeaderContentDisposition,
		fmt.Sprintf(`attachment;filename=documents_%s.csv`, time.Now().Format("20060102")))
	c.Response().WriteHeader(http.StatusOK)

	w := csv.NewWriter(c.Response().Writer)
	defer w.Flush()

	_ = w.Write([]string{"ID", "Title", "Type", "Category", "Status", "Visibility", "Department", "Uploaded By", "File Size (KB)", "Created At"})
	for _, d := range docs {
		deptName := ""
		if d.Department != nil {
			deptName = d.Department.Name
		}
		uploaderName := fmt.Sprintf("%s %s", d.Owner.FirstName, d.Owner.LastName)
		_ = w.Write([]string{
			d.ID.String(),
			d.Title,
			d.DocumentType,
			d.Category,
			d.Status,
			d.VisibilityLevel,
			deptName,
			uploaderName,
			fmt.Sprintf("%.1f", float64(d.FileSize)/1024),
			d.CreatedAt.Format("2006-01-02 15:04"),
		})
	}
	return nil
}

// ExportAnalyticsPDF exports the analytics dashboard summary as a PDF report.
// GET /api/v1/analytics/export/pdf
func (h *AnalyticsHandler) ExportAnalyticsPDF(c echo.Context) error {
	db, ok := c.Get("db").(*gorm.DB)
	if !ok {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}
	actor, ok := c.Get("user").(*models.User)
	if !ok {
		return c.JSON(http.StatusUnauthorized, response.Error("Unauthorized"))
	}
	tenantID, _ := c.Get("tenantID").(string)
	stats, err := h.analyticsService.GetDashboardStats(db, tenantID, actor)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error(err.Error()))
	}

	pdf := fpdf.New("P", "mm", "A4", "")
	pdf.AddPage()

	// ── Header ───────────────────────────────────────────────────────────────
	pdf.SetFont("Arial", "B", 18)
	pdf.CellFormat(190, 12, "UNIDIMS Document Analytics Report", "", 1, "C", false, 0, "")
	pdf.SetFont("Arial", "", 10)
	pdf.CellFormat(190, 7, "University of Lusaka — Document Intelligence Management System", "", 1, "C", false, 0, "")
	pdf.SetFont("Arial", "I", 9)
	pdf.CellFormat(190, 7, fmt.Sprintf("Generated: %s", time.Now().Format("02 Jan 2006, 15:04 MST")), "", 1, "C", false, 0, "")
	pdf.Ln(6)

	// ── Summary ──────────────────────────────────────────────────────────────
	pdf.SetFont("Arial", "B", 12)
	pdf.CellFormat(190, 9, "Summary", "B", 1, "L", false, 0, "")
	pdf.Ln(2)
	summaryRows := [][]string{
		{"Total Documents", fmt.Sprintf("%d", stats.TotalDocuments)},
		{"Active", fmt.Sprintf("%d", stats.TotalActive)},
		{"Archived", fmt.Sprintf("%d", stats.TotalArchived)},
		{"Workflows — Total / Approved / Pending", fmt.Sprintf("%d / %d / %d", stats.WorkflowStats.Total, stats.WorkflowStats.Approved, stats.WorkflowStats.Pending)},
		{"Workflow Completion Rate", fmt.Sprintf("%.1f%%", stats.WorkflowStats.CompletionRate)},
		{"Signatures — Total / Signed / Pending", fmt.Sprintf("%d / %d / %d", stats.SignatureStats.Total, stats.SignatureStats.Signed, stats.SignatureStats.Pending)},
	}
	renderTable(pdf, []string{"Metric", "Value"}, summaryRows, []float64{130, 60})
	pdf.Ln(6)

	// ── By Type ───────────────────────────────────────────────────────────────
	pdf.SetFont("Arial", "B", 12)
	pdf.CellFormat(190, 9, "Documents by Type", "B", 1, "L", false, 0, "")
	pdf.Ln(2)
	typeRows := make([][]string, len(stats.ByType))
	for i, r := range stats.ByType {
		typeRows[i] = []string{r.Key, fmt.Sprintf("%d", r.Count)}
	}
	renderTable(pdf, []string{"Type", "Count"}, typeRows, []float64{130, 60})
	pdf.Ln(6)

	// ── Upload Trend ──────────────────────────────────────────────────────────
	pdf.SetFont("Arial", "B", 12)
	pdf.CellFormat(190, 9, "Upload Trend (Last 6 Months)", "B", 1, "L", false, 0, "")
	pdf.Ln(2)
	trendRows := make([][]string, len(stats.UploadTrend))
	for i, r := range stats.UploadTrend {
		trendRows[i] = []string{r.Month, fmt.Sprintf("%d", r.Count)}
	}
	renderTable(pdf, []string{"Month", "Uploads"}, trendRows, []float64{130, 60})
	pdf.Ln(6)

	// ── By Department ─────────────────────────────────────────────────────────
	if len(stats.ByDepartment) > 0 {
		pdf.SetFont("Arial", "B", 12)
		pdf.CellFormat(190, 9, "Documents by Department", "B", 1, "L", false, 0, "")
		pdf.Ln(2)
		deptRows := make([][]string, len(stats.ByDepartment))
		for i, r := range stats.ByDepartment {
			deptRows[i] = []string{r.DepartmentName, fmt.Sprintf("%d", r.TotalDocuments), fmt.Sprintf("%d", r.Public), fmt.Sprintf("%d", r.Restricted)}
		}
		renderTable(pdf, []string{"Department", "Total", "Public", "Restricted"}, deptRows, []float64{80, 37, 37, 36})
		pdf.Ln(6)
	}

	// ── Top Uploaders ─────────────────────────────────────────────────────────
	if len(stats.TopUploaders) > 0 {
		pdf.SetFont("Arial", "B", 12)
		pdf.CellFormat(190, 9, "Top Uploaders", "B", 1, "L", false, 0, "")
		pdf.Ln(2)
		upRows := make([][]string, len(stats.TopUploaders))
		for i, r := range stats.TopUploaders {
			upRows[i] = []string{r.FullName, r.Email, fmt.Sprintf("%d", r.Documents)}
		}
		renderTable(pdf, []string{"Name", "Email", "Documents"}, upRows, []float64{60, 90, 40})
	}

	// ── Output ────────────────────────────────────────────────────────────────
	var buf bytes.Buffer
	if err := pdf.Output(&buf); err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Failed to generate PDF: "+err.Error()))
	}
	filename := fmt.Sprintf("analytics_%s.pdf", time.Now().Format("20060102"))
	c.Response().Header().Set(echo.HeaderContentDisposition, "attachment;filename="+filename)
	return c.Blob(http.StatusOK, "application/pdf", buf.Bytes())
}

// renderTable draws a simple bordered table onto the PDF.
func renderTable(pdf *fpdf.Fpdf, headers []string, rows [][]string, widths []float64) {
	pdf.SetFillColor(30, 80, 162)
	pdf.SetTextColor(255, 255, 255)
	pdf.SetFont("Arial", "B", 9)
	for i, h := range headers {
		pdf.CellFormat(widths[i], 8, h, "1", 0, "C", true, 0, "")
	}
	pdf.Ln(-1)

	pdf.SetTextColor(0, 0, 0)
	pdf.SetFont("Arial", "", 9)
	for ri, row := range rows {
		if ri%2 == 0 {
			pdf.SetFillColor(240, 245, 255)
		} else {
			pdf.SetFillColor(255, 255, 255)
		}
		for i, cell := range row {
			pdf.CellFormat(widths[i], 7, cell, "1", 0, "L", true, 0, "")
		}
		pdf.Ln(-1)
	}
}

// parseAnalyticsFilters reads common query params into an AnalyticsFilters struct.
func parseAnalyticsFilters(c echo.Context) (*models.AnalyticsFilters, error) {
	filters := &models.AnalyticsFilters{}
	if v := c.QueryParam("start_date"); v != "" {
		t, err := time.Parse("2006-01-02", v)
		if err != nil {
			return nil, fmt.Errorf("invalid start_date, use YYYY-MM-DD")
		}
		filters.StartDate = &t
	}
	if v := c.QueryParam("end_date"); v != "" {
		t, err := time.Parse("2006-01-02", v)
		if err != nil {
			return nil, fmt.Errorf("invalid end_date, use YYYY-MM-DD")
		}
		filters.EndDate = &t
	}
	if v := c.QueryParam("department_id"); v != "" {
		filters.DepartmentID = &v
	}
	if v := c.QueryParam("limit"); v != "" {
		fmt.Sscanf(v, "%d", &filters.Limit)
	}
	if v := c.QueryParam("offset"); v != "" {
		fmt.Sscanf(v, "%d", &filters.Offset)
	}
	return filters, nil
}
