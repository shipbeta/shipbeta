# ShipBeta

Self-hosted distribution for iOS and Android test builds. Upload an IPA or APK, share a link, and testers install it without the App Store or Play Store.

- **Upload** by dropping a file on the dashboard, or with one `curl` command.
- **Share** a link or QR code, with an optional password, end date and install limit.
- **Install** from a page that explains each step, and says so when a build can't be installed.
- **Work as a team** with invite links, roles, and separate API tokens for scripts.
- **Tell testers** about new builds by email, and share with a group so only they can open the link.
- **Collect iPhone device IDs** from a web page, and see who a build works for before anyone tries.
- **Automate** uploads with a command-line tool and a GitHub Action.

**Status: early development.** The first public release comes after a security review.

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

More: [backups and upgrades](docs/backup.md) · [uploading from CI](docs/ci.md) · [security](SECURITY.md)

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

## Testers and email

Tester groups, emailed invites and password resets need an [SMTP service](docs/install.md#email).

Create a group on the **Testers** page, then choose it under "Who can open it" when you share a build. Testers don't need an account: they sign in with a link sent to their email. Removing someone locks them out right away.

## iPhone device IDs

Ad Hoc and Development builds only run on devices in your Apple developer account.

1. Send testers the registration link from the **Devices** page. They can also register from the install page of any iPhone build.
2. Export the new devices and upload the file under "Register Multiple Devices" in your Apple account.
3. Export your app from Xcode again and upload it. Install pages now tell each tester whether the build includes their iPhone.

ShipBeta asks for the device ID and model only, and checks that an Apple device signed the answer.

## What can be installed

| File | Installs from a link? |
|---|---|
| APK | Yes |
| IPA: Ad Hoc or Development | Only on iPhones registered in its provisioning profile |
| IPA: Enterprise | Yes, within your organization |
| IPA: App Store | No, use TestFlight |
| AAB | No, export an APK |

## How link rules work

- An install counts when someone starts it. Retrying the same install isn't counted again.
- Turning off a link or changing its password also stops install pages that are already open. A download that was started in the last 15 minutes can still finish.
- Build files and links are private, but anyone you give a link to can pass it on. Add a password or a limit if that matters.

## Known limits

- Two builds are processed at a time, so many large ones at once have to wait for each other.
- Files stay in the storage you started with. Moving them between local disk and a bucket isn't automatic.

## Contribute

See [CONTRIBUTING.md](CONTRIBUTING.md) for how to run the tests and find your way around. Please report security problems [privately](SECURITY.md).

## License

[AGPL-3.0](LICENSE)
