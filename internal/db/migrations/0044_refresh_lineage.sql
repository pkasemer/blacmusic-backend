-- Which token replaced which, so a phone that lost the new one (a crash, a dropped answer) can use the old one again
-- until the new one is used. Tokens replaced before this have no replaced_at and stay dead.
ALTER TABLE refresh_tokens
    ADD COLUMN parent_id   uuid REFERENCES refresh_tokens(id) ON DELETE SET NULL, -- the token this one replaced
    ADD COLUMN replaced_at timestamptz; -- set when the token was exchanged for a new one (not by signing out or a ban)
CREATE INDEX refresh_tokens_parent_idx ON refresh_tokens (parent_id) WHERE parent_id IS NOT NULL;
