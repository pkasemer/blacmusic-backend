package legal

import (
	"bytes"
	"context"
	"embed"
	"html/template"
	"log/slog"
	"net/http"
	"path"
	"strconv"
	"sync"
	"time"

	"github.com/blacmusic/backend/internal/inquiry"
)

// The home page is a landing page of its own. Everything it claims must be true of the service: what is only planned
// says "coming soon", and the pictures and numbers come from the live catalogue.

//go:embed home.html
var homeHTML string

// DM Sans, the app's typeface (SIL Open Font License, fonts/OFL.txt), served from here so that no one else sees who
// visits.
//
//go:embed fonts/*.ttf
var fonts embed.FS

// Font serves GET /fonts/{file}.
func (h *Handler) Font(w http.ResponseWriter, r *http.Request) {
	data, err := fonts.ReadFile("fonts/" + path.Base(r.URL.Path))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "font/ttf")
	w.Header().Set("Cache-Control", "public, max-age=2592000")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if _, err := w.Write(data); err != nil {
		slog.Debug("font write", "err", err)
	}
}

// Work is a picture on the home page. Only what the team put in the showcase, with its owner's agreement, belongs here.
type Work struct {
	Name, Subtitle, Image string
	Artist                bool // a portrait, not a cover
}

// Live is what the home page shows from the catalogue.
type Live struct {
	Works                    []Work
	Songs, Artists, Releases int
}

const (
	liveFor  = 5 * time.Minute
	retryFor = time.Minute
)

type homePage struct {
	t     *template.Template
	data  map[string]any
	mu    sync.Mutex
	page  []byte
	until time.Time
}

func newHome(operator, siteURL, email string, audioFetch bool) (*homePage, error) {
	t, err := template.New("home").Parse(homeHTML)
	if err != nil {
		return nil, err
	}
	p := &homePage{t: t, data: map[string]any{"Operator": operator, "SiteURL": siteURL, "Email": email, "AudioFetch": audioFetch, "Topics": inquiry.Topics}}
	_, err = p.render(0, Live{})
	return p, err
}

// about rounds a count down, so the page does not claim more than there is.
func about(n int) string {
	switch {
	case n <= 0:
		return ""
	case n < 100:
		return strconv.Itoa(n)
	}
	n -= n % 100
	if n < 1000 {
		return strconv.Itoa(n) + "+"
	}
	s := strconv.Itoa(n)
	return s[:len(s)-3] + "," + s[len(s)-3:] + "+"
}

func (p *homePage) render(freeGB int, live Live) ([]byte, error) {
	data := map[string]any{"FreeGB": freeGB, "Works": live.Works, "Songs": about(live.Songs), "Artists": about(live.Artists),
		"Releases": about(live.Releases)}
	for k, v := range p.data {
		data[k] = v
	}
	if live.Artists == 0 || live.Releases == 0 { // the numbers are shown together or not at all
		data["Songs"] = ""
	}
	// the first pictures fill the three ovals of the mark
	var petals [3]string
	for i := range min(len(live.Works), len(petals)) {
		petals[i] = live.Works[i].Image
	}
	data["Petals"] = petals
	var b bytes.Buffer
	err := p.t.Execute(&b, data)
	return b.Bytes(), err
}

// current is the page, remade every few minutes.
func (h *Handler) current() ([]byte, error) {
	p := h.landing
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.page != nil && time.Now().Before(p.until) {
		return p.page, nil
	}
	var live Live
	keep := liveFor
	if h.Live != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		got, err := h.Live(ctx)
		if err != nil {
			slog.Warn("home page without the catalogue", "err", err)
			keep = retryFor
		} else {
			live = got
		}
	}
	page, err := p.render(h.FreeStorageGB, live)
	if err != nil {
		return nil, err
	}
	p.page, p.until = page, time.Now().Add(keep)
	return page, nil
}

// Home serves GET / : the public page that says what Blac Music is. Google asks for a home page that describes the app
// and links to the privacy policy.
func (h *Handler) Home(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	page, err := h.current()
	if err != nil {
		slog.Error("home page", "err", err)
		http.Error(w, "something went wrong", http.StatusInternalServerError)
		return
	}
	write(w, page, "public, max-age=300")
}
