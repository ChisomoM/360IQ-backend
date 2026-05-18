package signatures

import (
	"backend/handlers"

	"github.com/labstack/echo/v4"
)

// Handler combines the signature request operations (SignatureHandler) and
// the personal saved-signature operations (UserSignatureHandler) into one
// domain interface. This replaces the two separate handler params in the router.
type Handler interface {
	// Document signature requests
	RequestSignature(c echo.Context) error
	Sign(c echo.Context) error
	Decline(c echo.Context) error
	MyRequests(c echo.Context) error
	DocumentRequests(c echo.Context) error

	// Personal saved signature assets (/me/signatures)
	ListMySignatures(c echo.Context) error
	SaveMySignature(c echo.Context) error
	SetDefaultSignature(c echo.Context) error
	DeleteMySignature(c echo.Context) error
}

// NewHandler wraps the two legacy signature handlers to satisfy the combined Handler interface.
// During Phase 4 this is a delegation shim; logic migrates fully in Phase 6.
func NewHandler(sig *handlers.SignatureHandler, userSig *handlers.UserSignatureHandler) Handler {
	return &handler{sig: sig, userSig: userSig}
}
