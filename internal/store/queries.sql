-- Every query on tenant data takes org_id. The exceptions say why.

-- name: FirstOrganization :one
SELECT * FROM organizations ORDER BY created_at, id LIMIT 1;

-- name: CreateOrganization :one
INSERT INTO organizations (id, name) VALUES ($1, $2) RETURNING *;

-- name: RenameOrganization :exec
UPDATE organizations SET name = $2 WHERE id = $1;

-- name: CountUsers :one
SELECT count(*) FROM users;

-- name: LockSetup :exec
-- Makes two simultaneous first-time setups run one after the other.
SELECT pg_advisory_xact_lock(7305001);

-- name: CreateUser :one
INSERT INTO users (id, email, name, password_hash) VALUES ($1, $2, $3, $4) RETURNING *;

-- name: UserByEmail :one
SELECT * FROM users WHERE lower(email) = lower(@email::text);

-- name: UserByID :one
SELECT * FROM users WHERE id = $1;

-- name: SetUserPassword :exec
UPDATE users SET password_hash = $2 WHERE id = $1;

-- name: CreateMembership :exec
INSERT INTO memberships (org_id, user_id, role) VALUES ($1, $2, $3);

-- name: FirstMembership :one
SELECT * FROM memberships WHERE user_id = $1 ORDER BY created_at, org_id LIMIT 1;

-- name: CreateSession :exec
INSERT INTO sessions (token_hash, user_id, org_id, expires_at) VALUES ($1, $2, $3, $4);

-- name: SessionByToken :one
SELECT sqlc.embed(users), sqlc.embed(organizations), m.role
FROM sessions s
JOIN users ON users.id = s.user_id
JOIN organizations ON organizations.id = s.org_id
JOIN memberships m ON m.org_id = s.org_id AND m.user_id = s.user_id
WHERE s.token_hash = $1 AND s.expires_at > now();

-- name: DeleteSession :exec
DELETE FROM sessions WHERE token_hash = $1;

-- name: DeleteOtherSessions :exec
DELETE FROM sessions WHERE user_id = $1 AND token_hash <> $2;

-- name: DeleteExpiredSessions :exec
DELETE FROM sessions WHERE expires_at <= now();

-- name: UpsertApp :one
INSERT INTO apps (id, org_id, platform, bundle_id, name) VALUES ($1, $2, $3, $4, $5)
ON CONFLICT (org_id, platform, bundle_id) DO UPDATE SET name = EXCLUDED.name
RETURNING *;

-- name: ListApps :many
SELECT sqlc.embed(apps),
    (SELECT count(*) FROM builds b WHERE b.app_id = apps.id AND b.status = 'ready') AS build_count,
    (SELECT count(*) FROM install_events e JOIN builds b ON b.id = e.build_id WHERE b.app_id = apps.id) AS install_count
FROM apps WHERE apps.org_id = $1;

-- name: LatestBuilds :many
SELECT DISTINCT ON (app_id) * FROM builds WHERE org_id = $1 AND status = 'ready'
ORDER BY app_id, id DESC;

-- name: GetApp :one
SELECT * FROM apps WHERE org_id = $1 AND id = $2;

-- name: DeleteApp :execrows
DELETE FROM apps WHERE org_id = $1 AND id = $2;

-- name: DeleteAppBuilds :many
DELETE FROM builds WHERE org_id = $1 AND app_id = $2 RETURNING storage_key, icon_key;

-- name: CreateUpload :one
INSERT INTO uploads (id, org_id, created_by, file_name, notes, size_bytes, part_size, storage_key, storage_upload_id, expires_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10) RETURNING *;

-- name: ClaimUpload :one
-- Only one request can move an upload out of 'open'.
UPDATE uploads SET status = $3
WHERE org_id = $1 AND id = $2 AND status = 'open' AND expires_at > now()
RETURNING *;

-- name: SetUploadStatus :exec
UPDATE uploads SET status = $3 WHERE org_id = $1 AND id = $2;

-- name: ExpiredUploads :many
-- Maintenance across all organizations.
SELECT * FROM uploads WHERE status IN ('open', 'completing') AND expires_at < now() - interval '1 hour' LIMIT 500;

