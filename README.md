# ShipBeta

Self-hosted distribution for iOS and Android test builds. Upload an IPA or APK, share a link, and testers install it without the App Store or Play Store.

**Status: early development.** Uploading, metadata, install links and QR codes work through the API. Accounts, a dashboard, a CLI and tester management come next.

## Run it

```sh
cd deploy
cp .env.example .env    # then fill in the secrets
docker compose up -d
```

iPhones only install over HTTPS. If you have a domain, `compose.caddy.yml` sets that up for you.

## Share a build

```sh
# 1. Upload. Processing takes a few seconds.
curl -T app.apk -H "Authorization: Bearer $TOKEN" "$URL/api/v1/builds?fileName=app.apk"

# 2. Create a link with the "id" from step 1. Add "latest": true to always serve the newest build.
curl -X POST "$URL/api/v1/links" -H "Authorization: Bearer $TOKEN" \
  -H "Content-Type: application/json" -d '{"buildId": "BUILD_ID"}'
```

API docs are at `/api/docs` on your server.

## What can be installed

| File | Installs from a link? |
|---|---|
| APK | Yes |
| IPA: Ad Hoc or Development | Only on iPhones registered in its provisioning profile |
| IPA: Enterprise | Yes, within your organization |
| IPA: App Store | No, use TestFlight |
| AAB | No, export an APK |

## Storage

Local disk by default, or any S3-compatible service, including Cloudflare R2. Browser uploads straight to a bucket need a CORS rule on it that allows `PUT` from your address and exposes the `ETag` header.

## Develop

Needs Go 1.27 and Docker.

```sh
make -j test         # all tests, on local and S3-compatible storage
make lint
make generate        # after changing SQL
make services-stop   # remove the test containers
```

## Known limits

- One admin token controls everything until accounts are added.
- Files are parsed inside the server process. A deliberately crafted file could use a lot of memory, so only give upload access to people you trust.
- Abandoned uploads aren't cleaned up yet.

## License

[AGPL-3.0](LICENSE)
