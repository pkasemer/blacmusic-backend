package admin

import (
	"context"
	"errors"
	"math"
	"net/http"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/blacmusic/backend/internal/audit"
	"github.com/blacmusic/backend/internal/httpx"
	"github.com/blacmusic/backend/internal/recommend"
)

// A song's tempo is estimated from its audio by the worker. An estimate can be wrong, most often by half or double,
// so the team can set it here; what they set counts, and clearing it goes back to the estimate.

type tempoAnswer struct {
	// BPM is the speed the song counts as having; null when none is known well enough.
	BPM *float64 `json:"bpm"`
	// Status is "waiting" (not measured yet), "clear", "unclear" (measured, too unsure to count), "none" (no beat to
	// measure) or "set" (by the team).
	Status     string     `json:"status"`
	Estimate   *float64   `json:"estimate"`
	Confidence *float64   `json:"confidence"`
	SetBy      *userRef   `json:"setBy"`
	SetAt      *time.Time `json:"setAt"`
}

type userRef struct {
	ID    string `json:"id"`
	Email string `json:"email"`
}

type rowReader interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

func loadTempo(ctx context.Context, db rowReader, id string) (*tempoAnswer, string, error) {
	var a tempoAnswer
	var title string
	var set *float64
	var checked *time.Time
	var byID, byEmail *string
	err := db.QueryRow(ctx, `
		SELECT t.title, t.tempo_set_bpm, t.tempo_bpm, t.tempo_confidence, t.tempo_checked_at, t.tempo_set_at, u.id::text, u.email
		FROM tracks t LEFT JOIN users u ON u.id = t.tempo_set_by WHERE t.id = $1`, id).
		Scan(&title, &set, &a.Estimate, &a.Confidence, &checked, &a.SetAt, &byID, &byEmail)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, "", fail4(http.StatusNotFound, "not_found", "no such song")
	}
	if err != nil {
		return nil, "", err
	}
	for _, p := range []*float64{set, a.Estimate, a.Confidence} {
		if p != nil { // stored in single precision
			*p = math.Round(*p*100) / 100
		}
	}
	if byID != nil {
		a.SetBy = &userRef{ID: *byID, Email: *byEmail}
	}
	switch {
	case set != nil:
		a.Status, a.BPM = "set", set
	case checked == nil:
		a.Status = "waiting"
	case a.Estimate == nil:
		a.Status = "none"
	case *a.Confidence < recommend.MinTempoConfidence-0.001:
		a.Status = "unclear"
	default:
		a.Status, a.BPM = "clear", a.Estimate
	}
	return &a, title, nil
}

// GET /v1/admin/tracks/{id}/tempo
func (h *Handler) getTempo(w http.ResponseWriter, r *http.Request) {
	a, _, err := loadTempo(r.Context(), h.pool, param(r, "id"))
	if err != nil {
		reply(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, a)
}

// PUT /v1/admin/tracks/{id}/tempo {bpm: number | null}
// Sets the song's tempo, or with null goes back to the estimate from its audio.
func (h *Handler) putTempo(w http.ResponseWriter, r *http.Request) {
	var in struct {
		BPM *float64 `json:"bpm"`
	}
	if err := decodeBody(w, r, &in, false); err != nil {
		reply(w, err)
		return
	}
	if in.BPM != nil {
		v := math.Round(*in.BPM*10) / 10
		if v < 30 || v > 300 {
			reply(w, fail4(http.StatusBadRequest, "bad_tempo", "a tempo is between 30 and 300 beats a minute"))
			return
		}
		in.BPM = &v
	}
	ctx, id := r.Context(), param(r, "id")
	tx, err := h.pool.Begin(ctx)
	if err != nil {
		reply(w, err)
		return
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	tag, err := tx.Exec(ctx, `
		UPDATE tracks SET tempo_set_bpm = $2::real, tempo_set_by = CASE WHEN $2::real IS NOT NULL THEN $3::uuid END,
		                  tempo_set_at = CASE WHEN $2::real IS NOT NULL THEN now() END
		WHERE id = $1 AND tempo_set_bpm IS DISTINCT FROM $2::real`, id, in.BPM, actorID(r))
	if err != nil {
		reply(w, err)
		return
	}
	a, title, err := loadTempo(ctx, tx, id)
	if err != nil {
		reply(w, err)
		return
	}
	if tag.RowsAffected() > 0 { // asking for what is already so changes nothing
		entry := audit.Entry{Action: "track.tempo_clear", TargetType: "track", TargetID: id, TargetLabel: title}
		if in.BPM != nil {
			entry.Action = "track.tempo_set"
			entry.TargetLabel = title + " (" + strconv.FormatFloat(*in.BPM, 'f', -1, 64) + " BPM)"
		}
		if err := h.log(ctx, tx, r, entry); err != nil {
			reply(w, err)
			return
		}
	}
	if err := tx.Commit(ctx); err != nil {
		reply(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, a)
}
