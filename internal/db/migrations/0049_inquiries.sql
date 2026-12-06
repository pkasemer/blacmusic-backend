-- What people send through the form on the website: questions, interest in services and job applications. Read by
-- administrators; the worker deletes each after two years, as the privacy policy says.
CREATE TABLE inquiries (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    topic      text NOT NULL,
    name       text NOT NULL,
    email      text NOT NULL,
    phone      text NOT NULL DEFAULT '',
    link       text NOT NULL DEFAULT '',
    message    text NOT NULL,
    status     text NOT NULL DEFAULT 'new' CHECK (status IN ('new', 'open', 'closed')),
    note       text NOT NULL DEFAULT '', -- the team's own
    handled_by uuid REFERENCES users(id) ON DELETE SET NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX inquiries_status_idx ON inquiries (status, created_at DESC);
CREATE INDEX inquiries_created_idx ON inquiries (created_at DESC);
