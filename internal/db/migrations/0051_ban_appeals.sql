-- What a suspended person is told, apart from the team's own reason, and their requests for another look, which are
-- kept with the website's messages but belong to the account.
ALTER TABLE users ADD COLUMN ban_public_reason text NOT NULL DEFAULT '';
ALTER TABLE inquiries ADD COLUMN user_id uuid REFERENCES users(id) ON DELETE CASCADE;
CREATE INDEX inquiries_user_idx ON inquiries (user_id, created_at DESC) WHERE user_id IS NOT NULL;
