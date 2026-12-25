-- +goose Up
-- Every tenant-owned table has org_id, and foreign keys include it, so a row can
-- never point at another organization's data.
CREATE TABLE organizations (
    id         uuid PRIMARY KEY,
    name       text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE apps (
    id         uuid PRIMARY KEY,
    org_id     uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    platform   text NOT NULL CHECK (platform IN ('ios', 'android')),
    bundle_id  text NOT NULL,
    name       text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (org_id, id),
    UNIQUE (org_id, platform, bundle_id)
);

CREATE TABLE builds (
    id                 uuid PRIMARY KEY,
    org_id             uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    app_id             uuid, -- unknown until the file has been read
    status             text NOT NULL DEFAULT 'processing' CHECK (status IN ('processing', 'ready', 'failed')),
    error              text NOT NULL DEFAULT '',
    file_name          text NOT NULL,
    storage_key        text NOT NULL,
    icon_key           text NOT NULL DEFAULT '',
    size_bytes         bigint NOT NULL,
    sha256             text NOT NULL DEFAULT '',
    name               text NOT NULL DEFAULT '',
    version            text NOT NULL DEFAULT '',
    build_number       text NOT NULL DEFAULT '',
    min_os             text NOT NULL DEFAULT '',
    signing            text NOT NULL DEFAULT '',
    team_name          text NOT NULL DEFAULT '',
    profile_expires_at timestamptz,
    notes              text NOT NULL DEFAULT '',
    created_at         timestamptz NOT NULL DEFAULT now(),
    UNIQUE (org_id, id),
    UNIQUE (org_id, app_id, id),
    FOREIGN KEY (org_id, app_id) REFERENCES apps (org_id, id) ON DELETE CASCADE,
    CHECK (status <> 'ready' OR app_id IS NOT NULL)
);
CREATE INDEX builds_latest ON builds (org_id, app_id, created_at DESC, id DESC) WHERE status = 'ready';
CREATE INDEX builds_processing ON builds (created_at) WHERE status = 'processing';

-- Devices listed in an iOS build's provisioning profile.
CREATE TABLE build_devices (
    org_id    uuid NOT NULL,
    build_id  uuid NOT NULL,
    device_id text NOT NULL,
    PRIMARY KEY (build_id, device_id),
    FOREIGN KEY (org_id, build_id) REFERENCES builds (org_id, id) ON DELETE CASCADE
);

CREATE TABLE uploads (
    id                uuid PRIMARY KEY,
    org_id            uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    status            text NOT NULL DEFAULT 'open' CHECK (status IN ('open', 'completing', 'completed', 'aborted')),
    file_name         text NOT NULL,
    notes             text NOT NULL DEFAULT '',
    size_bytes        bigint NOT NULL,
    part_size         bigint NOT NULL,
    storage_key       text NOT NULL,
    storage_upload_id text NOT NULL,
    expires_at        timestamptz NOT NULL,
    created_at        timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE share_links (
    id         uuid PRIMARY KEY,
    org_id     uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    slug       text NOT NULL UNIQUE,
    app_id     uuid NOT NULL,
    build_id   uuid, -- NULL always serves the latest build
    expires_at timestamptz,
    revoked_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now(),
    FOREIGN KEY (org_id, app_id) REFERENCES apps (org_id, id) ON DELETE CASCADE,
    FOREIGN KEY (org_id, app_id, build_id) REFERENCES builds (org_id, app_id, id) ON DELETE CASCADE
);

-- +goose Down
DROP TABLE share_links, uploads, build_devices, builds, apps, organizations;
