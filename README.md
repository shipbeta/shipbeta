# ShipBeta

Self-hosted distribution for iOS and Android test builds. Upload an IPA or APK, share a link, and testers install it without the App Store or Play Store.

- **Upload** by dropping a file on the dashboard, or with one `curl` command.
- **Share** a link or QR code, with an optional password, end date and install limit.
- **Install** from a page that explains each step, and says so when a build can't be installed.

- **Work as a team** with invite links, roles, and separate API tokens for scripts.

- **Automate** uploads with a command-line tool and a GitHub Action.

**Status: early development.** Tester groups, email and iPhone device ID collection come next.

## Run it

```sh
cd deploy
cp .env.example .env    # then fill in the secrets
docker compose up -d
```

Open http://localhost:8090 and create the owner account. The setup code is your `SHIPBETA_ADMIN_TOKEN`.

iPhones only install over HTTPS. If you have a domain, `compose.caddy.yml` sets that up for you.

## Command-line tool

Until the first release, build it with Go: `go build -o shipbeta ./cmd/shipbeta`.

```sh
shipbeta login https://builds.example.com    # asks for a token from the API tokens page
shipbeta upload app.ipa --expires 30d        # prints the install link
```

Run `shipbeta help` for everything else, such as listing builds and turning off links.

## Upload from CI

There's a GitHub Action, and examples for Fastlane, GitLab and plain scripts. See [docs/ci.md](docs/ci.md).

The full API reference is at `/api/docs` on your server.

## Roles

| | Owner | Admin | Developer | Viewer |
|---|:-:|:-:|:-:|:-:|
| See and download builds | ✓ | ✓ | ✓ | ✓ |
| Upload, share, edit and delete builds | ✓ | ✓ | ✓ | |
| Manage people and API tokens, delete apps | ✓ | ✓ | | |
| Add, change or remove owners | ✓ | | | |

API tokens work as a developer or a viewer.

## If you forget your password

There's no email yet, so reset it on the server:

```sh
docker compose exec app /shipbeta reset-password you@example.com
```

`SHIPBETA_ADMIN_TOKEN` also works as an API token with admin rights. Keep it for setup and emergencies.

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
- There's no email yet, so you send invite links yourself, and a forgotten password is reset on the server.

## License

[AGPL-3.0](LICENSE)
