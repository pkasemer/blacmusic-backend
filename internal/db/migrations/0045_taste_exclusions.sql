-- Songs a listener has taken out of their taste profile. Nothing they did with one counts towards what is recommended
-- to them, and it is not suggested to them; the history itself is kept, so including it again brings it back. Play
-- counts, artists' statistics and rankings made from everyone's listening are not affected.
CREATE TABLE taste_exclusions (
    user_id    uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    track_id   text NOT NULL REFERENCES tracks(id) ON DELETE CASCADE,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, track_id)
);
CREATE INDEX taste_exclusions_track_idx ON taste_exclusions (track_id);

-- As in 0037, leaving out what each listener excluded.
CREATE OR REPLACE VIEW rec_user_tracks AS
SELECT user_id, track_id,
       sum(listens)::int AS listens,
       sum(completes)::int AS completes, sum(completes_w)::float8 AS completes_w,
       sum(replays_w)::float8 AS replays_w,
       sum(skips)::int AS skips, sum(skips_w)::float8 AS skips_w,
       sum(weak_skips)::int AS weak_skips, sum(weak_skips_w)::float8 AS weak_skips_w,
       sum(plays_w)::float8 AS plays_w,
       sum(playlist_adds)::int AS playlist_adds,
       bool_or(liked) AS liked, bool_or(unliked) AS unliked, bool_or(saved) AS saved,
       max(heard_at) AS last_heard_at, max(skipped_at) AS last_skipped_at, max(weak_skipped_at) AS last_weak_skipped_at
FROM (
    SELECT user_id, track_id, count(*) AS listens,
           count(*) FILTER (WHERE outcome = 'completed') AS completes,
           COALESCE(sum(w) FILTER (WHERE outcome = 'completed'), 0) AS completes_w,
           COALESCE(sum(w) FILTER (WHERE outcome = 'completed' AND replay), 0) AS replays_w,
           count(*) FILTER (WHERE outcome = 'skipped' AND capture >= 2) AS skips,
           -- leaving a song almost at once says more than leaving it late
           COALESCE(sum(w * CASE WHEN completion < 30 THEN 1.0 ELSE 0.5 END) FILTER (WHERE outcome = 'skipped' AND capture >= 2), 0) AS skips_w,
           count(*) FILTER (WHERE outcome = 'skipped' AND capture < 2) AS weak_skips,
           COALESCE(sum(w) FILTER (WHERE outcome = 'skipped' AND capture < 2), 0) AS weak_skips_w,
           0::float8 AS plays_w, 0 AS playlist_adds, false AS liked, false AS unliked, false AS saved,
           max(at) AS heard_at,
           max(at) FILTER (WHERE outcome = 'skipped' AND capture >= 2) AS skipped_at,
           max(at) FILTER (WHERE outcome = 'skipped' AND capture < 2) AS weak_skipped_at
    FROM (SELECT e.*, exp(-0.6931 * GREATEST(extract(epoch FROM now() - e.at), 0) / 86400 / 45) AS w
          FROM listening_events e WHERE e.type = 'listen' AND e.at > now() - interval '180 days') l
    GROUP BY user_id, track_id
    UNION ALL -- the latest tap on the heart
    SELECT user_id, track_id, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, type = 'like', type = 'unlike', false, NULL, NULL, NULL
    FROM (SELECT DISTINCT ON (user_id, track_id) user_id, track_id, type FROM listening_events
          WHERE type IN ('like', 'unlike') ORDER BY user_id, track_id, at DESC) k
    UNION ALL
    SELECT user_id, track_id, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, false, false, true, NULL, NULL, NULL FROM library_tracks
    UNION ALL -- songs they put in their own playlists and left there; not what the app or the server put in
    SELECT p.owner_id, i.track_id, 0, 0, 0, 0, 0, 0, 0, 0, 0, 1, false, false, false, NULL, NULL, NULL
    FROM playlists p JOIN playlist_items i ON i.playlist_id = p.id AND i.added_by = p.owner_id AND NOT i.by_server
    WHERE p.name <> 'Your sound'
    UNION ALL -- counted plays: older than the listening events, and from apps that send none
    SELECT user_id, track_id, 0, 0, 0, 0, 0, 0, 0, 0,
           exp(-0.6931 * GREATEST(extract(epoch FROM now() - at), 0) / 86400 / 45), 0, false, false, false, at, NULL, NULL
    FROM plays WHERE user_id IS NOT NULL AND at > now() - interval '180 days'
) x
WHERE track_id <> ''
  AND NOT EXISTS (SELECT 1 FROM taste_exclusions e WHERE e.user_id = x.user_id AND e.track_id = x.track_id)
GROUP BY user_id, track_id;
