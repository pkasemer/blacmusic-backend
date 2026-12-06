-- Each song's tempo, in beats a minute. The worker estimates it from the audio (new uploads and, once, every song
-- there already is); the team can set it where the estimate is wrong, and what they set is what counts.
ALTER TABLE tracks
    ADD COLUMN tempo_bpm        real,        -- estimated from the audio; null when there is no beat to measure
    ADD COLUMN tempo_confidence real,        -- how clearly the audio repeats at that speed, 0 to 1
    ADD COLUMN tempo_checked_at timestamptz, -- null: still to be measured
    ADD COLUMN tempo_set_bpm    real CHECK (tempo_set_bpm BETWEEN 30 AND 300), -- the team's correction
    ADD COLUMN tempo_set_by     uuid REFERENCES users(id) ON DELETE SET NULL,
    ADD COLUMN tempo_set_at     timestamptz;
CREATE INDEX tracks_tempo_waiting_idx ON tracks (created_at) WHERE tempo_checked_at IS NULL;

-- As in 0037, with the tempo: the team's where they set one (as certain as can be), else the estimate and how sure
-- it is. The engine decides how sure is sure enough.
CREATE OR REPLACE VIEW rec_track_features AS
       -- a song without an artist counts as its own, so such songs are not held to one artist's share between them
SELECT t.id AS track_id, COALESCE(t.artist_id, 'none:' || t.id) AS artist_id, a.owner_user_id AS artist_owner,
       COALESCE(al.release_date::timestamptz, al.published_at, t.created_at) AS released_at,
       -- the list's id when the genre is one of its names, else the name itself; none if the team rejected it
       CASE WHEN EXISTS (SELECT 1 FROM track_genres r WHERE r.track_id = t.id AND r.genre_id = g.id AND r.verification = 'rejected') THEN ''
            ELSE COALESCE(g.id, lower(COALESCE(NULLIF(t.genre, ''), al.genre, ''))) END AS genre,
       ARRAY(SELECT x.genre_id FROM track_genres x WHERE x.track_id = t.id AND x.verification <> 'rejected') AS genres,
       ARRAY(SELECT x.language_id FROM track_languages x WHERE x.track_id = t.id AND x.verification = 'verified' AND x.role = 'primary') AS primary_languages,
       ARRAY(SELECT x.language_id FROM track_languages x WHERE x.track_id = t.id AND x.verification = 'verified' AND x.role = 'secondary') AS other_languages,
       ARRAY(SELECT x.region_id FROM track_regions x WHERE x.track_id = t.id AND x.verification = 'verified') AS regions,
       ARRAY(SELECT x.culture_id FROM track_cultures x WHERE x.track_id = t.id AND x.verification = 'verified') AS cultures,
       ARRAY(SELECT x.kind || ':' || x.attribute_id FROM track_attributes x WHERE x.track_id = t.id AND x.verification = 'verified') AS attributes,
       COALESCE(t.tempo_set_bpm, t.tempo_bpm) AS tempo_bpm,
       (CASE WHEN t.tempo_set_bpm IS NOT NULL THEN 1 ELSE COALESCE(t.tempo_confidence, 0) END)::real AS tempo_confidence
FROM tracks t
LEFT JOIN artists a ON a.id = t.artist_id
LEFT JOIN albums al ON al.id = t.album_id
LEFT JOIN tax_genres g ON lower(g.label) = lower(COALESCE(NULLIF(t.genre, ''), al.genre))
WHERE t.visibility = 'public' AND a.banned_at IS NULL AND EXISTS (SELECT 1 FROM track_sources s WHERE s.track_id = t.id AND s.source = 'native');