-- name: DeleteOldUploads :exec
-- Maintenance across all organizations.
DELETE FROM uploads WHERE status IN ('completed', 'aborted') AND created_at < now() - interval '7 days';

-- name: CreateBuild :one
INSERT INTO builds (id, org_id, created_by, file_name, storage_key, size_bytes, notes)
VALUES ($1, $2, $3, $4, $5, $6, $7) RETURNING *;

-- name: GetBuild :one
SELECT * FROM builds WHERE org_id = $1 AND id = $2;

-- name: ListBuilds :many
SELECT sqlc.embed(builds), (SELECT count(*) FROM install_events e WHERE e.build_id = builds.id) AS install_count
FROM builds
WHERE builds.org_id = @org_id AND builds.app_id = @app_id AND builds.status = 'ready'
    AND (sqlc.narg('before')::uuid IS NULL OR builds.id < sqlc.narg('before')::uuid)
ORDER BY builds.id DESC LIMIT @max_rows;

-- name: UnfinishedBuilds :many
SELECT * FROM builds WHERE org_id = $1 AND status <> 'ready' ORDER BY id DESC LIMIT 20;

-- name: LatestReadyBuild :one
SELECT * FROM builds WHERE org_id = $1 AND app_id = $2 AND status = 'ready'
ORDER BY id DESC LIMIT 1;

-- name: UpdateBuildNotes :one
UPDATE builds SET notes = $3 WHERE org_id = $1 AND id = $2 RETURNING *;

-- name: DeleteBuild :one
DELETE FROM builds WHERE org_id = $1 AND id = $2 RETURNING storage_key, icon_key;

-- name: MarkBuildReady :one
UPDATE builds SET status = 'ready', app_id = $3, sha256 = $4, icon_key = $5, name = $6, version = $7,
    build_number = $8, min_os = $9, signing = $10, team_name = $11, profile_expires_at = $12
WHERE org_id = $1 AND id = $2 AND status = 'processing' RETURNING *;

-- name: MarkBuildFailed :exec
UPDATE builds SET status = 'failed', error = $3 WHERE org_id = $1 AND id = $2 AND status = 'processing';

-- name: FailStuckBuilds :exec
-- Maintenance across all organizations.
UPDATE builds SET status = 'failed', error = 'Processing took too long. Try uploading it again.'
WHERE status = 'processing' AND created_at < now() - interval '3 hours';

-- name: DeleteOldFailedBuilds :many
-- Maintenance across all organizations.
DELETE FROM builds WHERE status = 'failed' AND created_at < now() - interval '7 days' RETURNING storage_key, icon_key;

-- name: AddBuildDevices :exec
INSERT INTO build_devices (org_id, build_id, device_id)
SELECT @org_id, @build_id, unnest(@device_ids::text[]);

-- name: CreateLink :one
INSERT INTO share_links (id, org_id, slug, app_id, build_id, created_by, name, password_hash, expires_at, install_limit)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10) RETURNING *;

-- name: ListLinks :many
SELECT * FROM share_links WHERE org_id = $1 AND app_id = $2 ORDER BY id DESC;

-- name: GetLink :one
SELECT * FROM share_links WHERE org_id = $1 AND id = $2;

-- name: UpdateLink :one
UPDATE share_links SET name = $3, password_hash = $4, expires_at = $5, install_limit = $6
WHERE org_id = $1 AND id = $2 AND revoked_at IS NULL RETURNING *;

-- name: RevokeLink :execrows
UPDATE share_links SET revoked_at = coalesce(revoked_at, now()) WHERE org_id = $1 AND id = $2;

-- name: ActiveLinkBySlug :one
-- No org_id: the slug itself is the secret.
SELECT * FROM share_links
WHERE slug = $1 AND revoked_at IS NULL AND (expires_at IS NULL OR expires_at > now());

-- name: RecordInstall :execrows
INSERT INTO install_events (id, org_id, link_id, build_id) VALUES ($1, $2, $3, $4) ON CONFLICT (id) DO NOTHING;

-- name: CountInstall :execrows
UPDATE share_links SET install_count = install_count + 1
WHERE org_id = $1 AND id = $2 AND (install_limit IS NULL OR install_count < install_limit);
