package legal

import (
	_ "embed"
	"net/http"
)

//go:embed appeal.html
var appealHTML []byte

// AppealPage serves GET /appeal: where a suspended person sees why and asks for another look. The page is the same
// for everyone; what it shows comes from the private token after the # in the link, which never reaches this request.
func (h *Handler) AppealPage(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Robots-Tag", "noindex")
	write(w, appealHTML, "no-store")
}
