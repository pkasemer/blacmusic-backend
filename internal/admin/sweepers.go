package admin

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"

	"github.com/blacmusic/backend/internal/audit"
	"github.com/blacmusic/backend/internal/httpx"
	"github.com/blacmusic/backend/internal/sweeper"
)

// The sweepers the apps play between songs.

const (
	// the web server in front of the API takes requests of at most 2 MB, form wrapping included
	maxSweeperBytes = 1900 * 1024
	maxSweepers     = 20
	maxEverySongs   = 100
)

func (h *Handler) sweeperRoutes(r chi.Router) {
	r.Get("/sweepers", h.sweepers)
	r.Post("/sweepers", h.uploadSweeper)
	r.Put("/sweepers/settings", h.sweeperSettings)
	r.Patch("/sweepers/{id}", h.changeSweeper)
	r.Delete("/sweepers/{id}", h.deleteSweeper)
}

type adminSweeper struct {
	ID           string    `json:"id"`
	Name         string    `json:"name"`
	Status       string    `json:"status"`
	Error        string    `json:"error"`
	Active       bool      `json:"active"`
	URL          *string   `json:"url"`
	DurationMs   int       `json:"durationMs"`
	LoudnessLufs *float64  `json:"loudnessLufs"`
	SizeBytes    int       `json:"sizeBytes"`
	CreatedAt    time.Time `json:"createdAt"`
}

const sweeperColumns = `id, name, status, error, active, duration_ms, loudness_lufs, COALESCE(octet_length(COALESCE(audio, original)), 0), created_at`

func (h *Handler) scanSweeper(row pgx.Row) (adminSweeper, error) {
	var s adminSweeper
	err := row.Scan(&s.ID, &s.Name, &s.Status, &s.Error, &s.Active, &s.DurationMs, &s.LoudnessLufs, &s.SizeBytes, &s.CreatedAt)
	if s.Status == "ready" {
		u := sweeper.URL(h.PublicURL, s.ID)
		s.URL = &u
	}
	return s, err
}

// GET /v1/admin/sweepers
func (h *Handler) sweepers(w http.ResponseWriter, r *http.Request) {
	var every int
	if err := h.pool.QueryRow(r.Context(), `SELECT every_songs FROM sweeper_settings`).Scan(&every); err != nil {
		reply(w, err)
		return
	}
	rows, err := h.pool.Query(r.Context(), `SELECT `+sweeperColumns+` FROM sweepers ORDER BY created_at, id`)
	if err != nil {
		reply(w, err)
		return
	}
	defer rows.Close()
	list := []adminSweeper{}
	for rows.Next() {
		s, err := h.scanSweeper(rows)
		if err != nil {
			reply(w, err)
			return
		}
		list = append(list, s)
	}
	if err := rows.Err(); err != nil {
		reply(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"everySongs": every, "sweepers": list,
		"limits": map[string]any{"maxBytes": maxSweeperBytes, "maxDurationSec": int(sweeper.MaxDuration.Seconds()),
			"maxSweepers": maxSweepers, "maxEverySongs": maxEverySongs}})
}

