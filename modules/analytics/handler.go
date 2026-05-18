package analytics

import (
	"backend/models"
	"backend/pkg/response"
	"encoding/csv"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/go-pdf/fpdf"
	"github.com/labstack/echo/v4"
	"gorm.io/gorm"
)

// handler is the unexported analytics HTTP handler implementation.
type handler struct {
	service Service
}

// Compile-time interface check
var _ Handler = (*handler)(nil)

// GetDashboardStats handles GET /api/v1/analytics/dashboard
func (h *handler) GetDashboardStats(c echo.Context) error {
	db := c.Get("db").(*gorm.DB)
	actor, ok := c.Get("user").(*models.User)
	if !ok {
		return c.JSON(http.StatusUnauthorized, response.Error("Unauthorized"))
	}
	tenantID, _ := c.Get("tenantID").(string)

	dto, err := h.service.GetDashboardStats(db, tenantID, actor)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error(err.Error()))
	}
	return c.JSON(http.StatusOK, response.Success(dto))
}

// ExportDocumentsCSV handles GET /api/v1/analytics/export/csv
func (h *handler) ExportDocumentsCSV(c echo.Context) error {
	db := c.Get("db").(*gorm.DB)
	actor, ok := c.Get("user").(*models.User)
	if !ok {
		return c.JSON(http.StatusUnauthorized, response.Error("Unauthorized"))
	}

	filters := parseAnalyticsFilters(c)
	docs, err := h.service.GetDocumentList(db, actor, filters)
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
		_ = w.Write([]string{
			d.ID,
			d.Title,
			d.DocumentType,
			d.Category,
			d.Status,
			d.VisibilityLevel,
			d.DepartmentName,
			d.OwnerFullName,
			fmt.Sprintf("%.1f", float64(d.FileSize)/1024),
			d.CreatedAt.Format("2006-01-02 15:04"),
		})
	}
	return nil
}

// ExportAnalyticsPDF handles GET /api/v1/analytics/export/pdf
func (h *handler) ExportAnalyticsPDF(c echo.Context) error {
	db := c.Get("db").(*gorm.DB)
	actor, ok := c.Get("user").(*models.User)
	if !ok {
		return c.JSON(http.StatusUnauthorized, response.Error("Unauthorized"))
	}
	tenantID, _ := c.Get("tenantID").(string)

	stats, err := h.service.GetDashboardStats(db, tenantID, actor)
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

	// ── By Status ──────────────────────────────────────────────────────────────
	pdf.SetFont("Arial", "B", 12)
	pdf.CellFormat(190, 9, "Documents by Status", "B", 1, "L", false, 0, "")
	pdf.Ln(2)
	statusRows := make([][]string, len(stats.ByStatus))
	for i, r := range stats.ByStatus {
		statusRows[i] = []string{r.Key, fmt.Sprintf("%d", r.Count)}
	}
	renderTable(pdf, []string{"Status", "Count"}, statusRows, []float64{130, 60})
	pdf.Ln(6)

	// ── By Visibility ──────────────────────────────────────────────────────────
	pdf.SetFont("Arial", "B", 12)
	pdf.CellFormat(190, 9, "Documents by Visibility", "B", 1, "L", false, 0, "")
	pdf.Ln(2)
	visRows := make([][]string, len(stats.ByVisibility))
	for i, r := range stats.ByVisibility {
		visRows[i] = []string{r.Key, fmt.Sprintf("%d", r.Count)}
	}
	renderTable(pdf, []string{"Visibility", "Count"}, visRows, []float64{130, 60})
	pdf.Ln(6)

	// ── Top Uploaders ──────────────────────────────────────────────────────────
	if len(stats.TopUploaders) > 0 {
		pdf.SetFont("Arial", "B", 12)
		pdf.CellFormat(190, 9, "Top 10 Uploaders", "B", 1, "L", false, 0, "")
		pdf.Ln(2)
		uploaderRows := make([][]string, len(stats.TopUploaders))
		for i, u := range stats.TopUploaders {
			uploaderRows[i] = []string{u.FullName, u.Email, fmt.Sprintf("%d", u.Documents)}
		}
		renderTable(pdf, []string{"Name", "Email", "Documents"}, uploaderRows, []float64{60, 65, 65})
		pdf.Ln(6)
	}

	// ── By Department ──────────────────────────────────────────────────────────
	if len(stats.ByDepartment) > 0 {
		pdf.SetFont("Arial", "B", 12)
		pdf.CellFormat(190, 9, "Documents by Department", "B", 1, "L", false, 0, "")
		pdf.Ln(2)
		deptRows := make([][]string, len(stats.ByDepartment))
		for i, d := range stats.ByDepartment {
			deptRows[i] = []string{d.DepartmentName, fmt.Sprintf("%d", d.TotalDocuments), fmt.Sprintf("%d", d.Restricted), fmt.Sprintf("%d", d.Public)}
		}
		renderTable(pdf, []string{"Department", "Total", "Restricted", "Public"}, deptRows, []float64{70, 40, 40, 40})
		pdf.Ln(6)
	}

	c.Response().Header().Set(echo.HeaderContentType, "application/pdf")
	c.Response().Header().Set(echo.HeaderContentDisposition,
		fmt.Sprintf(`attachment;filename=analytics_%s.pdf`, time.Now().Format("20060102")))
	c.Response().WriteHeader(http.StatusOK)

	return pdf.Output(c.Response().Writer)
}

// ── Helper Functions ──────────────────────────────────────────────────────

// parseAnalyticsFilters extracts analytics filter parameters from the request.
func parseAnalyticsFilters(c echo.Context) *AnalyticsFilters {
	filters := &AnalyticsFilters{}

	// Parse dates
	if startStr := c.QueryParam("start_date"); startStr != "" {
		if t, err := time.Parse("2006-01-02", startStr); err == nil {
			filters.StartDate = &t
		}
	}
	if endStr := c.QueryParam("end_date"); endStr != "" {
		if t, err := time.Parse("2006-01-02", endStr); err == nil {
			filters.EndDate = &t
		}
	}

	// Parse department ID
	if deptID := c.QueryParam("department_id"); deptID != "" {
		filters.DepartmentID = &deptID
	}

	// Parse granularity (default: month)
	if g := c.QueryParam("granularity"); g != "" {
		filters.Granularity = g
	} else {
		filters.Granularity = "month"
	}

	// Parse pagination
	if limit := c.QueryParam("limit"); limit != "" {
		if l, err := strconv.Atoi(limit); err == nil && l > 0 {
			filters.Limit = l
		}
	}
	if offset := c.QueryParam("offset"); offset != "" {
		if o, err := strconv.Atoi(offset); err == nil && o >= 0 {
			filters.Offset = o
		}
	}

	return filters
}

// renderTable renders a table in PDF with the given headers, rows, and column widths.
func renderTable(pdf *fpdf.Fpdf, headers []string, rows [][]string, colWidths []float64) {
	pdf.SetFont("Arial", "B", 9)
	for i, h := range headers {
		pdf.CellFormat(colWidths[i], 7, h, "1", 0, "L", true, 0, "")
	}
	pdf.Ln(-1)

	pdf.SetFont("Arial", "", 8)
	for _, row := range rows {
		for i, cell := range row {
			pdf.CellFormat(colWidths[i], 6, cell, "1", 0, "L", false, 0, "")
		}
		pdf.Ln(-1)
	}
}
