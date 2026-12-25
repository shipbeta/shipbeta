-- +goose Up
CREATE TABLE users (
    id            uuid PRIMARY KEY,
    email         text NOT NULL,
    name          text NOT NULL,
    password_hash text NOT NULL,
    created_at    timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX users_email ON users (lower(email));

CREATE TABLE memberships (
    org_id     uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    user_id    uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    role       text NOT NULL CHECK (role IN ('owner', 'admin', 'developer', 'viewer')),
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (org_id, user_id)
);
CREATE INDEX memberships_user ON memberships (user_id);

-- Only a hash of the cookie is stored, so a leaked database can't sign anyone in.
CREATE TABLE sessions (
    token_hash bytea PRIMARY KEY,
    user_id    uuid NOT NULL,
    org_id     uuid NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    expires_at timestamptz NOT NULL,
    FOREIGN KEY (org_id, user_id) REFERENCES memberships (org_id, user_id) ON DELETE CASCADE
);
CREATE INDEX sessions_user ON sessions (user_id);

-- IDs are time-ordered, so "latest" and the build list both sort by ID.
DROP INDEX builds_latest;
CREATE INDEX builds_ready ON builds (org_id, app_id, id DESC) WHERE status = 'ready';

ALTER TABLE uploads ADD COLUMN created_by uuid REFERENCES users (id) ON DELETE SET NULL;
ALTER TABLE builds ADD COLUMN created_by uuid REFERENCES users (id) ON DELETE SET NULL;

ALTER TABLE share_links
    ADD COLUMN name          text NOT NULL DEFAULT '',
    ADD COLUMN password_hash text NOT NULL DEFAULT '',
    ADD COLUMN install_limit integer CHECK (install_limit > 0),
    ADD COLUMN install_count integer NOT NULL DEFAULT 0,
    ADD COLUMN created_by    uuid REFERENCES users (id) ON DELETE SET NULL,
    ADD CONSTRAINT share_links_org_id_id_key UNIQUE (org_id, id);
CREATE INDEX share_links_app ON share_links (org_id, app_id);

-- One row per started install. The ID comes from the signed ticket, so retries
-- of the same install are counted once.
CREATE TABLE install_events (
    id         uuid PRIMARY KEY,
    org_id     uuid NOT NULL,
    link_id    uuid NOT NULL,
    build_id   uuid NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    FOREIGN KEY (org_id, link_id) REFERENCES share_links (org_id, id) ON DELETE CASCADE,
    FOREIGN KEY (org_id, build_id) REFERENCES builds (org_id, id) ON DELETE CASCADE
);
CREATE INDEX install_events_build ON install_events (build_id);
CREATE INDEX install_events_link ON install_events (link_id);

-- +goose Down
DROP TABLE install_events;
ALTER TABLE share_links DROP CONSTRAINT share_links_org_id_id_key, DROP COLUMN name, DROP COLUMN password_hash,
    DROP COLUMN install_limit, DROP COLUMN install_count, DROP COLUMN created_by;
ALTER TABLE builds DROP COLUMN created_by;
DROP INDEX builds_ready;
CREATE INDEX builds_latest ON builds (org_id, app_id, created_at DESC, id DESC) WHERE status = 'ready';
ALTER TABLE uploads DROP COLUMN created_by;
DROP TABLE sessions, memberships, users;
