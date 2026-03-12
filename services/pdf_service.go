package services

import (
	"backend/models"
	"bytes"
	"fmt"

	"github.com/go-pdf/fpdf"
)

type PDFService struct {
}

func NewPDFService() *PDFService {
	return &PDFService{}
}

// GenerateMembershipForm generates a PDF membership form for a teacher
func (s *PDFService) GenerateMembershipForm(user *models.User) ([]byte, error) {
	pdf := fpdf.New("P", "mm", "A4", "")
	pdf.AddPage()

	// Header
	pdf.SetFont("Arial", "B", 18)
	pdf.SetTextColor(30, 60, 33) // UNILUS Green
	pdf.CellFormat(190, 15, "UNIVERSITY OF LUSAKA (UNILUS)", "0", 1, "C", false, 0, "")

	pdf.SetFont("Arial", "B", 14)
	pdf.SetTextColor(0, 0, 0)
	pdf.CellFormat(190, 10, "MEMBERSHIP REGISTRATION FORM", "B", 1, "C", false, 0, "")
	pdf.Ln(10)

	// Personal Details Section
	pdf.SetFont("Arial", "B", 12)
	pdf.SetFillColor(240, 240, 240)
	pdf.CellFormat(190, 10, " PERSONAL DETAILS", "0", 1, "L", true, 0, "")
	pdf.Ln(2)

	drawRow := func(label, value string) {
		pdf.SetFont("Arial", "B", 10)
		pdf.CellFormat(50, 8, label, "0", 0, "L", false, 0, "")
		pdf.SetFont("Arial", "", 10)
		pdf.CellFormat(0, 8, value, "0", 1, "L", false, 0, "")
	}

	drawRow("Full Name:", fmt.Sprintf("%s %s", user.FirstName, user.LastName))
	drawRow("Email Address:", user.Email)
	drawRow("NRC Number:", user.NRC)
	drawRow("Contact Number:", user.ContactNumber)
	drawRow("District:", user.District)
	drawRow("Province:", user.Province)
	pdf.Ln(5)

	// Employment Details Section
	pdf.SetFont("Arial", "B", 12)
	pdf.CellFormat(190, 10, " EMPLOYMENT DETAILS", "0", 1, "L", true, 0, "")
	pdf.Ln(2)

	drawRow("TS Man Number:", user.TSManNo)
	drawRow("Employment No:", user.EmploymentNo)
	drawRow("Salary Scale:", user.SalaryScale)
	drawRow("School/Station:", user.School)
	drawRow("Pay Point:", user.PayPoint)
	drawRow("Pay Point District:", user.PayPointDistrict)
	pdf.Ln(5)

	// Registration Details
	pdf.SetFont("Arial", "B", 12)
	pdf.CellFormat(190, 10, " REGISTRATION DETAILS", "0", 1, "L", true, 0, "")
	pdf.Ln(2)

	drawRow("Application Date:", user.ApplicationDate.Format("02 Jan 2006"))
	drawRow("Referral Code Used:", user.MyReferralCode) // This is THEIR code, but we can show it
	drawRow("Reason for Joining:", user.ReasonForJoining)
	pdf.Ln(15)

	// Footer / Verification
	pdf.SetFont("Arial", "I", 8)
	pdf.CellFormat(0, 5, fmt.Sprintf("Generated on %s", user.CreatedAt.Format("2006-01-02 15:04:05")), "0", 1, "R", false, 0, "")
	pdf.CellFormat(0, 5, "UnionNexus Management System", "0", 1, "R", false, 0, "")

	var buf bytes.Buffer
	err := pdf.Output(&buf)
	if err != nil {
		return nil, err
	}

	return buf.Bytes(), nil
}
