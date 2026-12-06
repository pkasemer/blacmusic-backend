-- The short Blac Music audio the apps play between songs, managed by the team. The files are small (an upload is at
-- most about 2 MB), so they are kept here.
CREATE TABLE sweepers (
    id            text PRIMARY KEY,
    name          text NOT NULL,
    status        text NOT NULL DEFAULT 'processing' CHECK (status IN ('processing', 'ready', 'failed')),
    error         text NOT NULL DEFAULT '',
    active        boolean NOT NULL DEFAULT false, -- listeners hear the active ones
    original      bytea,                          -- the upload, until the worker has converted it
    audio         bytea,                          -- the MP3 the apps play
    duration_ms   integer NOT NULL DEFAULT 0,
    loudness_lufs double precision,
    attempts      integer NOT NULL DEFAULT 0,
    claimed_at    timestamptz,
    created_by    uuid,
    created_at    timestamptz NOT NULL DEFAULT now(),
    CHECK (NOT active OR status = 'ready'),
    CHECK (status <> 'ready' OR audio IS NOT NULL)
);

-- One row.
CREATE TABLE sweeper_settings (
    one         boolean PRIMARY KEY DEFAULT true CHECK (one),
    every_songs integer NOT NULL DEFAULT 5 CHECK (every_songs BETWEEN 0 AND 100), -- 0 switches sweepers off
    seeded      boolean NOT NULL DEFAULT false -- the sweeper that came with the server has been added
);
INSERT INTO sweeper_settings DEFAULT VALUES;
