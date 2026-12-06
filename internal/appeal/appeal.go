// Package appeal lets a suspended person see why and ask for another look. They cannot sign in, so the app gives them
// a private link: signed by the server, good for a week, and dead once the suspension it was made for is lifted.
package appeal

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/blacmusic/backend/internal/httpx"
	"github.com/blacmusic/backend/internal/inquiry"
)

const (
	// linkFor is how long a link works. Every later refusal gives a fresh one.
	linkFor = 7 * 24 * time.Hour
	// again is how long after a request another may follow, once the team has closed the first.
	again = 7 * 24 * time.Hour
)

// Service makes the links and takes the requests.
type Service struct {
	pool      *pgxpool.Pool
	key       []byte
	publicURL string
}

// New creates the service. The signing key is derived from secret, so a link is never mistaken for a sign-in token.
func New(pool *pgxpool.Pool, secret, publicURL string) *Service {
	m := hmac.New(sha256.New, []byte(secret))
	m.Write([]byte("blac ban appeal"))
	return &Service{pool: pool, key: m.Sum(nil), publicURL: publicURL}
}

var b64 = base64.RawURLEncoding

func (s *Service) sign(payload string) []byte {
	m := hmac.New(sha256.New, s.key)
	m.Write([]byte(payload))
	return m.Sum(nil)
}

func (s *Service) token(userID string, bannedAt, expires time.Time) string {
	payload := userID + "|" + strconv.FormatInt(bannedAt.UnixMicro(), 10) + "|" + strconv.FormatInt(expires.Unix(), 10)
	return b64.EncodeToString([]byte(payload)) + "." + b64.EncodeToString(s.sign(payload))
}

// URL is the private link for a suspended account, "" if it is not suspended or the link cannot be made. The token
// follows a #, which browsers do not send, so it is in no server's log.
func (s *Service) URL(ctx context.Context, userID string) string {
	var bannedAt *time.Time
	if err := s.pool.QueryRow(ctx, `SELECT banned_at FROM users WHERE id::text = $1`, userID).Scan(&bannedAt); err != nil {
		slog.Warn("appeal link not made", "err", err)
		return ""
	}
	if bannedAt == nil {
		return ""
	}
	return s.publicURL + "/appeal#" + s.token(userID, *bannedAt, time.Now().Add(linkFor))
}

var errLink = errors.New("appeal: the link no longer works")

type suspension struct {
	userID, name, email, reason string
	at                          time.Time
}

func (s *Service) open(ctx context.Context, token string) (*suspension, error) {
	a, b, ok := strings.Cut(token, ".")
	payload, err1 := b64.DecodeString(a)
	mac, err2 := b64.DecodeString(b)
	if !ok || err1 != nil || err2 != nil || !hmac.Equal(mac, s.sign(string(payload))) {
		return nil, errLink
	}
	parts := strings.Split(string(payload), "|")
	if len(parts) != 3 {
		return nil, errLink
	}
	made, err1 := strconv.ParseInt(parts[1], 10, 64)
	expires, err2 := strconv.ParseInt(parts[2], 10, 64)
	if err1 != nil || err2 != nil || time.Now().Unix() >= expires {
		return nil, errLink
	}
	out := suspension{userID: parts[0]}
	var at *time.Time
	err := s.pool.QueryRow(ctx, `SELECT display_name, email, ban_public_reason, banned_at FROM users WHERE id::text = $1`, out.userID).
		Scan(&out.name, &out.email, &out.reason, &at)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && (at == nil || at.UnixMicro() != made)) {
		return nil, errLink
	}
	if err != nil {
		return nil, err
	}
	out.at = *at
	return &out, nil
}

type request struct {
	SentAt time.Time `json:"sentAt"`
	Open   bool      `json:"open"` // the team has not closed it
}

type db interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// latest is the last request made about this suspension, and whether another may be sent.
func latest(ctx context.Context, q db, sus *suspension) (*request, bool, error) {
	var r request
	err := q.QueryRow(ctx, `SELECT created_at, status <> 'closed' FROM inquiries
		WHERE user_id = $1 AND topic = $2 AND created_at >= $3 ORDER BY created_at DESC LIMIT 1`, sus.userID, inquiry.AppealTopic, sus.at).
		Scan(&r.SentAt, &r.Open)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, true, nil
	}
	if err != nil {
		return nil, false, err
	}
	return &r, !r.Open && time.Since(r.SentAt) >= again, nil
}

func fail(w http.ResponseWriter, err error) {
	if errors.Is(err, errLink) {
		httpx.Error(w, http.StatusNotFound, "link_expired", "this link no longer works; open a new one from the app")
		return
	}
	slog.Error("appeal", "err", err)
	httpx.Error(w, http.StatusInternalServerError, "internal", "something went wrong")
}

// Status is POST /v1/appeals/status {token} -> {suspendedAt, reason, request, canSend}. reason is only what the team
// wrote for the person, often "".
func (s *Service) Status(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Token string `json:"token"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		httpx.Error(w, http.StatusBadRequest, "bad_request", "invalid JSON body")
		return
	}
	sus, err := s.open(r.Context(), in.Token)
	if err != nil {
		fail(w, err)
		return
	}
	last, can, err := latest(r.Context(), s.pool, sus)
	if err != nil {
		fail(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	httpx.JSON(w, http.StatusOK, map[string]any{"suspendedAt": sus.at, "reason": sus.reason, "request": last, "canSend": can})
}

// Submit is POST /v1/appeals {token, message} -> 201: one request at a time for each account.
func (s *Service) Submit(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Token   string `json:"token"`
		Message string `json:"message"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		httpx.Error(w, http.StatusBadRequest, "bad_request", "invalid JSON body")
		return
	}
	ctx := r.Context()
	sus, err := s.open(ctx, in.Token)
	if err != nil {
		fail(w, err)
		return
	}
	message := strings.TrimSpace(strings.ReplaceAll(in.Message, "\r\n", "\n"))
	if n := utf8.RuneCountInString(message); n < 10 || n > 4000 || !utf8.ValidString(message) || strings.ContainsRune(message, 0) {
		httpx.Error(w, http.StatusUnprocessableEntity, "validation_error", "write your request (10 to 4000 characters)")
		return
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		fail(w, err)
		return
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('appeal:' || $1))`, sus.userID); err != nil {
		fail(w, err)
		return
	}
	_, can, err := latest(ctx, tx, sus)
	if err != nil {
		fail(w, err)
		return
	}
	if !can {
		httpx.Error(w, http.StatusConflict, "already_sent", "we already have your request")
		return
	}
	if _, err := tx.Exec(ctx, `INSERT INTO inquiries (topic, name, email, message, user_id) VALUES ($1, $2, $3, $4, $5)`,
		inquiry.AppealTopic, sus.name, sus.email, message, sus.userID); err != nil {
		fail(w, err)
		return
	}
	if err := tx.Commit(ctx); err != nil {
		fail(w, err)
		return
	}
	httpx.JSON(w, http.StatusCreated, map[string]any{"received": true})
}
