#!/usr/bin/env bash
# Uploads the build, then shares the link as an output, in the job summary and,
# if asked, on the pull request.
set -euo pipefail
shipbeta=$RUNNER_TEMP/shipbeta-tool/shipbeta

if [[ -z $SHIPBETA_TOKEN ]]; then
  echo "::error::The token is empty. Add it as a secret. Pull requests from forks and Dependabot can't read your secrets."
  exit 1
fi
# The tool's result is read with jq, so check before anything is uploaded.
if ! command -v jq >/dev/null; then
  echo "::error::This runner needs jq. Install it in an earlier step."
  exit 1
fi

# An input that was left out has this value. An empty one usually comes from a
# secret or variable that doesn't exist, and ignoring it would share the build
# without the protection someone asked for.
unused="(not used)"
for name in PASSWORD EXPIRES LIMIT; do
  value=INPUT_$name
  if [[ -z ${!value} ]]; then
    echo "::error::The input \"$(tr '[:upper:]' '[:lower:]' <<<"$name")\" is empty. Check that its secret or variable exists, or remove the input."
    exit 1
  fi
done
protected=
if [[ $INPUT_PASSWORD != "$unused" ]]; then
  echo "::add-mask::$INPUT_PASSWORD"
  export SHIPBETA_LINK_PASSWORD=$INPUT_PASSWORD
  protected=true
fi

if [[ -f $INPUT_FILE ]]; then
  file=$INPUT_FILE
else
  matches=$(compgen -G "$INPUT_FILE" || true)
  if [[ -z $matches ]]; then
    echo "::error::No file matches $INPUT_FILE."
    exit 1
  elif [[ $matches == *$'\n'* ]]; then
    echo "::error::More than one file matches $INPUT_FILE: ${matches//$'\n'/, }"
    exit 1
  fi
  file=$matches
fi

args=(upload "$file" --json --notes "$INPUT_NOTES")
[[ $INPUT_LATEST == true ]] && args+=(--latest)
[[ $INPUT_EXPIRES != "$unused" ]] && args+=(--expires "$INPUT_EXPIRES")
[[ $INPUT_LIMIT != "$unused" ]] && args+=(--limit "$INPUT_LIMIT")

result=$("$shipbeta" "${args[@]}")
get() { jq -r "$1 // \"\"" <<<"$result" | tr -d '\r\n'; }
link=$(get .link.url)
name=$(get .build.name)
version=$(get .build.version)
number=$(get .build.buildNumber)
problem=$(get .build.installProblem)
{
  echo "link=$link"
  echo "build-id=$(get .build.id)"
  echo "version=$version"
} >>"$GITHUB_OUTPUT"
[[ -n $problem ]] && echo "::warning::$problem"
echo "Install link: $link"

# The app's own name could contain Markdown or HTML.
plain() { sed -e 's/&/\&amp;/g' -e 's/</\&lt;/g' -e 's/>/\&gt;/g' -e 's/[][\\`*_|!#]/\\&/g' <<<"$1"; }
report() {
  echo "### $(plain "$name") $(plain "$version") ($(plain "$number"))"
  echo
  [[ -n $problem ]] && { echo "**Phones will refuse this build.** $(plain "$problem")"; echo; }
  echo "[Install on your phone]($link)"
  [[ -n $protected ]] && { echo; echo "Testers need the password."; }
  echo
  echo "<img src=\"$link/qr.png\" width=\"180\" alt=\"QR code for the install page\">"
}
report >>"$GITHUB_STEP_SUMMARY"

if [[ $INPUT_COMMENT == true ]]; then
  if [[ -z $PR_NUMBER ]]; then
    echo "This run isn't for a pull request, so there's nowhere to comment."
    exit 0
  fi
  # One comment per app, updated by later runs instead of adding more.
  marker="<!-- shipbeta:$(get .build.appId) -->"
  body=$(echo "$marker"; report)
  api=repos/$GITHUB_REPOSITORY/issues
  # A personal token comments as its owner. The usual token can't look itself up, and comments as a bot.
  me=$(gh api user --jq .login 2>/dev/null) || me=
  old=$(gh api --paginate "$api/$PR_NUMBER/comments" --jq '.[] | {id, body, login: .user.login, type: .user.type} | @json' |
    jq -r --arg m "$marker" --arg me "$me" \
      'select((.body | startswith($m)) and (if $me == "" then .type == "Bot" else .login == $me end)) | .id' | head -n 1) || old=
  posted=
  if [[ -n $old ]]; then
    posted=$(gh api -X PATCH "$api/comments/$old" -f body="$body" --jq .html_url) || posted=
  fi
  if [[ -z $posted ]]; then
    posted=$(gh api "$api/$PR_NUMBER/comments" -f body="$body" --jq .html_url) || posted=
  fi
  if [[ -n $posted ]]; then
    echo "Comment: $posted"
  else # the build is already uploaded, so this shouldn't fail the job
    echo "::warning::Couldn't comment on the pull request. Give the job the permission \"pull-requests: write\"."
  fi
fi
