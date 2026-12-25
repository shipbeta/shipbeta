-- Every query on tenant data takes org_id. The exceptions say why.

-- name: FirstOrganization :one
SELECT * FROM organizations ORDER BY created_at, id LIMIT 1;

-- name: CreateOrganization :one
INSERT INTO organizations (id, name) VALUES ($1, $2) RETURNING *;

-- name: RenameOrganization :exec
UPDATE organizations SET name = $2 WHERE id = $1;

-- name: UpdateOrganization :exec
UPDATE organizations SET name = $2, install_note = coalesce(sqlc.narg('install_note'), install_note) WHERE id = $1;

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
-- Also ends reset links that were emailed before.
UPDATE users SET password_hash = $2, reset_version = reset_version + 1 WHERE id = $1;

-- name: ReplaceUserPassword :execrows
-- Only if the password is still the one that was checked.
UPDATE users SET password_hash = $2 WHERE id = $1 AND password_hash = @old_hash;

-- name: UseResetLink :execrows
UPDATE users SET password_hash = $2, reset_version = reset_version + 1 WHERE id = $1 AND reset_version = $3;

-- name: CreateMembership :exec
INSERT INTO memberships (org_id, user_id, role) VALUES ($1, $2, $3);

-- name: FirstMembership :one
SELECT * FROM memberships WHERE user_id = $1 ORDER BY created_at, org_id LIMIT 1;

-- name: CreateSession :execrows
-- Only if the password is still the one that was checked. The lock makes this
-- wait for a password change that is being saved.
INSERT INTO sessions (token_hash, user_id, org_id, expires_at)
SELECT @token_hash, u.id, @org_id, @expires_at FROM users u
WHERE u.id = @user_id AND u.password_hash = @password_hash FOR SHARE;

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

-- name: CountOpenUploads :one
SELECT count(*) FROM uploads WHERE org_id = $1 AND status = 'open' AND expires_at > now();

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
SELECT * FROM builds
WHERE builds.org_id = @org_id AND builds.app_id = @app_id AND builds.status = 'ready'
    AND (sqlc.narg('before')::uuid IS NULL OR builds.id < sqlc.narg('before')::uuid)
ORDER BY builds.id DESC LIMIT @max_rows;

-- name: CountInstalls :many
SELECT build_id, count(*) AS installs FROM install_events
WHERE org_id = @org_id AND build_id = ANY(@build_ids::uuid[]) GROUP BY build_id;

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
INSERT INTO share_links (id, org_id, slug, app_id, build_id, created_by, name, password_hash, expires_at, install_limit, group_id, notify)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12) RETURNING *;

-- name: ListLinks :many
SELECT * FROM share_links WHERE org_id = $1 AND app_id = $2 ORDER BY id DESC;

-- name: GetLink :one
SELECT * FROM share_links WHERE org_id = $1 AND id = $2;

-- name: UpdateLink :one
UPDATE share_links SET name = @name, password_hash = coalesce(sqlc.narg('password_hash'), password_hash),
    expires_at = @expires_at, install_limit = @install_limit, notify = @notify
WHERE org_id = @org_id AND id = @id AND revoked_at IS NULL RETURNING *;

-- name: RevokeLink :execrows
UPDATE share_links SET revoked_at = coalesce(revoked_at, now()) WHERE org_id = $1 AND id = $2;

-- name: ActiveLinkBySlug :one
-- No org_id: the slug itself is the secret.
SELECT * FROM share_links
WHERE slug = $1 AND revoked_at IS NULL AND (expires_at IS NULL OR expires_at > now());

-- name: RecordInstall :execrows
INSERT INTO install_events (id, org_id, link_id, build_id, tester_id) VALUES ($1, $2, $3, $4, $5) ON CONFLICT (id) DO NOTHING;

-- name: CountInstall :execrows
UPDATE share_links SET install_count = install_count + 1
WHERE org_id = $1 AND id = $2 AND (install_limit IS NULL OR install_count < install_limit);

-- name: ListMembers :many
SELECT sqlc.embed(users), m.role, m.created_at AS joined_at,
    (SELECT count(*) FROM api_tokens t WHERE t.org_id = m.org_id AND t.created_by = m.user_id) AS token_count
FROM memberships m JOIN users ON users.id = m.user_id
WHERE m.org_id = $1 ORDER BY m.created_at, users.id;

-- name: LockOrganization :exec
-- Member changes happen one at a time, so two owners can't remove each other at once.
SELECT 1 FROM organizations WHERE id = $1 FOR UPDATE;

-- name: MemberRole :one
SELECT role FROM memberships WHERE org_id = $1 AND user_id = $2;

-- name: CountOwners :one
SELECT count(*) FROM memberships WHERE org_id = $1 AND role = 'owner';

-- name: SetMemberRole :exec
UPDATE memberships SET role = $3 WHERE org_id = $1 AND user_id = $2;

