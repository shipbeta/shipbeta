# Contributing

Thanks for helping. For anything bigger than a small fix, please open an issue first, so we can agree on the approach before you spend time on it.

## Set up

You need Go 1.27, Node 24 and Docker.

```sh
make -j test         # server tests on local and S3-compatible storage, and web tests
make e2e             # browser tests; run "cd web && npx playwright install chromium" once
make lint
make services-stop   # removes the test containers
```

To work on the dashboard with live reload, run the server on port 8090 and `npm run dev` in `web/`.

After changing SQL in `internal/store` or the API in `internal/api`, run `make generate` and commit the result.

For the website, run `npm install` and `npm run dev` in `site/`. The drawings are code in `site/src/data`. After changing them, run `npm run art` there, because the dashboard uses some too.

## Find your way around

| Folder | |
|---|---|
| `cmd/server`, `cmd/shipbeta` | The server and the command-line tool |
| `internal/api` | The REST API. Every endpoint declares the role it needs |
| `internal/install` | The public pages: installing, tester sign-in, device registration |
| `internal/parser`, `internal/sandbox` | Reading IPA and APK files, in a process of its own |
| `internal/builds`, `internal/notify` | Background jobs: processing builds and sending email |
| `internal/store` | SQL queries and migrations |
| `web` | The dashboard |
| `site`, `docs` | The website, and the guides it shows |

## Rules that keep it safe

- Every query on an organization's data takes `org_id`. The test that tries each endpoint from another organization picks up new endpoints by itself.
- Never trust text or files from an upload, and never put them in a log.
- A migration that has been released never changes. Add a new one.
- Fix a bug by first writing a test that fails because of it.

## License

ShipBeta is [AGPL-3.0](LICENSE). By contributing, you agree that your work is released under the same license.
