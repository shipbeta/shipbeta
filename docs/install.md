# Set up ShipBeta

You need a Linux server with [Docker](https://docs.docker.com/engine/install/), 1 GB of memory, and space for your builds. For iPhones you also need a domain, because iOS only installs apps over HTTPS.

## 1. Get the files

```sh
mkdir shipbeta && cd shipbeta
base=https://raw.githubusercontent.com/shipbeta/shipbeta/v0.1.0/deploy
curl -fsSO $base/compose.yml -O $base/compose.caddy.yml
curl -fsS -o .env $base/.env.example && chmod 600 .env
for k in SHIPBETA_SECRET_KEY SHIPBETA_ADMIN_TOKEN POSTGRES_PASSWORD; do
  sed -i "s/^$k=.*/$k=$(openssl rand -hex 32)/" .env
done
```

## 2. Set your address

Point your domain at the server, open ports 80 and 443, and change these lines in `.env`:

```sh
COMPOSE_FILE=compose.yml:compose.caddy.yml
SHIPBETA_DOMAIN=builds.example.com
```

Caddy gets a certificate and renews it for you. To use your own proxy or a tunnel instead, see [below](#your-own-proxy).

## 3. Start it

```sh
docker compose up -d --wait
```

Open your address and create the owner account. The setup code is this value:

```sh
grep SHIPBETA_ADMIN_TOKEN .env
```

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

Leave out the two lines from step 2, and send your proxy to port 8090. Then:

- Set `SHIPBETA_PUBLIC_URL` to the `https://` address people use.
- Set `SHIPBETA_CLIENT_IP_HEADER` to the header your proxy puts the visitor's address in: usually `X-Forwarded-For`, or `CF-Connecting-IP` for a Cloudflare Tunnel. Limits on password guesses then apply to each visitor.
- Allow large request bodies. In nginx, that's `client_max_body_size 20m;`, or more if you upload whole files with `curl`.
- Don't let people reach port 8090 directly, since they could then fake that header. Set `SHIPBETA_PORT=127.0.0.1:8090` if the proxy runs on the same server.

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
| An iPhone says "Unable to Install" | The build doesn't include that iPhone. See [device IDs](../README.md#iphone-device-ids) |

Next: [back up your server](backup.md) and [upload from CI](ci.md).