-- name: DeleteMembership :exec
DELETE FROM memberships WHERE org_id = $1 AND user_id = $2;

-- name: CreateInvite :one
INSERT INTO invites (id, org_id, token_hash, label, role, created_by, expires_at)
VALUES ($1, $2, $3, $4, $5, $6, $7) RETURNING *;

-- name: ListInvites :many
SELECT * FROM invites WHERE org_id = $1 AND expires_at > now() ORDER BY id DESC;

-- name: DeleteInvite :execrows
DELETE FROM invites WHERE org_id = $1 AND id = $2;

-- name: DeleteInvitesBy :exec
DELETE FROM invites WHERE org_id = $1 AND created_by = $2;

-- name: InviteByToken :one
-- No org_id: the token itself is the secret.
SELECT sqlc.embed(invites), sqlc.embed(organizations)
FROM invites JOIN organizations ON organizations.id = invites.org_id
WHERE invites.token_hash = $1 AND invites.expires_at > now();

-- name: UseInvite :one
-- No org_id: the token itself is the secret. Only one request can use an invite.
DELETE FROM invites WHERE token_hash = $1 AND expires_at > now() RETURNING *;

-- name: DeleteExpiredInvites :exec
-- Maintenance across all organizations.
DELETE FROM invites WHERE expires_at <= now();

-- name: CreateAPIToken :one
INSERT INTO api_tokens (id, org_id, token_hash, name, role, created_by, expires_at)
VALUES ($1, $2, $3, $4, $5, $6, $7) RETURNING *;

-- name: ListAPITokens :many
SELECT sqlc.embed(api_tokens), coalesce(users.name, '')::text AS creator
FROM api_tokens LEFT JOIN users ON users.id = api_tokens.created_by
WHERE api_tokens.org_id = $1 ORDER BY api_tokens.id DESC;

-- name: DeleteAPIToken :execrows
DELETE FROM api_tokens WHERE org_id = $1 AND id = $2;

-- name: APITokenByHash :one
-- No org_id: the token itself is the secret.
SELECT * FROM api_tokens WHERE token_hash = $1 AND (expires_at IS NULL OR expires_at > now());

-- name: TouchAPIToken :exec
-- At most one write a minute for each token.
UPDATE api_tokens SET last_used_at = now()
WHERE org_id = $1 AND id = $2 AND (last_used_at IS NULL OR last_used_at < now() - interval '1 minute');

-- name: ListGroups :many
SELECT * FROM tester_groups WHERE org_id = $1 ORDER BY lower(name);

-- name: GetGroup :one
SELECT * FROM tester_groups WHERE org_id = $1 AND id = $2;

-- name: CreateGroup :one
INSERT INTO tester_groups (id, org_id, name) VALUES ($1, $2, $3) RETURNING *;

-- name: RenameGroup :execrows
UPDATE tester_groups SET name = $3 WHERE org_id = $1 AND id = $2;

-- name: DeleteGroup :execrows
DELETE FROM tester_groups WHERE org_id = $1 AND id = $2;

-- name: ListGroupTesters :many
SELECT m.group_id, sqlc.embed(testers),
    EXISTS (SELECT 1 FROM email_optouts o WHERE o.org_id = m.org_id AND o.email = lower(testers.email)) AS unsubscribed,
    coalesce(i.label, '')::text AS last_install, coalesce(i.created_at, 'epoch')::timestamptz AS last_install_at
FROM group_members m
JOIN testers ON testers.id = m.tester_id
LEFT JOIN LATERAL (
    SELECT b.name || ' ' || b.version AS label, e.created_at
    FROM install_events e JOIN builds b ON b.id = e.build_id
    WHERE e.tester_id = m.tester_id ORDER BY e.created_at DESC LIMIT 1
) i ON true
WHERE m.org_id = $1 ORDER BY lower(testers.email);

-- name: UpsertTester :one
INSERT INTO testers (id, org_id, email, name) VALUES ($1, $2, $3, $4)
ON CONFLICT (org_id, lower(email)) DO UPDATE SET name = CASE WHEN EXCLUDED.name = '' THEN testers.name ELSE EXCLUDED.name END
RETURNING *;

-- name: AddToGroup :exec
INSERT INTO group_members (org_id, group_id, tester_id) VALUES ($1, $2, $3) ON CONFLICT DO NOTHING;

-- name: RemoveFromGroup :execrows
DELETE FROM group_members WHERE org_id = $1 AND group_id = $2 AND tester_id = $3;

-- name: DeleteUngroupedTesters :exec
DELETE FROM testers t WHERE t.org_id = $1 AND NOT EXISTS (SELECT 1 FROM group_members m WHERE m.tester_id = t.id);

