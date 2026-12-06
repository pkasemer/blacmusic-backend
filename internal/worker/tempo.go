package worker

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/blacmusic/backend/internal/media"
	"github.com/blacmusic/backend/internal/storage"
)

// Every song's tempo is estimated from its audio: a new upload within about half a minute of being ready, and the
// songs from before tempo was measured one after another until none is left.

const (
	tempoBetween = time.Second      // a breath between songs: transcoding and the API come first
	tempoIdle    = 30 * time.Second // between looks when nothing is waiting
	tempoRetry   = time.Hour        // before trying again a song that storage would not give
	tempoTimeout = 5 * time.Minute  // for one song
)

// RunTempo measures songs until ctx is cancelled. It runs apart from the other upkeep, so that a long queue of songs
// never delays a release going live.
func (m *Maintenance) RunTempo(ctx context.Context) {
	later := map[string]time.Time{} // songs to leave for a while
	measured := 0
	for ctx.Err() == nil {
		for id, at := range later {
			if time.Since(at) > tempoRetry {
				delete(later, id)
			}
		}
		skip := make([]string, 0, len(later))
		for id := range later {
			skip = append(skip, id)
		}
		id, retry, err := m.TempoOne(ctx, skip)
		wait := tempoBetween
		switch {
		case err != nil && ctx.Err() == nil:
			slog.Warn("tempo: not measured", "track", id, "err", err)
			wait = tempoIdle
		case id == "":
			if measured > 0 {
				slog.Info("tempo: no songs waiting", "measured", measured)
				measured = 0
			}
			wait = tempoIdle
		case !retry:
			if measured++; measured%100 == 0 {
				slog.Info("tempo: measuring", "measured", measured)
			}
		}
		if retry && id != "" {
			later[id] = time.Now()
		}
		sleep(ctx, wait)
	}
}

// TempoOne measures one waiting song (never one of skip): the newest published first. id is "" when none waits.
// retry is true when the song is still waiting because of something other than its audio. A file that cannot be
// read, or has no beat, is marked as checked and left without a tempo.
func (m *Maintenance) TempoOne(ctx context.Context, skip []string) (id string, retry bool, err error) {
	var key string
	err = m.pool.QueryRow(ctx, `
		SELECT t.id, a.media_key FROM tracks t
		JOIN LATERAL ( -- the medium quality, else any, else the one file of a song from before the qualities
		    SELECT media_key FROM (
		        SELECT media_key, CASE quality WHEN 'medium' THEN 0 ELSE 1 END AS choice, size_bytes FROM track_renditions r WHERE r.track_id = t.id
		        UNION ALL SELECT media_key, 2, 0 FROM track_sources s WHERE s.track_id = t.id AND s.source = 'native') f
		    ORDER BY choice, size_bytes LIMIT 1) a ON true
		WHERE t.tempo_checked_at IS NULL AND NOT (t.id = ANY(COALESCE($1::text[], '{}')))
		ORDER BY t.visibility = 'public' DESC, t.created_at DESC LIMIT 1`, skip).Scan(&id, &key)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("find a song: %w", err)
	}

	dir, err := os.MkdirTemp("", "blac-tempo-*")
	if err != nil {
		return id, true, err
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "audio")

	var tempo *media.Tempo
	if err := m.blobs.Download(ctx, key, path); err != nil {
		if !errors.Is(err, storage.ErrNotFound) {
			return id, true, fmt.Errorf("download: %w", err)
		}
	} else {
		mctx, cancel := context.WithTimeout(ctx, tempoTimeout)
		defer cancel()
		tempo, err = media.MeasureTempo(mctx, m.ffmpeg, path)
		if err != nil {
			var exit *exec.ExitError
			// no ffmpeg, or shutting down: nothing is known about the song yet
			if ctx.Err() != nil || (!errors.As(err, &exit) && mctx.Err() == nil) {
				return id, true, err
			}
			slog.Warn("tempo: the audio cannot be measured", "track", id, "err", err)
			tempo = nil
		}
	}
	var bpm, confidence *float64
	if tempo != nil {
		bpm, confidence = &tempo.BPM, &tempo.Confidence
	}
	if _, err := m.pool.Exec(ctx, `UPDATE tracks SET tempo_bpm = $2, tempo_confidence = $3, tempo_checked_at = now() WHERE id = $1`,
		id, bpm, confidence); err != nil {
		return id, true, fmt.Errorf("save: %w", err)
	}
	return id, false, nil
}
