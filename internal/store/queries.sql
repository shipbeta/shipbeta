-- name: FirstOrganization :one
SELECT * FROM organizations ORDER BY created_at, id LIMIT 1;

-- name: CreateOrganization :one
INSERT INTO organizations (id, name) VALUES ($1, $2) RETURNING *;

-- name: UpsertApp :one
INSERT INTO apps (id, org_id, platform, bundle_id, name) VALUES ($1, $2, $3, $4, $5)
ON CONFLICT (org_id, platform, bundle_id) DO UPDATE SET name = EXCLUDED.name
RETURNING *;

-- name: CreateUpload :one
INSERT INTO uploads (id, org_id, file_name, notes, size_bytes, part_size, storage_key, storage_upload_id, expires_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9) RETURNING *;

-- name: ClaimUpload :one
-- Only one request can move an upload out of 'open'.
UPDATE uploads SET status = $3
WHERE org_id = $1 AND id = $2 AND status = 'open' AND expires_at > now()
RETURNING *;

-- name: SetUploadStatus :exec
UPDATE uploads SET status = $3 WHERE org_id = $1 AND id = $2;

-- name: CreateBuild :one
INSERT INTO builds (id, org_id, file_name, storage_key, size_bytes, notes)
VALUES ($1, $2, $3, $4, $5, $6) RETURNING *;

-- name: GetBuild :one
SELECT * FROM builds WHERE org_id = $1 AND id = $2;

-- name: LatestReadyBuild :one
SELECT * FROM builds WHERE org_id = $1 AND app_id = $2 AND status = 'ready'
ORDER BY created_at DESC, id DESC LIMIT 1;

-- name: ProcessingBuilds :many
-- Used once at startup to resume work interrupted by a restart.
SELECT * FROM builds WHERE status = 'processing' ORDER BY created_at;

-- name: MarkBuildReady :one
UPDATE builds SET status = 'ready', app_id = $3, sha256 = $4, icon_key = $5, name = $6, version = $7,
    build_number = $8, min_os = $9, signing = $10, team_name = $11, profile_expires_at = $12
WHERE org_id = $1 AND id = $2 AND status = 'processing' RETURNING *;

-- name: MarkBuildFailed :exec
UPDATE builds SET status = 'failed', error = $3 WHERE org_id = $1 AND id = $2 AND status = 'processing';

-- name: AddBuildDevices :exec
INSERT INTO build_devices (org_id, build_id, device_id)
SELECT @org_id, @build_id, unnest(@device_ids::text[]);

-- name: GetApp :one
SELECT * FROM apps WHERE org_id = $1 AND id = $2;

-- name: CreateLink :one
INSERT INTO share_links (id, org_id, slug, app_id, build_id, expires_at)
VALUES ($1, $2, $3, $4, $5, $6) RETURNING *;

-- name: RevokeLink :execrows
UPDATE share_links SET revoked_at = coalesce(revoked_at, now()) WHERE org_id = $1 AND id = $2;

-- name: ActiveLinkBySlug :one
-- The one query without org_id: the slug itself is the secret.
SELECT * FROM share_links
WHERE slug = $1 AND revoked_at IS NULL AND (expires_at IS NULL OR expires_at > now());
