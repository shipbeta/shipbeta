# Upload builds automatically

First create a token on your server's **API tokens** page. Choose "Upload builds and share links", and make one for each place that uploads, so you can delete it on its own.

- [GitHub Actions](#github-actions)
- [Fastlane](#fastlane)
- [GitLab CI](#gitlab-ci)
- [Anywhere else](#anywhere-else)

> The examples use version `v0.1.0`. Replace it with the [latest release](https://github.com/shipbeta/shipbeta/releases).

## GitHub Actions

Save the token as a repository secret called `SHIPBETA_TOKEN`.

```yaml
jobs:
  android:
    runs-on: ubuntu-latest
    permissions:
      contents: read
      pull-requests: write # only for "comment"
    steps:
      - uses: actions/checkout@v4
      - run: ./gradlew assembleRelease
      - uses: shipbeta/shipbeta/action@v0.1.0
        with:
          file: app/build/outputs/apk/release/*.apk
          url: https://builds.example.com
          token: ${{ secrets.SHIPBETA_TOKEN }}
          comment: true
```

The link appears in the job summary with a QR code, and on the pull request if `comment` is `true`. Later runs update the same comment.

| Input | What it does |
|---|---|
| `file`, `url`, `token` | Required |
| `notes` | What changed. Uses the commit message or pull request title if left out |
| `latest` | `true` for a link that always installs the newest build |
| `password`, `expires`, `limit` | Rules for the link, such as `7d` or `25` |
| `comment` | `true` to post on the pull request |

Outputs: `link`, `build-id`, `version`. The runner needs `bash`, `curl` and `jq`, which GitHub's own runners have.

An empty `password`, `expires` or `limit` is an error, so a missing secret can't share your build without protection.

**In a public repository, anyone can see the summary and the comment.** Set a `password` if the build isn't public.

## Fastlane

Install the [tool](#anywhere-else) on the machine and set `SHIPBETA_URL` and `SHIPBETA_TOKEN`.

```ruby
require "open3"

lane :beta do
  build_app(export_method: "ad-hoc")
  # Not sh(), which mixes progress messages into the result.
  link, status = Open3.capture2("shipbeta", "upload", lane_context[SharedValues::IPA_OUTPUT_PATH])
  UI.user_error!("The upload to ShipBeta failed") unless status.success?
  UI.success("Install link: #{link.strip}")
end
```

For Android, build with `gradle(task: "assembleRelease")` and use `SharedValues::GRADLE_APK_OUTPUT_PATH`.

## GitLab CI

Add `SHIPBETA_URL` and `SHIPBETA_TOKEN` as CI/CD variables, with the token masked.

```yaml
share:
  image: alpine:3
  needs: [build] # the job that saves app-release.apk as an artifact
  script:
    - wget -qO- https://github.com/shipbeta/shipbeta/releases/download/v0.1.0/shipbeta_linux_amd64.tar.gz | tar xz
    - LINK=$(./shipbeta upload app-release.apk --notes "$CI_COMMIT_TITLE")
    - echo "SHIPBETA_LINK=$LINK" > link.env
  artifacts:
    reports: { dotenv: link.env }
  environment:
    name: testers
    url: $SHIPBETA_LINK
```

The link shows up as the job's environment, and later jobs can use `$SHIPBETA_LINK`.

## Anywhere else

Download the command-line tool for your system from the [releases page](https://github.com/shipbeta/shipbeta/releases). It prints only the link as its result, so any script can use it:

```sh
export SHIPBETA_URL=https://builds.example.com SHIPBETA_TOKEN=...
LINK=$(shipbeta upload app.ipa --notes "Fixes sign-in" --expires 30d)
```

It exits with 0 when everything worked, 1 when something failed and 2 when the command was typed wrong. Add `--json` for all the details. Set `SHIPBETA_LINK_PASSWORD` instead of using `--password`, which can end up in logs.

Without the tool, `curl` is enough to upload:

```sh
curl -fT app.apk -H "Authorization: Bearer $SHIPBETA_TOKEN" "$SHIPBETA_URL/api/v1/builds?fileName=app.apk"
```
