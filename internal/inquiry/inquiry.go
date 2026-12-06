// Package inquiry takes what people send through the form on the website.
package inquiry

import (
	"errors"
	"log/slog"
	"net/http"
	"net/mail"
	"net/url"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/blacmusic/backend/internal/httpx"
)

// Topic is what a message is about.
type Topic struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

// Topics are the choices on the form, in order.
var Topics = []Topic{
	{"general", "A general question"},
	{"listening", "Listening and the app"},
	{"artist", "I am an artist or a label"},
	{"distribution", "Distribution"},
	{"production", "Production services"},
	{"career_audio_engineer", "Job: Audio Engineer"},
	{"career_translator", "Job: Lyrics Translator & Cultural Interpreter"},
	{"career_content_creator", "Job: Content Creator"},
}

// AppealTopic marks a suspended person's request for another look. It is not on the form: it comes from the private
// link (package appeal).
const AppealTopic = "ban_appeal"

// AllTopics is every kind of message the team can receive.
func AllTopics() []Topic {
	return append(append([]Topic{}, Topics...), Topic{AppealTopic, "Appeal against a suspension"})
}

// Label names a topic; one no longer offered keeps its id.
func Label(id string) string {
	for _, t := range AllTopics() {
		if t.ID == id {
			return t.Label
		}
	}
	return id
}

// offered says whether the public form may send this topic.
func offered(id string) bool {
	for _, t := range Topics {
		if t.ID == id {
			return true
		}
	}
	return false
}

// perDay stops a flood from many addresses filling the database; far more than real people send.
const perDay = 300

// Handler serves the public form.
type Handler struct{ pool *pgxpool.Pool }

// NewHandler creates the handler.
func NewHandler(pool *pgxpool.Pool) *Handler { return &Handler{pool: pool} }

// Input is a message as sent.
type Input struct {
	Topic   string `json:"topic"`
	Name    string `json:"name"`
	Email   string `json:"email"`
	Phone   string `json:"phone"`
	Link    string `json:"link"`
	Message string `json:"message"`
	// Website is a field no person sees: whatever fills it is a program.
	Website string `json:"website"`
}

func text(s string, least, most int) (string, bool) {
	s = strings.TrimSpace(strings.ReplaceAll(s, "\r\n", "\n"))
	n := utf8.RuneCountInString(s)
	return s, utf8.ValidString(s) && !strings.ContainsRune(s, 0) && n >= least && n <= most
}

func (in *Input) check() error {
	var ok bool
	if !offered(in.Topic) {
		return errors.New("choose what your message is about")
	}
	if in.Name, ok = text(in.Name, 1, 100); !ok || strings.Contains(in.Name, "\n") {
		return errors.New("tell us your name (up to 100 characters)")
	}
	in.Email, ok = text(in.Email, 3, 254)
	a, err := mail.ParseAddress(in.Email)
	if !ok || err != nil || a.Address != in.Email || !strings.Contains(in.Email[strings.LastIndex(in.Email, "@")+1:], ".") {
		return errors.New("give an email address we can answer")
	}
	if in.Phone, ok = text(in.Phone, 0, 30); !ok || strings.Trim(in.Phone, "0123456789+()-. ") != "" {
		return errors.New("the phone number may hold digits, spaces and + ( ) -")
	}
	if in.Link, ok = text(in.Link, 0, 500); !ok {
		return errors.New("the link is too long")
	}
	if in.Link != "" {
		u, err := url.Parse(in.Link)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || strings.ContainsAny(in.Link, " \n\t") {
			return errors.New("the link must start with http:// or https://")
		}
	}
	if in.Message, ok = text(in.Message, 10, 4000); !ok {
		return errors.New("write your message (10 to 4000 characters)")
	}
	return nil
}

// Submit is POST /v1/inquiries (public; the server limits how often one address may call it) -> 201.
func (h *Handler) Submit(w http.ResponseWriter, r *http.Request) {
	var in Input
	if err := httpx.Decode(w, r, &in); err != nil {
		httpx.Error(w, http.StatusBadRequest, "bad_request", "invalid JSON body")
		return
	}
	received := func() { httpx.JSON(w, http.StatusCreated, map[string]any{"received": true}) }
	if in.Website != "" { // a program: let it believe it got through
		received()
		return
	}
	if err := in.check(); err != nil {
		httpx.Error(w, http.StatusUnprocessableEntity, "validation_error", err.Error())
		return
	}
	var today int
	var twice bool
	err := h.pool.QueryRow(r.Context(), `SELECT count(*),
		COALESCE(bool_or(lower(email) = lower($1) AND message = $2 AND created_at > now() - interval '10 minutes'), false)
		FROM inquiries WHERE created_at > now() - interval '1 day'`, in.Email, in.Message).Scan(&today, &twice)
	switch {
	case err != nil:
	case twice: // the button pressed again
		received()
		return
	case today >= perDay:
		httpx.Error(w, http.StatusTooManyRequests, "rate_limited", "we have had too many messages today; try again tomorrow")
		return
	default:
		_, err = h.pool.Exec(r.Context(), `INSERT INTO inquiries (topic, name, email, phone, link, message) VALUES ($1, $2, $3, $4, $5, $6)`,
			in.Topic, in.Name, in.Email, in.Phone, in.Link, in.Message)
	}
	if err != nil {
		slog.Error("inquiry not kept", "err", err)
		httpx.Error(w, http.StatusInternalServerError, "internal", "something went wrong")
		return
	}
	received()
}
