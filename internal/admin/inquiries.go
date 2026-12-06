package admin

import (
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"

	"github.com/blacmusic/backend/internal/audit"
	"github.com/blacmusic/backend/internal/httpx"
	"github.com/blacmusic/backend/internal/inquiry"
)

// What people send through the website's form. The audit log records what administrators did with a message, never
// who sent it or what it said.

func (h *Handler) inquiryRoutes(r chi.Router) {
	r.Get("/inquiries", h.inquiries)
	r.Get("/inquiries/{id}", h.inquiry)
	r.Patch("/inquiries/{id}", h.changeInquiry)
	r.Delete("/inquiries/{id}", h.deleteInquiry)
}

type inquirySummary struct {
	ID         string    `json:"id"`
	Topic      string    `json:"topic"`
	TopicLabel string    `json:"topicLabel"`
	Name       string    `json:"name"`
	Email      string    `json:"email"`
	Excerpt    string    `json:"excerpt"`
	Status     string    `json:"status"`
	CreatedAt  time.Time `json:"createdAt"`
	// UserID is the account an appeal belongs to; "" for messages from the website.
	UserID string `json:"userId"`
}

type inquiryDetail struct {
	inquirySummary
	Phone     string    `json:"phone"`
	Link      string    `json:"link"`
	Message   string    `json:"message"`
	Note      string    `json:"note"`
	HandledBy string    `json:"handledBy"`
	UpdatedAt time.Time `json:"updatedAt"`
}

const inquiryColumns = `i.id::text, i.topic, i.name, i.email, left(regexp_replace(i.message, '\s+', ' ', 'g'), 140), i.status, i.created_at, COALESCE(i.user_id::text, '')`

func (s *inquirySummary) fields() []any {
	return []any{&s.ID, &s.Topic, &s.Name, &s.Email, &s.Excerpt, &s.Status, &s.CreatedAt, &s.UserID}
}

func inquiryStatus(s string) bool { return s == "new" || s == "open" || s == "closed" }

// GET /v1/admin/inquiries?status=&topic=&q=&limit=&offset=, newest first.
func (h *Handler) inquiries(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	status, topic := q.Get("status"), q.Get("topic")
	if status != "" && !inquiryStatus(status) {
		reply(w, invalid("status must be new, open or closed"))
		return
	}
	search := ""
	if s := strings.TrimSpace(q.Get("q")); s != "" {
		search = like(s)
	}
	limit, offset := page(r)
	const where = ` FROM inquiries i WHERE ($1 = '' OR i.status = $1) AND ($2 = '' OR i.topic = $2)
		AND ($3 = '' OR i.name ILIKE $3 OR i.email ILIKE $3 OR i.message ILIKE $3)`
	var total, fresh, open, closed int
	if err := h.pool.QueryRow(r.Context(), `SELECT (SELECT count(*)`+where+`),
		(SELECT count(*) FROM inquiries WHERE status = 'new'), (SELECT count(*) FROM inquiries WHERE status = 'open'),
		(SELECT count(*) FROM inquiries WHERE status = 'closed')`, status, topic, search).Scan(&total, &fresh, &open, &closed); err != nil {
		reply(w, err)
		return
	}
	rows, err := h.pool.Query(r.Context(), `SELECT `+inquiryColumns+where+` ORDER BY i.created_at DESC, i.id LIMIT $4 OFFSET $5`,
		status, topic, search, limit, offset)
	if err != nil {
		reply(w, err)
		return
	}
	defer rows.Close()
	list := []inquirySummary{}
	for rows.Next() {
		var s inquirySummary
		if err := rows.Scan(s.fields()...); err != nil {
			reply(w, err)
			return
		}
		s.TopicLabel = inquiry.Label(s.Topic)
		list = append(list, s)
	}
	if err := rows.Err(); err != nil {
		reply(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"inquiries": list, "total": total,
		"counts": map[string]int{"new": fresh, "open": open, "closed": closed}, "topics": inquiry.AllTopics()})
}

const inquiryQuery = `SELECT ` + inquiryColumns + `, i.phone, i.link, i.message, i.note, COALESCE(u.email, ''), i.updated_at
	FROM inquiries i LEFT JOIN users u ON u.id = i.handled_by WHERE i.id::text = $1`

func scanInquiry(row pgx.Row) (inquiryDetail, error) {
	var d inquiryDetail
	err := row.Scan(append(d.fields(), &d.Phone, &d.Link, &d.Message, &d.Note, &d.HandledBy, &d.UpdatedAt)...)
	d.TopicLabel = inquiry.Label(d.Topic)
	return d, err
}

// GET /v1/admin/inquiries/{id}
func (h *Handler) inquiry(w http.ResponseWriter, r *http.Request) {
	d, err := scanInquiry(h.pool.QueryRow(r.Context(), inquiryQuery, param(r, "id")))
	if err != nil {
		reply(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, d)
}

// PATCH /v1/admin/inquiries/{id} {status?, note?}
func (h *Handler) changeInquiry(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Status *string `json:"status"`
		Note   *string `json:"note"`
	}
	if err := decodeBody(w, r, &in, false); err != nil {
		reply(w, err)
		return
	}
	switch {
	case in.Status == nil && in.Note == nil:
		reply(w, invalid("give status or note"))
		return
	case in.Status != nil && !inquiryStatus(*in.Status):
		reply(w, invalid("status must be new, open or closed"))
		return
	case in.Note != nil && (utf8.RuneCountInString(*in.Note) > 2000 || strings.ContainsRune(*in.Note, 0)):
		reply(w, invalid("note must be at most 2000 characters"))
		return
	}
	ctx, id := r.Context(), param(r, "id")
	tx, err := h.pool.Begin(ctx)
	if err != nil {
		reply(w, err)
		return
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	var topic string
	if err := tx.QueryRow(ctx, `UPDATE inquiries SET status = COALESCE($2, status), note = COALESCE($3, note), handled_by = $4, updated_at = now()
		WHERE id::text = $1 RETURNING topic`, id, in.Status, in.Note, actorID(r)).Scan(&topic); err != nil {
		reply(w, err)
		return
	}
	details := map[string]any{"noteChanged": in.Note != nil}
	if in.Status != nil {
		details["status"] = *in.Status
	}
	if err := h.log(ctx, tx, r, audit.Entry{Action: "inquiry.update", TargetType: "inquiry", TargetID: id, TargetLabel: inquiry.Label(topic), Details: details}); err != nil {
		reply(w, err)
		return
	}
	d, err := scanInquiry(tx.QueryRow(ctx, inquiryQuery, id))
	if err == nil {
		err = tx.Commit(ctx)
	}
	if err != nil {
		reply(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, d)
}

// DELETE /v1/admin/inquiries/{id}: for good.
func (h *Handler) deleteInquiry(w http.ResponseWriter, r *http.Request) {
	ctx, id := r.Context(), param(r, "id")
	tx, err := h.pool.Begin(ctx)
	if err != nil {
		reply(w, err)
		return
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	var topic string
	if err := tx.QueryRow(ctx, `DELETE FROM inquiries WHERE id::text = $1 RETURNING topic`, id).Scan(&topic); err != nil {
		reply(w, err)
		return
	}
	if err := h.log(ctx, tx, r, audit.Entry{Action: "inquiry.delete", TargetType: "inquiry", TargetID: id, TargetLabel: inquiry.Label(topic)}); err != nil {
		reply(w, err)
		return
	}
	if err := tx.Commit(ctx); err != nil {
		reply(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
