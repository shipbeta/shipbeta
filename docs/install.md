# Set up ShipBeta

You need a Linux server with [Docker](https://docs.docker.com/engine/install/), 1 GB of memory, and space for your builds. For iPhones you also need a domain, because iOS only installs apps over HTTPS.

## 1. Point your domain at the server

Add a DNS record for the address you want, such as `builds.example.com`, and open ports 80 and 443.

## 2. Run the setup

On the server, with your own domain:

```sh
curl -fsSLO https://raw.githubusercontent.com/shipbeta/shipbeta/v0.1.1/deploy/setup.sh
sh setup.sh builds.example.com
```

If it says that you may not use Docker, run it with `sudo sh setup.sh` and your domain.

It makes a `shipbeta` folder with the settings and fresh keys, starts everything, and gets an HTTPS certificate that renews itself. It installs nothing else, and you can [read it first](https://github.com/shipbeta/shipbeta/blob/main/deploy/setup.sh).

## 3. Create your account

Open your address and enter the setup code from the end of the script. You can find it again in the `shipbeta` folder:

```sh
grep SHIPBETA_ADMIN_TOKEN .env
```

Run the commands in the rest of this guide in that folder too. If the setup needed `sudo`, run `sudo -s` there first.

## Email

Tester groups, emailed invites and password resets need an SMTP service. Fill in the `SHIPBETA_SMTP_` lines in `.env`, then:

```sh
docker compose up -d --wait
docker compose exec app /shipbeta test-email you@example.com
```

## Files in S3 or Cloudflare R2

Files stay on the server by default. To keep them in a bucket, fill in the `SHIPBETA_S3_` lines in `.env` **before** you upload anything, because existing files aren't moved. Browsers upload straight to the bucket, so give it this CORS rule, with your own address:

```json
[{
  "AllowedOrigins": ["https://builds.example.com"],
  "AllowedMethods": ["PUT"],
  "AllowedHeaders": ["content-type"],
  "ExposeHeaders": ["ETag"],
  "MaxAgeSeconds": 3600
}]
```

For R2, create an API token with **Object Read & Write** for that bucket only.

## Your own proxy

Follow [the steps by hand](#set-it-up-by-hand) without the two `COMPOSE_FILE` and `SHIPBETA_DOMAIN` lines, and send your proxy to port 8090. Then:

- Set `SHIPBETA_PUBLIC_URL` to the `https://` address people use.
- Set `SHIPBETA_CLIENT_IP_HEADER` to the header your proxy puts the visitor's address in: usually `X-Forwarded-For`, or `CF-Connecting-IP` for a Cloudflare Tunnel. Limits on password guesses then apply to each visitor.
- Allow large request bodies. In nginx, that's `client_max_body_size 20m;`, or more if you upload whole files with `curl`.
- Don't let people reach port 8090 directly, since they could then fake that header. Set `SHIPBETA_PORT=127.0.0.1:8090` if the proxy runs on the same server.

## Set it up by hand

This does the same as the script:

```sh
mkdir shipbeta && cd shipbeta
base=https://raw.githubusercontent.com/shipbeta/shipbeta/v0.1.1/deploy
curl -fsSO $base/compose.yml -O $base/compose.caddy.yml
curl -fsS -o .env $base/.env.example && chmod 600 .env
for k in SHIPBETA_SECRET_KEY SHIPBETA_ADMIN_TOKEN POSTGRES_PASSWORD; do
  sed -i "s/^$k=.*/$k=$(openssl rand -hex 32)/" .env
done
```

Change these lines in `.env`:

```sh
COMPOSE_FILE=compose.yml:compose.caddy.yml
SHIPBETA_DOMAIN=builds.example.com
```

Then start it:

```sh
docker compose up -d --wait
```

## A "Verified" profile for iPhones

When testers register an iPhone, iOS shows the profile as "Not Signed". It works anyway. To sign it, set `SHIPBETA_PROFILE_CERT` and `SHIPBETA_PROFILE_KEY` to the PEM files of an HTTPS certificate, and mount them into the container with a `compose.override.yml`:

```yaml
services:
  app:
    volumes: ["/etc/letsencrypt:/certs:ro"]
```

The files have to be readable by user 65532. If you set `COMPOSE_FILE`, add `:compose.override.yml` to it.

## If something doesn't work

```sh
docker compose ps
docker compose logs app
```

| Problem | Try |
|---|---|
| "iPhones can't install builds" in the log | `SHIPBETA_PUBLIC_URL` has to start with `https://` |
| Uploads stop at 0% with a bucket | The bucket's CORS rule doesn't allow your address |
| "Too many attempts" for everyone at once | Set `SHIPBETA_CLIENT_IP_HEADER` |
| An iPhone says "Unable to Install" | The build doesn't include that iPhone. See [device IDs](testers.md#iphone-device-ids) |

Next: [share a build with testers](testers.md), [back up your server](backup.md) and [upload from CI](ci.md).
