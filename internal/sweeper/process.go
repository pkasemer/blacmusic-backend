package sweeper

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/blacmusic/backend/internal/media"
)

const (
	// MaxDuration is the longest a sweeper may be.
	MaxDuration = 60 * time.Second

	maxAttempts = 3
	pollEvery   = 3 * time.Second
)

// Run converts uploaded sweepers. The worker calls it.
func Run(ctx context.Context, pool *pgxpool.Pool, ffmpeg, ffprobe string) {
	for {
		did, err := ProcessOne(ctx, pool, ffmpeg, ffprobe)
		if err != nil && ctx.Err() == nil {
			slog.Error("sweeper conversion", "err", err)
		}
		if did && err == nil {
			continue
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(pollEvery):
		}
	}
}

// ProcessOne converts the oldest waiting upload, if any. One that failed for a reason other than the file itself is
// tried again after two minutes, a few times.
func ProcessOne(ctx context.Context, pool *pgxpool.Pool, ffmpeg, ffprobe string) (bool, error) {
	var id string
	var original []byte
	var attempts int
	err := pool.QueryRow(ctx, `
		UPDATE sweepers SET attempts = attempts + 1, claimed_at = now() WHERE id = (
			SELECT id FROM sweepers WHERE status = 'processing' AND (claimed_at IS NULL OR claimed_at < now() - interval '2 minutes')
			ORDER BY created_at LIMIT 1 FOR UPDATE SKIP LOCKED)
		RETURNING id, original, attempts`).Scan(&id, &original, &attempts)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	audio, ms, loud, err := convert(ctx, ffmpeg, ffprobe, original)
	var bad *media.InvalidMediaError
	switch {
	case errors.As(err, &bad):
		return true, fail(ctx, pool, id, bad.Msg)
	case err != nil && attempts >= maxAttempts:
		return true, errors.Join(err, fail(ctx, pool, id, "could not convert this file; delete it and upload it again"))
	case err != nil:
		return true, err
	}
	_, err = pool.Exec(ctx, `UPDATE sweepers SET status = 'ready', audio = $2, duration_ms = $3, loudness_lufs = $4, original = NULL
		WHERE id = $1`, id, audio, ms, loud)
	return true, err
}

func fail(ctx context.Context, pool *pgxpool.Pool, id, why string) error {
	_, err := pool.Exec(ctx, `UPDATE sweepers SET status = 'failed', error = $2, original = NULL WHERE id = $1`, id, why)
	return err
}

// convert checks the upload is short audio and makes the MP3 the apps play.
func convert(ctx context.Context, ffmpeg, ffprobe string, original []byte) (audio []byte, ms int, loudness *float64, err error) {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	dir, err := os.MkdirTemp("", "sweeper-*")
	if err != nil {
		return nil, 0, nil, err
	}
	defer os.RemoveAll(dir) //nolint:errcheck
	in, out := filepath.Join(dir, "in"), filepath.Join(dir, "out.mp3")
	if err := os.WriteFile(in, original, 0o600); err != nil {
		return nil, 0, nil, err
	}
	info, err := media.Probe(ctx, ffprobe, in, 0)
	if err != nil {
		return nil, 0, nil, err
	}
	// a little over is allowed for the padding MP3 and AAC add
	tooLong := &media.InvalidMediaError{Msg: "a sweeper can be at most 60 seconds long"}
	if info.Duration > MaxDuration+time.Second {
		return nil, 0, nil, tooLong
	}
	channels := "2"
	if info.Channels == 1 {
		channels = "1"
	}
	cmd := exec.CommandContext(ctx, ffmpeg, "-nostdin", "-hide_banner", "-v", "error", "-protocol_whitelist", "file",
		"-i", in, "-map", "0:a:0", "-vn", "-sn", "-dn", "-map_metadata", "-1", "-t", "62",
		"-c:a", "libmp3lame", "-b:a", "128k", "-ar", "44100", "-ac", channels, "-y", out)
	if err := cmd.Run(); err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) && exit.ExitCode() > 0 {
			return nil, 0, nil, &media.InvalidMediaError{Msg: "could not convert this audio (the file may be damaged)"}
		}
		return nil, 0, nil, err
	}
	made, err := media.Probe(ctx, ffprobe, out, 0)
	if err != nil {
		return nil, 0, nil, err
	}
	if made.Duration <= 0 {
		return nil, 0, nil, &media.InvalidMediaError{Msg: "the file has no audio"}
	}
	if made.Duration > MaxDuration+time.Second { // the upload did not say how long it was
		return nil, 0, nil, tooLong
	}
	if l, err := media.MeasureLoudness(ctx, ffmpeg, out); err == nil && l != nil {
		loudness = &l.IntegratedLUFS
	}
	audio, err = os.ReadFile(out)
	return audio, int(made.Duration.Milliseconds()), loudness, err
}
