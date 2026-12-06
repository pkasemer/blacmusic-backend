package legal

import (
	"context"
	"errors"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
)

func home(t *testing.T, h *Handler) string {
	t.Helper()
	rec := httptest.NewRecorder()
	h.Home(rec, httptest.NewRequest("GET", "/", nil))
	body := rec.Body.String()
	if rec.Code != 200 || strings.Contains(body, "{{") || strings.Contains(body, "<no value>") || strings.Contains(body, "ZgotmplZ") {
		t.Fatalf("home = %d", rec.Code)
	}
	return body
}

func TestHomeShowsTheCatalogueAndOnlyClaimsWhatExists(t *testing.T) {
	h, err := New("Blac Music", "https://x.example", "a@example.com", false)
	if err != nil {
		t.Fatal(err)
	}
	h.FreeStorageGB = 3
	h.Live = func(context.Context) (Live, error) {
		return Live{Songs: 2856, Artists: 102, Releases: 45, Works: []Work{
			{Name: "A <b>Singer</b>", Subtitle: "Latest: One", Image: "https://x.example/v1/media/a/medium.jpg", Artist: true},
			{Name: "The Cover", Subtitle: "A Band", Image: "https://x.example/v1/media/b/medium.jpg"},
		}}, nil
	}
	body := home(t, h)
	for _, want := range []string{"2,800&#43;", "100&#43;", ">45<", "3 GB of storage", "The Cover", `<image href="https://x.example/v1/media/b/medium.jpg"`,
		"A &lt;b&gt;Singer", "Coming soon", "not available yet", "cannot be booked yet", "coming to the App Store",
		`data-topic="distribution"`, "mailto:a@example.com"} {
		if !strings.Contains(body, want) {
			t.Errorf("home lacks %q", want)
		}
	}
	// without the catalogue, or without an address to write to, nothing is left half said
	bare, err := New(`<script>alert(1)</script>`, "https://x.example", "", false)
	if err != nil {
		t.Fatal(err)
	}
	bare.Live = func(context.Context) (Live, error) { return Live{}, errors.New("database is away") }
	body = home(t, bare)
	for _, no := range []string{"Today:", "mailto:", "GB of storage", `class="shelf"`, "<image", "<script>alert(1)"} {
		if strings.Contains(body, no) {
			t.Errorf("bare home has %q", no)
		}
	}
}

func TestTheFontsThePageAsksForAreServed(t *testing.T) {
	h, err := New("Blac Music", "https://x.example", "", false)
	if err != nil {
		t.Fatal(err)
	}
	font := func(p string) (int, string) {
		rec := httptest.NewRecorder()
		h.Font(rec, httptest.NewRequest("GET", p, nil))
		return rec.Code, rec.Header().Get("Content-Type")
	}
	asked := regexp.MustCompile(`/fonts/[a-z0-9-]+\.ttf`).FindAllString(home(t, h), -1)
	if len(asked) < 4 {
		t.Fatalf("fonts asked for = %v", asked)
	}
	for _, p := range asked {
		if code, kind := font(p); code != 200 || kind != "font/ttf" {
			t.Fatalf("%s = %d %s", p, code, kind)
		}
	}
	for _, p := range []string{"/fonts/OFL.txt", "/fonts/nothing.ttf"} {
		if code, _ := font(p); code != 404 {
			t.Fatalf("%s = %d", p, code)
		}
	}
}

func TestCareers(t *testing.T) {
	h, err := New("Blac Music", "https://x.example", "a@example.com", false)
	if err != nil {
		t.Fatal(err)
	}
	body := home(t, h)
	for _, want := range []string{`href="#careers">Careers`, `id="careers"`, "Audio Engineer", "Lyrics Translator &amp; Cultural Interpreter",
		"Luganda, Luo", "demonstrated interest in music",
		`href="#contact" data-topic="career_audio_engineer"`, `href="#contact" data-topic="career_translator"`, "Content Creator", `data-topic="career_content_creator"`, `value="career_content_creator"`,
		`id="inquiry"`, `value="career_translator"`, "/v1/inquiries"} {
		if !strings.Contains(body, want) {
			t.Errorf("home lacks %q", want)
		}
	}
	bare, err := New("Blac Music", "https://x.example", "", false)
	if err != nil {
		t.Fatal(err)
	}
	// the form works without a contact address
	if body := home(t, bare); !strings.Contains(body, `id="inquiry"`) || strings.Contains(body, "mailto:") {
		t.Error("the form must not depend on an email address")
	}
}

func TestCountsAreRoundedDown(t *testing.T) {
	for n, want := range map[int]string{0: "", 7: "7", 99: "99", 102: "100+", 999: "900+", 1000: "1,000+", 2856: "2,800+", 12345: "12,300+"} {
		if got := about(n); got != want {
			t.Errorf("about(%d) = %q, want %q", n, got, want)
		}
	}
}
