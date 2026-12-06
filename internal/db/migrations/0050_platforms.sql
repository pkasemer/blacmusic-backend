-- Whether people use the app on an iPhone or an Android phone, as the app itself says. Nothing is worked out from
-- anything else: what the app did not say stays unknown.
ALTER TABLE users ADD COLUMN signup_platform text NOT NULL DEFAULT '' CHECK (signup_platform IN ('', 'ios', 'android'));

-- What each account has been used on since the app began saying.
CREATE TABLE user_platforms (
    user_id    uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    platform   text NOT NULL CHECK (platform IN ('ios', 'android')),
    first_seen timestamptz NOT NULL DEFAULT now(),
    last_seen  timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, platform)
);
