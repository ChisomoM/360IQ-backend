package signatures

import (
	"backend/handlers"

	"github.com/labstack/echo/v4"
)

// handler delegates to the two legacy signature handlers.
type handler struct {
	sig     *handlers.SignatureHandler
	userSig *handlers.UserSignatureHandler
}

// Compile-time interface check
var _ Handler = (*handler)(nil)

// Document signature requests

func (h *handler) RequestSignature(c echo.Context) error { return h.sig.RequestSignature(c) }
func (h *handler) Sign(c echo.Context) error             { return h.sig.Sign(c) }
func (h *handler) Decline(c echo.Context) error          { return h.sig.Decline(c) }
func (h *handler) MyRequests(c echo.Context) error       { return h.sig.MyRequests(c) }
func (h *handler) DocumentRequests(c echo.Context) error { return h.sig.DocumentRequests(c) }

// Personal saved signature assets

func (h *handler) ListMySignatures(c echo.Context) error    { return h.userSig.ListMySignatures(c) }
func (h *handler) SaveMySignature(c echo.Context) error     { return h.userSig.SaveMySignature(c) }
func (h *handler) SetDefaultSignature(c echo.Context) error { return h.userSig.SetDefaultSignature(c) }
func (h *handler) DeleteMySignature(c echo.Context) error   { return h.userSig.DeleteMySignature(c) }