-- name: GroupTesterByEmail :one
SELECT testers.* FROM testers JOIN group_members m ON m.tester_id = testers.id
WHERE m.org_id = $1 AND m.group_id = $2 AND lower(testers.email) = lower(@email::text);

-- name: GroupTester :one
SELECT testers.* FROM testers JOIN group_members m ON m.tester_id = testers.id
WHERE m.org_id = $1 AND m.group_id = $2 AND testers.id = $3;

-- name: OptOut :exec
INSERT INTO email_optouts (org_id, email) VALUES ($1, lower(@email::text)) ON CONFLICT DO NOTHING;

-- name: OptIn :exec
DELETE FROM email_optouts WHERE org_id = $1 AND email = lower(@email::text);

-- name: HasOptedOut :one
SELECT EXISTS (SELECT 1 FROM email_optouts WHERE org_id = $1 AND email = lower(@email::text));

-- name: BuildEmailTargets :many
-- Everyone to tell about a build, once each. With link_id, only that link's group.
SELECT DISTINCT ON (m.tester_id) m.tester_id, l.id AS link_id
FROM share_links l
JOIN group_members m ON m.group_id = l.group_id
JOIN testers t ON t.id = m.tester_id
WHERE l.org_id = @org_id AND l.app_id = @app_id
    AND NOT EXISTS (SELECT 1 FROM email_optouts o WHERE o.org_id = l.org_id AND o.email = lower(t.email))
    AND l.notify AND l.revoked_at IS NULL
    AND (l.expires_at IS NULL OR l.expires_at > now())
    AND (l.install_limit IS NULL OR l.install_count < l.install_limit)
    AND CASE WHEN sqlc.narg('link_id')::uuid IS NULL THEN l.build_id IS NULL ELSE l.id = sqlc.narg('link_id')::uuid END
ORDER BY m.tester_id, l.id DESC;

-- name: LogBuildEmail :execrows
INSERT INTO build_emails (org_id, link_id, build_id, tester_id) VALUES ($1, $2, $3, $4) ON CONFLICT DO NOTHING;

-- name: ForgetBuildEmail :exec
DELETE FROM build_emails WHERE link_id = $1 AND build_id = $2 AND tester_id = $3 AND org_id = $4;

-- name: GetOrganization :one
SELECT * FROM organizations WHERE id = $1;

-- name: UpsertDevice :one
INSERT INTO devices (id, org_id, udid, name, product, tester_id) VALUES ($1, $2, $3, $4, $5, $6)
ON CONFLICT (org_id, udid) DO UPDATE SET product = EXCLUDED.product, tester_id = coalesce(EXCLUDED.tester_id, devices.tester_id)
RETURNING *;

-- name: GetDevice :one
SELECT * FROM devices WHERE org_id = $1 AND id = $2;

-- name: ListDevices :many
SELECT sqlc.embed(devices), coalesce(testers.email, '')::text AS tester_email
FROM devices LEFT JOIN testers ON testers.id = devices.tester_id
WHERE devices.org_id = $1 ORDER BY devices.id DESC;

-- name: RenameDevice :execrows
UPDATE devices SET name = $3 WHERE org_id = $1 AND id = $2;

-- name: DeleteDevice :execrows
DELETE FROM devices WHERE org_id = $1 AND id = $2;

-- name: ExportDevices :many
-- Marks devices as exported and returns them.
UPDATE devices SET exported_at = coalesce(exported_at, now())
WHERE org_id = @org_id AND (NOT @only_new::boolean OR exported_at IS NULL) RETURNING *;

-- name: BuildIncludesDevice :one
SELECT EXISTS (SELECT 1 FROM build_devices WHERE org_id = $1 AND build_id = $2 AND device_id = $3);

-- name: DeviceCoverage :many
-- How many registered devices each build can be installed on.
SELECT b.id AS build_id, count(*) AS registered, count(bd.device_id) AS included
FROM builds b
JOIN devices d ON d.org_id = b.org_id
LEFT JOIN build_devices bd ON bd.build_id = b.id AND bd.device_id = d.udid
WHERE b.org_id = @org_id AND b.id = ANY(@build_ids::uuid[]) AND b.signing IN ('ad_hoc', 'development')
GROUP BY b.id;

-- name: GetDeviceLink :one
SELECT * FROM device_links WHERE org_id = $1;

-- name: SetDeviceLink :one
INSERT INTO device_links (org_id, slug) VALUES ($1, $2)
ON CONFLICT (org_id) DO UPDATE SET slug = EXCLUDED.slug, created_at = now() RETURNING *;

-- name: DeleteDeviceLink :exec
DELETE FROM device_links WHERE org_id = $1;

-- name: DeviceLinkBySlug :one
-- No org_id: the slug itself is the secret.
SELECT organizations.* FROM device_links JOIN organizations ON organizations.id = device_links.org_id
WHERE device_links.slug = $1;
