package auth

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// A refresh token is exchanged for a new pair once. The phone may never get or keep the new one (the app crashes, the
// answer is lost), so the replaced token is accepted again, and gives another pair, while all of these hold:
//   - none of the tokens issued for it has been used (using one shows it arrived, and ends this for the old one);
//   - at least one of them still works, so signing out, a ban or anything else that ends the session ends this too;
//   - it was replaced within replayWindow and has not expired.
// Using a token also ends the others issued for the same old token. A refused token revokes nothing.
// Any token of a suspended account is answered "suspended", not "invalid": the app must know to sign out for good.

// replayWindow is how long after being replaced a token can still stand in for a lost successor.
const replayWindow = 7 * 24 * time.Hour

// Refresh exchanges a refresh token for a new pair.
func (s *Service) Refresh(ctx context.Context, raw string) (*TokenPair, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck

	hash := HashRefresh(raw)
	var id, userID string
	var parent *string
	var banned bool
	err = tx.QueryRow(ctx, `SELECT t.id::text, t.parent_id::text, u.banned_at IS NOT NULL
		FROM refresh_tokens t JOIN users u ON u.id = t.user_id WHERE t.token_hash = $1`, hash).Scan(&id, &parent, &banned)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrInvalidToken
	}
	if err != nil {
		return nil, err
	}
	var refused error = ErrInvalidToken
	if banned {
		var owner string
		if err := tx.QueryRow(ctx, `SELECT user_id::text FROM refresh_tokens WHERE id = $1`, id).Scan(&owner); err != nil {
			return nil, err
		}
		refused = &BannedError{owner}
	}
	// the older token first: using this one and replaying that one must take turns
	if parent != nil {
		if _, err := tx.Exec(ctx, `SELECT 1 FROM refresh_tokens WHERE id = $1 FOR UPDATE`, *parent); err != nil {
			return nil, err
		}
	}
	var live, unexpired, replayable bool
	if err := tx.QueryRow(ctx, `
		SELECT user_id::text, revoked_at IS NULL, expires_at > now(),
		       replaced_at IS NOT NULL AND replaced_at > now() - make_interval(secs => $2)
		FROM refresh_tokens WHERE id = $1 FOR UPDATE`, id, replayWindow.Seconds()).Scan(&userID, &live, &unexpired, &replayable); err != nil {
		return nil, err
	}
	switch {
	case !unexpired:
		return nil, refused
	case live:
		if _, err := tx.Exec(ctx, `UPDATE refresh_tokens SET revoked_at = now(), replaced_at = now() WHERE id = $1`, id); err != nil {
			return nil, err
		}
		if parent != nil { // this one arrived: the others issued in its place end
			if _, err := tx.Exec(ctx, `UPDATE refresh_tokens SET revoked_at = now() WHERE parent_id = $1 AND id <> $2 AND revoked_at IS NULL`,
				*parent, id); err != nil {
				return nil, err
			}
		}
	case replayable:
		var used, alive bool
		if err := tx.QueryRow(ctx, `SELECT COALESCE(bool_or(replaced_at IS NOT NULL), false), COALESCE(bool_or(revoked_at IS NULL), false)
			FROM refresh_tokens WHERE parent_id = $1`, id).Scan(&used, &alive); err != nil {
			return nil, err
		}
		if used || !alive {
			return nil, refused
		}
	default:
		return nil, refused
	}
	if banned {
		if err := tx.Commit(ctx); err != nil { // the token stays used up
			return nil, err
		}
		return nil, &BannedError{userID}
	}
	pair, err := s.issueIn(ctx, tx, userID, &id)
	if err != nil {
		return nil, err
	}
	return pair, tx.Commit(ctx)
}

// Logout ends the session a refresh token belongs to: the token, whatever was issued for it, and the others issued in
// the same place. Unknown tokens are ignored.
func (s *Service) Logout(ctx context.Context, raw string) error {
	_, err := s.pool.Exec(ctx, `
		WITH t AS (SELECT id, parent_id FROM refresh_tokens WHERE token_hash = $1)
		UPDATE refresh_tokens r SET revoked_at = now() FROM t
		WHERE r.revoked_at IS NULL AND (r.id = t.id OR r.parent_id = t.id OR r.parent_id = t.parent_id)`, HashRefresh(raw))
	return err
}
