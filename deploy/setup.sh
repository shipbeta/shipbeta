#!/bin/sh
# Sets up ShipBeta on this server, with automatic HTTPS:
#
#   sh setup.sh builds.example.com
#
# It puts everything in ./shipbeta, makes fresh keys and starts the containers.
# It installs nothing else, and never changes an existing ./shipbeta.
set -eu

version=0.1.1
files=${SHIPBETA_FILES:-https://raw.githubusercontent.com/shipbeta/shipbeta/v$version/deploy}

ok() { printf '  \342\234\223 %s\n' "$1"; }
stop() { printf '\n%s\n' "$1" >&2; exit 1; }
sudo=${SUDO_UID:+sudo } # for the commands in messages

# People paste addresses, so accept "https://Builds.Example.com/" too.
domain=$(printf '%s' "${1:-}" | tr '[:upper:]' '[:lower:]' | sed -e 's|^https*://||' -e 's|/*$||')
[ -n "$domain" ] || stop "Add your domain, like this: sh setup.sh builds.example.com"
case $domain in
  *[!a-z0-9.-]* | .* | -* | *. | *- | *..*) stop "\"$domain\" isn't a domain. Use one like builds.example.com" ;;
  *[!0-9.]*.* | *.*[!0-9.]*) ;;
  *) stop "\"$domain\" isn't a domain. Use one like builds.example.com, because iPhones need HTTPS." ;;
esac

[ ! -e shipbeta ] || stop "There's already a \"shipbeta\" here, so nothing was changed.
To start it again:  cd shipbeta && ${sudo}docker compose up -d --wait
To upgrade it:      https://github.com/shipbeta/shipbeta/blob/main/docs/backup.md#upgrade"

command -v curl >/dev/null || stop "Install curl first."
command -v docker >/dev/null || stop "Install Docker first: https://docs.docker.com/engine/install/"
docker info >/dev/null 2>&1 || stop "Docker isn't running, or you may not use it. Try: sudo sh setup.sh $domain"
docker compose version >/dev/null 2>&1 || stop "Install the Docker Compose plugin first: https://docs.docker.com/compose/install/linux/"
ok "Docker is ready"

# Prepared on the side, so a failed download leaves nothing half done.
umask 077
work=$(mktemp -d ./.shipbeta-setup.XXXXXX)
trap 'rm -rf "$work"' EXIT
trap 'exit 1' INT TERM
for f in compose.yml compose.caddy.yml .env.example; do
  curl -fsSL -o "$work/$f" "$files/$f" || stop "Couldn't download $f from $files"
done

key() { od -An -N32 -tx1 /dev/urandom | tr -d ' \n'; }
code=$(key)
sed -e "s|^SHIPBETA_SECRET_KEY=.*|SHIPBETA_SECRET_KEY=$(key)|" \
  -e "s|^SHIPBETA_ADMIN_TOKEN=.*|SHIPBETA_ADMIN_TOKEN=$code|" \
  -e "s|^POSTGRES_PASSWORD=.*|POSTGRES_PASSWORD=$(key)|" \
  -e "s|^#COMPOSE_FILE=.*|COMPOSE_FILE=compose.yml:compose.caddy.yml|" \
  -e "s|^#SHIPBETA_DOMAIN=.*|SHIPBETA_DOMAIN=$domain|" \
  "$work/.env.example" >"$work/.env"
rm "$work/.env.example"
for name in SHIPBETA_SECRET_KEY SHIPBETA_ADMIN_TOKEN POSTGRES_PASSWORD COMPOSE_FILE SHIPBETA_DOMAIN; do
  grep -q "^$name=." "$work/.env" || stop "The settings file from $files is missing $name."
done
(cd "$work" && docker compose config -q) || stop "Your Docker Compose may be too old. ShipBeta needs version 2.24.4 or newer."
# With sudo, the folder still belongs to the person who ran it.
[ -z "${SUDO_UID:-}" ] || chown -R "$SUDO_UID:${SUDO_GID:-$SUDO_UID}" "$work"
mv "$work" shipbeta
cd shipbeta
ok "Files and fresh keys are in $(pwd)"

docker compose up -d --wait || stop "It didn't start. To see why:  cd shipbeta && ${sudo}docker compose logs
Ports 80 and 443 have to be free. When it's fixed:  ${sudo}docker compose up -d --wait"
ok "ShipBeta is running"

# The certificate takes a moment, and needs the domain to point here.
tries=${SHIPBETA_TRIES:-20}
while [ "$tries" -gt 0 ] && ! curl -fsS -m 5 -o /dev/null "https://$domain/healthz" 2>/dev/null; do
  tries=$((tries - 1))
  sleep 3
done
if [ "$tries" -gt 0 ]; then
  ok "https://$domain works"
else
  printf '\nhttps://%s does not answer yet. Point the domain at this server and open\nports 80 and 443. The certificate then arrives by itself.\n' "$domain"
fi

cat <<END

Open https://$domain and create your account.
Setup code: $code

Keep shipbeta/.env private and back it up. It holds your keys.
END
