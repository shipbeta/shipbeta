# Back up, restore and upgrade

Run these in the folder with your `compose.yml` and `.env`. If Docker needs `sudo` on your server, run `sudo -s` there first.

## Back up

You need three things:

```sh
# 1. The database
docker compose exec -T db pg_dump -U shipbeta -Fc shipbeta > shipbeta.dump

# 2. The files, unless they're in a bucket
docker run --rm --volumes-from "$(docker compose ps -q app)" alpine tar -C /data -cf - . > files.tar

# 3. Your settings, which contain secrets
cp .env shipbeta.env
```

Keep them somewhere else, and keep `.env` private. Without the same `SHIPBETA_SECRET_KEY`, people have to sign in to links again and emailed links stop working, but nothing is lost.

## Restore

On a new server, put `compose.yml` and your saved `.env` in a folder, then:

```sh
docker compose up -d --wait db
docker compose exec -T db pg_restore -U shipbeta -d shipbeta --clean --if-exists < shipbeta.dump
docker compose create app
docker run --rm -i --volumes-from "$(docker compose ps -aq app)" alpine sh -c 'tar -C /data -xf - && chown -R 65532:65532 /data' < files.tar
docker compose up -d --wait
```

Try this once before you need it.

## Upgrade

1. Read the [release notes](https://github.com/shipbeta/shipbeta/releases).
2. Back up the database.
3. Set `SHIPBETA_VERSION` in `.env` to the new version, then:

```sh
docker compose pull
docker compose up -d --wait
```

ShipBeta updates its database by itself when it starts. To go back, set the old version again and restore the backup, because an older version may not understand the newer database.

## Upgrade Postgres

`compose.yml` uses Postgres 18. Moving to a new major version later needs a backup and restore: back up, change the image version, remove the `db` volume, and follow the restore steps.
