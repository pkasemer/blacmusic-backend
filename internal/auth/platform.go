package auth

import (
	"context"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// PlatformHeader is how the app says what it runs on: "ios" or "android". It is the only source; the server does not
// guess from anything else.
const PlatformHeader = "X-Blac-Platform"

// ClientPlatform is what the request's app says it runs on, "" when it does not say.
func ClientPlatform(r *http.Request) string {
	switch p := strings.ToLower(strings.TrimSpace(r.Header.Get(PlatformHeader))); p {
	case "ios", "android":
		return p
	}
	return ""
}

const sawQuery = `INSERT INTO user_platforms (user_id, platform) VALUES ($1, $2)
	ON CONFLICT (user_id, platform) DO UPDATE SET last_seen = now()`

// noteJoin keeps what a new account was made on. Failing to is never a reason to fail the sign-up.
func (s *Service) noteJoin(r *http.Request, userID string) {
	p := ClientPlatform(r)
	if p == "" {
		return
	}
	_, err := s.pool.Exec(r.Context(), `UPDATE users SET signup_platform = $2 WHERE id = $1 AND signup_platform = ''`, userID, p)
	if err == nil {
		_, err = s.pool.Exec(r.Context(), sawQuery, userID, p)
	}
	if err != nil {
		slog.Warn("sign-up platform not kept", "err", err)
	}
}

// seenEvery is how often a platform still in use is written down again.
const seenEvery = 12 * time.Hour

// PlatformSeen notes what signed-in people use the app on. It goes after the sign-in check.
func PlatformSeen(pool *pgxpool.Pool) func(http.Handler) http.Handler {
	var mu sync.Mutex
	written := map[string]time.Time{}
	due := func(key string) bool {
		mu.Lock()
		defer mu.Unlock()
		if at, ok := written[key]; ok && time.Since(at) < seenEvery {
			return false
		}
		if len(written) >= 50000 { // forgetting only costs a write
			clear(written)
		}
		written[key] = time.Now()
		return true
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if id, ok := UserID(r.Context()); ok {
				if p := ClientPlatform(r); p != "" && due(id+" "+p) {
					ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
					if _, err := pool.Exec(ctx, sawQuery, id, p); err != nil {
						slog.Warn("platform not noted", "err", err)
					}
					cancel()
				}
			}
			next.ServeHTTP(w, r)
		})
	}
}
