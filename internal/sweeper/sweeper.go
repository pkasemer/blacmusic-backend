// Package sweeper keeps and serves the short Blac Music audio the apps play between songs. The team uploads and
// switches them in the admin site; the worker converts each upload.
package sweeper

import (
	"bytes"
	"context"
	_ "embed"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/blacmusic/backend/internal/httpx"
)

// The first sweeper, added once by Seed; after that it is managed like any other.
//
//go:embed sweeper.mp3
var firstAudio []byte

const (
	firstID           = "b7771747ce73"
	firstDurationMs   = 7027
	firstLoudnessLufs = -19.0
)

// Seed adds the first sweeper, switched on, the first time the server runs with sweepers. Deleting it is final.
func Seed(ctx context.Context, pool *pgxpool.Pool) error {
	_, err := pool.Exec(ctx, `
		WITH first AS (UPDATE sweeper_settings SET seeded = true WHERE NOT seeded RETURNING one)
		INSERT INTO sweepers (id, name, status, active, audio, duration_ms, loudness_lufs)
		SELECT $1, 'Blac Music sweeper', 'ready', true, $2, $3, $4 FROM first ON CONFLICT (id) DO NOTHING`,
		firstID, firstAudio, firstDurationMs, firstLoudnessLufs)
	return err
}

// URL is where a sweeper's audio is. The audio behind an id never changes.
func URL(publicURL, id string) string { return publicURL + "/v1/sweeper/" + id + ".mp3" }

// Handler serves the sweepers to apps. Both routes are public: audio players fetch the file without a token.
type Handler struct {
	pool      *pgxpool.Pool
	publicURL string
}

// NewHandler creates the handler.
func NewHandler(pool *pgxpool.Pool, publicURL string) *Handler {
	return &Handler{pool: pool, publicURL: publicURL}
}

type clip struct {
	ID           string   `json:"id"`
	URL          string   `json:"url"`
	DurationMs   int      `json:"durationMs"`
	LoudnessLufs *float64 `json:"loudnessLufs,omitempty"`
}

// Config is GET /v1/sweeper -> {everySongs, sweepers, sweeper}: the active ones, which the app plays in turn; sweeper
// is the first of them. With none, or when switched off, it is {everySongs: 0, sweepers: [], sweeper: null}.
func (h *Handler) Config(w http.ResponseWriter, r *http.Request) {
	every, clips, err := h.active(r.Context())
	if err != nil {
		slog.Error("sweepers", "err", err)
		httpx.Error(w, http.StatusInternalServerError, "internal", "something went wrong")
		return
	}
	var first *clip
	if every == 0 || len(clips) == 0 {
		every, clips = 0, []clip{}
	} else {
		first = &clips[0]
	}
	w.Header().Set("Cache-Control", "public, max-age=300")
	httpx.JSON(w, http.StatusOK, map[string]any{"everySongs": every, "sweepers": clips, "sweeper": first})
}

func (h *Handler) active(ctx context.Context) (int, []clip, error) {
	var every int
	if err := h.pool.QueryRow(ctx, `SELECT every_songs FROM sweeper_settings`).Scan(&every); err != nil {
		return 0, nil, err
	}
	rows, err := h.pool.Query(ctx, `SELECT id, duration_ms, loudness_lufs FROM sweepers WHERE active ORDER BY created_at, id`)
	if err != nil {
		return 0, nil, err
	}
	defer rows.Close()
	clips := []clip{}
	for rows.Next() {
		var c clip
		if err := rows.Scan(&c.ID, &c.DurationMs, &c.LoudnessLufs); err != nil {
			return 0, nil, err
		}
		c.URL = URL(h.publicURL, c.ID)
		clips = append(clips, c)
	}
	return every, clips, rows.Err()
}

// Audio is GET /v1/sweeper/{file}, for any converted sweeper, so the team can listen before switching one on. It
// answers range requests, which phones' players need.
func (h *Handler) Audio(w http.ResponseWriter, r *http.Request) {
	id, ok := strings.CutSuffix(chi.URLParam(r, "file"), ".mp3")
	var audio []byte
	err := pgx.ErrNoRows
	if ok {
		err = h.pool.QueryRow(r.Context(), `SELECT audio FROM sweepers WHERE id = $1 AND status = 'ready'`, id).Scan(&audio)
	}
	if errors.Is(err, pgx.ErrNoRows) {
		httpx.Error(w, http.StatusNotFound, "not_found", "no such sweeper")
		return
	}
	if err != nil {
		slog.Error("sweeper audio", "err", err)
		httpx.Error(w, http.StatusInternalServerError, "internal", "something went wrong")
		return
	}
	w.Header().Set("Content-Type", "audio/mpeg")
	w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	w.Header().Set("ETag", `"`+id+`"`)
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(audio))
}
