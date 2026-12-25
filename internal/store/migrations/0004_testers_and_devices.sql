-- +goose Up
CREATE TABLE tester_groups (
    id         uuid PRIMARY KEY,
    org_id     uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    name       text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (org_id, id)
);
CREATE UNIQUE INDEX tester_groups_name ON tester_groups (org_id, lower(name));

-- A tester is in at least one group, and is deleted with their last one.
CREATE TABLE testers (
    id              uuid PRIMARY KEY,
    org_id          uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    email           text NOT NULL,
    name            text NOT NULL DEFAULT '',
    created_at      timestamptz NOT NULL DEFAULT now(),
    UNIQUE (org_id, id)
);
CREATE UNIQUE INDEX testers_email ON testers (org_id, lower(email));

-- Kept apart from testers, so a choice to get no emails survives being removed
-- and added again. Addresses are in lower case.
CREATE TABLE email_optouts (
    org_id     uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    email      text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (org_id, email)
);

CREATE TABLE group_members (
    org_id    uuid NOT NULL,
    group_id  uuid NOT NULL,
    tester_id uuid NOT NULL,
    PRIMARY KEY (group_id, tester_id),
    FOREIGN KEY (org_id, group_id) REFERENCES tester_groups (org_id, id) ON DELETE CASCADE,
    FOREIGN KEY (org_id, tester_id) REFERENCES testers (org_id, id) ON DELETE CASCADE
);
CREATE INDEX group_members_tester ON group_members (tester_id);

-- Deleting a group deletes its links. They must never become open to everyone.
ALTER TABLE share_links
    ADD COLUMN group_id uuid,
    ADD COLUMN notify boolean NOT NULL DEFAULT false,
    ADD FOREIGN KEY (org_id, group_id) REFERENCES tester_groups (org_id, id) ON DELETE CASCADE,
    ADD CHECK (group_id IS NULL OR password_hash = ''),
    ADD CHECK (group_id IS NOT NULL OR NOT notify);
ALTER TABLE install_events ADD COLUMN tester_id uuid REFERENCES testers (id) ON DELETE SET NULL;
CREATE INDEX install_events_tester ON install_events (tester_id) WHERE tester_id IS NOT NULL;

-- iPhones and iPads whose owners registered them.
CREATE TABLE devices (
    id          uuid PRIMARY KEY,
    org_id      uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    udid        text NOT NULL,
    name        text NOT NULL,
    product     text NOT NULL,
    tester_id   uuid REFERENCES testers (id) ON DELETE SET NULL,
    created_at  timestamptz NOT NULL DEFAULT now(),
    exported_at timestamptz,
    UNIQUE (org_id, udid)
);

-- One link per organization where people can register an iPhone.
CREATE TABLE device_links (
    org_id     uuid PRIMARY KEY REFERENCES organizations (id) ON DELETE CASCADE,
    slug       text NOT NULL UNIQUE,
    created_at timestamptz NOT NULL DEFAULT now()
);

-- +goose Down
DROP TABLE device_links, devices;
ALTER TABLE install_events DROP COLUMN tester_id;
DELETE FROM share_links WHERE group_id IS NOT NULL;
ALTER TABLE share_links DROP COLUMN notify, DROP COLUMN group_id;
DROP TABLE group_members, email_optouts, testers, tester_groups;