// inSweepers runs a change in a transaction.
func (h *Handler) inSweepers(ctx context.Context, change func(tx pgx.Tx) error) error {
	tx, err := h.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('sweepers'))`); err != nil {
		return err
	}
	if err := change(tx); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func sweeperName(s string) (string, error) {
	s = strings.TrimSpace(s)
	if n := utf8.RuneCountInString(s); n < 1 || n > 80 || !utf8.ValidString(s) || strings.ContainsRune(s, 0) {
		return "", invalid("name must be 1-80 characters")
	}
	return s, nil
}

// POST /v1/admin/sweepers (multipart: file, name?) -> 202. The worker converts it; it starts switched off.
func (h *Handler) uploadSweeper(w http.ResponseWriter, r *http.Request) {
	tooBig := fail4(http.StatusRequestEntityTooLarge, "file_too_large", "the file can be at most 1.9 MB; export it as an MP3")
	r.Body = http.MaxBytesReader(w, r.Body, maxSweeperBytes+64<<10)
	if err := r.ParseMultipartForm(maxSweeperBytes + 64<<10); err != nil {
		var big *http.MaxBytesError
		if errors.As(err, &big) {
			reply(w, tooBig)
			return
		}
		reply(w, fail4(http.StatusBadRequest, "bad_request", "send the audio as multipart/form-data in the field \"file\""))
		return
	}
	file, header, err := r.FormFile("file")
	if err != nil {
		reply(w, invalid("file is required"))
		return
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxSweeperBytes+1))
	if err != nil {
		reply(w, err)
		return
	}
	switch {
	case len(data) == 0:
		reply(w, invalid("the file is empty"))
		return
	case len(data) > maxSweeperBytes:
		reply(w, tooBig)
		return
	}
	name := r.FormValue("name")
	if strings.TrimSpace(name) == "" {
		name = strings.TrimSuffix(header.Filename, filepath.Ext(header.Filename))
		if runes := []rune(name); len(runes) > 80 {
			name = string(runes[:80])
		}
	}
	if name, err = sweeperName(name); err != nil {
		reply(w, err)
		return
	}
	random := make([]byte, 6)
	if _, err := rand.Read(random); err != nil {
		reply(w, err)
		return
	}
	id := hex.EncodeToString(random)
	var made adminSweeper
	err = h.inSweepers(r.Context(), func(tx pgx.Tx) error {
		var n int
		if err := tx.QueryRow(r.Context(), `SELECT count(*) FROM sweepers`).Scan(&n); err != nil {
			return err
		}
		if n >= maxSweepers {
			return fail4(http.StatusConflict, "too_many", "there are 20 sweepers already: delete one first")
		}
		var err error
		if made, err = h.scanSweeper(tx.QueryRow(r.Context(), `INSERT INTO sweepers (id, name, original, created_by)
			VALUES ($1, $2, $3, $4) RETURNING `+sweeperColumns, id, name, data, actorID(r))); err != nil {
			return err
		}
		return h.log(r.Context(), tx, r, audit.Entry{Action: "sweeper.upload", TargetType: "sweeper", TargetID: id, TargetLabel: name})
	})
	if err != nil {
		reply(w, err)
		return
	}
	httpx.JSON(w, http.StatusAccepted, made)
}

// PATCH /v1/admin/sweepers/{id} {name?, active?}
func (h *Handler) changeSweeper(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name   *string `json:"name"`
		Active *bool   `json:"active"`
	}
	if err := decodeBody(w, r, &in, false); err != nil {
		reply(w, err)
		return
	}
	if in.Name == nil && in.Active == nil {
		reply(w, invalid("give name or active"))
		return
	}
	if in.Name != nil {
		name, err := sweeperName(*in.Name)
		if err != nil {
			reply(w, err)
			return
		}
		in.Name = &name
	}
	id := param(r, "id")
	var out adminSweeper
	err := h.inSweepers(r.Context(), func(tx pgx.Tx) error {
		var status string
		if err := tx.QueryRow(r.Context(), `SELECT status FROM sweepers WHERE id = $1 FOR UPDATE`, id).Scan(&status); err != nil {
			return err
		}
		if in.Active != nil && *in.Active && status != "ready" {
			return fail4(http.StatusConflict, "not_ready", "only a converted sweeper can be switched on")
		}
		var err error
		if out, err = h.scanSweeper(tx.QueryRow(r.Context(), `UPDATE sweepers SET name = COALESCE($2, name), active = COALESCE($3, active)
			WHERE id = $1 RETURNING `+sweeperColumns, id, in.Name, in.Active)); err != nil {
			return err
		}
		details := map[string]any{}
		if in.Name != nil {
			details["name"] = *in.Name
		}
		if in.Active != nil {
			details["active"] = *in.Active
		}
		return h.log(r.Context(), tx, r, audit.Entry{Action: "sweeper.change", TargetType: "sweeper", TargetID: id, TargetLabel: out.Name, Details: details})
	})
	if err != nil {
		reply(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, out)
}

// DELETE /v1/admin/sweepers/{id}
func (h *Handler) deleteSweeper(w http.ResponseWriter, r *http.Request) {
	id := param(r, "id")
	err := h.inSweepers(r.Context(), func(tx pgx.Tx) error {
		var name string
		if err := tx.QueryRow(r.Context(), `DELETE FROM sweepers WHERE id = $1 RETURNING name`, id).Scan(&name); err != nil {
			return err
		}
		return h.log(r.Context(), tx, r, audit.Entry{Action: "sweeper.delete", TargetType: "sweeper", TargetID: id, TargetLabel: name})
	})
	if err != nil {
		reply(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// PUT /v1/admin/sweepers/settings {everySongs}: 0 switches sweepers off.
func (h *Handler) sweeperSettings(w http.ResponseWriter, r *http.Request) {
	var in struct {
		EverySongs *int `json:"everySongs"`
	}
	if err := decodeBody(w, r, &in, false); err != nil {
		reply(w, err)
		return
	}
	if in.EverySongs == nil || *in.EverySongs < 0 || *in.EverySongs > maxEverySongs {
		reply(w, invalid("everySongs must be 0-100 (0 switches sweepers off)"))
		return
	}
	err := h.inSweepers(r.Context(), func(tx pgx.Tx) error {
		if _, err := tx.Exec(r.Context(), `UPDATE sweeper_settings SET every_songs = $1`, *in.EverySongs); err != nil {
			return err
		}
		return h.log(r.Context(), tx, r, audit.Entry{Action: "sweeper.settings", TargetType: "sweeper", TargetLabel: "Sweepers",
			Details: map[string]any{"everySongs": *in.EverySongs}})
	})
	if err != nil {
		reply(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"everySongs": *in.EverySongs})
}
