# ShipBeta

Self-hosted distribution for iOS and Android test builds. Upload an IPA or APK, share a link, and testers install it without the App Store or Play Store.

- **Upload** by dropping a file on the dashboard, or with one `curl` command.
- **Share** a link or QR code, with an optional password, end date and install limit.
- **Install** from a page that explains each step, and says so when a build can't be installed.

**Status: early development.** Inviting teammates, a CLI and tester management come next.

## Run it

```sh
cd deploy
cp .env.example .env    # then fill in the secrets
docker compose up -d
```

Open http://localhost:8090 and create the owner account. The setup code is your `SHIPBETA_ADMIN_TOKEN`.

iPhones only install over HTTPS. If you have a domain, `compose.caddy.yml` sets that up for you.

## Use it from a script

```sh
# 1. Upload. Processing takes a few seconds. TOKEN is your SHIPBETA_ADMIN_TOKEN.
curl -T app.apk -H "Authorization: Bearer $TOKEN" "$URL/api/v1/builds?fileName=app.apk"

# 2. Create a link with the "id" from step 1. Add "latest": true to always serve the newest build.
curl -X POST "$URL/api/v1/links" -H "Authorization: Bearer $TOKEN" \
  -H "Content-Type: application/json" -d '{"buildId": "BUILD_ID"}'
```

The API reference is at `/api/docs` on your server.

## What can be installed

| File | Installs from a link? |
|---|---|
| APK | Yes |
| IPA: Ad Hoc or Development | Only on iPhones registered in its provisioning profile |
| IPA: Enterprise | Yes, within your organization |
| IPA: App Store | No, use TestFlight |
| AAB | No, export an APK |

## Storage

Files stay on local disk by default. Any S3-compatible service works too, including Cloudflare R2. Browsers upload straight to the bucket, so give it this CORS rule, with your own address:

```json
[{
  "AllowedOrigins": ["https://builds.example.com"],
  "AllowedMethods": ["PUT"],
  "AllowedHeaders": ["content-type"],
  "ExposeHeaders": ["ETag"],
  "MaxAgeSeconds": 3600
}]
```

## How link rules work

- An install counts when someone starts it. Retrying the same install isn't counted again.
- Turning off a link or changing its password also stops install pages that are already open. A download that was started in the last 15 minutes can still finish.
- Build files and links are private, but anyone you give a link to can pass it on. Add a password or a limit if that matters.

## Develop

Needs Go 1.27, Node 24 and Docker.

```sh
make -j test         # server tests on local and S3-compatible storage, and web tests
make e2e             # browser tests
make lint
make generate        # after changing SQL or the API
make services-stop   # remove the test containers
```

For live reload, run the server on port 8090 and `npm run dev` in `web/`.

## Known limits

- Files are parsed inside the server process. A deliberately crafted file could use a lot of memory, so only give upload access to people you trust.
- There's no email yet, so a forgotten password can't be reset from the sign-in page.

## License

[AGPL-3.0](LICENSE)
