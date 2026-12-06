package listening

import (
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"

	"github.com/blacmusic/backend/internal/auth"
	"github.com/blacmusic/backend/internal/httpx"
)

// Songs the listener took out of their taste profile. The database view rec_user_tracks, the engine's candidates and
// the team's preference graph leave them out.

// TasteExclusions is GET /v1/me/taste-exclusions -> {trackIds}.
func (h *Handler) TasteExclusions(w http.ResponseWriter, r *http.Request) {
	uid, _ := auth.UserID(r.Context())
	rows, err := h.pool.Query(r.Context(), `SELECT track_id FROM taste_exclusions WHERE user_id = $1 ORDER BY created_at, track_id`, uid)
	if err != nil {
		internal(w, "taste exclusions", err)
		return
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		internal(w, "taste exclusions", err)
		return
	}
	if ids == nil {
		ids = []string{}
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"trackIds": ids})
}

// ExcludeFromTaste is PUT /v1/me/taste-exclusions/{trackId} -> 204. A song that does not exist is accepted and
// forgotten: the app reads 404 as a server without this route.
func (h *Handler) ExcludeFromTaste(w http.ResponseWriter, r *http.Request) {
	uid, _ := auth.UserID(r.Context())
	if _, err := h.pool.Exec(r.Context(), `INSERT INTO taste_exclusions (user_id, track_id)
		SELECT $1, id FROM tracks WHERE id = $2 ON CONFLICT DO NOTHING`, uid, chi.URLParam(r, "trackId")); err != nil {
		internal(w, "exclude from taste", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// IncludeInTaste is DELETE /v1/me/taste-exclusions/{trackId} -> 204, also when it was not excluded.
func (h *Handler) IncludeInTaste(w http.ResponseWriter, r *http.Request) {
	uid, _ := auth.UserID(r.Context())
	if _, err := h.pool.Exec(r.Context(), `DELETE FROM taste_exclusions WHERE user_id = $1 AND track_id = $2`,
		uid, chi.URLParam(r, "trackId")); err != nil {
		internal(w, "include in taste", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
