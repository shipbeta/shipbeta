-- +goose Up
ALTER TABLE organizations ADD COLUMN install_note text NOT NULL DEFAULT '';

-- Goes up when a reset link is used, so each works once. Changing the password
-- in the usual way doesn't affect it.
ALTER TABLE users ADD COLUMN reset_version integer NOT NULL DEFAULT 0;

-- Which build emails were sent, so nobody gets the same one twice.
CREATE TABLE build_emails (
    org_id     uuid NOT NULL,
    link_id    uuid NOT NULL,
    build_id   uuid NOT NULL,
    tester_id  uuid NOT NULL REFERENCES testers (id) ON DELETE CASCADE,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (link_id, build_id, tester_id),
    FOREIGN KEY (org_id, link_id) REFERENCES share_links (org_id, id) ON DELETE CASCADE,
    FOREIGN KEY (org_id, build_id) REFERENCES builds (org_id, id) ON DELETE CASCADE
);

-- +goose Down
DROP TABLE build_emails;
ALTER TABLE users DROP COLUMN reset_version;
ALTER TABLE organizations DROP COLUMN install_note;
