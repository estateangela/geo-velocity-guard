-- All timestamps are timestamptz: instants, never wall-clock values.
CREATE TABLE IF NOT EXISTS user_status (
    user_id     text PRIMARY KEY,
    list        text        NOT NULL DEFAULT 'NORMAL' CHECK (list IN ('NORMAL', 'GRAY', 'BLACK')),
    updated_at  timestamptz NOT NULL,
    released_at timestamptz
);

CREATE TABLE IF NOT EXISTS activities (
    id         bigserial PRIMARY KEY,
    user_id    text        NOT NULL,
    kind       text        NOT NULL,
    ip         inet        NOT NULL,
    country    text        NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL
);
CREATE INDEX IF NOT EXISTS activities_user_time ON activities (user_id, created_at);

CREATE TABLE IF NOT EXISTS status_logs (
    id         bigserial PRIMARY KEY,
    user_id    text        NOT NULL,
    from_list  text        NOT NULL,
    to_list    text        NOT NULL,
    operator   text        NOT NULL,
    memo       text        NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL
);
CREATE INDEX IF NOT EXISTS status_logs_user_time ON status_logs (user_id, created_at DESC);
