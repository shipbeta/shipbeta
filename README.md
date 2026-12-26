# ShipBeta

Self-hosted distribution for iOS and Android test builds. Upload an IPA or APK, share a link, and testers install it without the App Store or Play Store.

- **Upload** by dropping a file on the dashboard, or with one `curl` command.
- **Share** a link or QR code, with an optional password, end date and install limit.
- **Install** from a page that explains each step, and says so when a build can't be installed.
- **Work as a team** with invite links, roles, and separate API tokens for scripts.
- **Tell testers** about new builds by email, and share with a group so only they can open the link.
- **Collect iPhone device IDs** from a web page, and see who a build works for before anyone tries.
- **Automate** uploads with a command-line tool and a GitHub Action.

**Status: new.** Version 0.1 is the first release. Back up your server before you upgrade, and please [report what breaks](https://github.com/shipbeta/shipbeta/issues).

## Run it

You need a server with Docker, and a domain if your testers use iPhones. **[Follow the setup guide](docs/install.md)**, which takes about 10 minutes.

To try the current source code on your own computer instead:

```sh
git clone https://github.com/shipbeta/shipbeta && cd shipbeta/deploy
cp .env.example .env
for k in SHIPBETA_SECRET_KEY SHIPBETA_ADMIN_TOKEN POSTGRES_PASSWORD; do
  perl -pi -e "s/^$k=.*/$k=$(openssl rand -hex 32)/" .env
done
echo "COMPOSE_FILE=compose.yml:compose.build.yml" >> .env
docker compose up -d --build --wait
```

Then open http://localhost:8090. The setup code is `SHIPBETA_ADMIN_TOKEN` in `.env`.

More: [sharing with testers](docs/testers.md) · [backups and upgrades](docs/backup.md) · [uploading from CI](docs/ci.md) · [security](SECURITY.md)

## Command-line tool

Download it from the [releases page](https://github.com/shipbeta/shipbeta/releases), or build it with Go: `go build -o shipbeta ./cmd/shipbeta`.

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

Use "Forgot your password?" on the sign-in page. If your server can't send email, reset it there instead:

```sh
docker compose exec app /shipbeta reset-password you@example.com
```

`SHIPBETA_ADMIN_TOKEN` also works as an API token with admin rights. Keep it for setup and emergencies.

## Testers and iPhones

Share with anyone, behind a password, or only with a group of testers. iPhones have to be registered for most builds, and ShipBeta collects the device IDs for you. See [docs/testers.md](docs/testers.md).

## Known limits

- Two builds are processed at a time, so many large ones at once have to wait for each other.
- Files stay in the storage you started with. Moving them between local disk and a bucket isn't automatic.
- Not tried for real yet: sending email through an SMTP service, and signed profiles on an iPhone. Automated tests cover both. Please [tell us](https://github.com/shipbeta/shipbeta/issues) how they work for you.

## Contribute

See [CONTRIBUTING.md](CONTRIBUTING.md) for how to run the tests and find your way around. Please report security problems [privately](SECURITY.md).

## License

[AGPL-3.0](LICENSE)
