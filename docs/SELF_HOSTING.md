# Run Kilroy Fleet on your own server

One person can run Kilroy on one small Linux server. Four containers do the work: a proxy that gets HTTPS certificates by itself, the Kilroy server, Postgres, and a short one that updates the database before the server starts. None of them runs as root.

CI runs the commands on this page against every change, apart from those marked as not tested.

## What you need

- A Linux server with 2 GB of memory, and [Docker](https://docs.docker.com/engine/install/) with Compose 2.24 or later. Processors of the types amd64 and arm64 work.
- Disk space for photos. A photo takes up to about 1 MB.
- A domain name, such as `kilroy.example.com`, that points to the server. Phones and NFC tags keep this name, so choose one that can stay.
- Ports 80 and 443 open to the internet, so that the proxy can get certificates.
- A second place for backups, which is not this server.

## Install

Look up the latest version on the [releases page](https://github.com/wielandtech-labs/kilroy-fleet/releases), and use it in place of `0.1.0`.

1. Get the files:

   <!-- test: install -->
   ```sh
   mkdir kilroy && cd kilroy
   curl -fsSLO https://raw.githubusercontent.com/wielandtech-labs/kilroy-fleet/v0.1.0/deploy/compose.yaml
   curl -fsSLO https://raw.githubusercontent.com/wielandtech-labs/kilroy-fleet/v0.1.0/deploy/backup.sh
   chmod +x backup.sh
   ```

2. Write your settings to the file `.env`, with your own domain. This makes up a password for the database and a master key for tags:

   <!-- test: install -->
   ```sh
   (umask 077 && cat > .env) <<EOF
   KILROY_VERSION=0.1.0
   KILROY_DOMAIN=kilroy.example.com
   POSTGRES_PASSWORD=$(openssl rand -hex 24)
   KILROY_TAG_KEYS=1:$(openssl rand -hex 32)
   EOF
   ```

   Now copy `.env` to a safe place. See [The master key for tags](#the-master-key-for-tags) for why.

3. Start everything:

   <!-- test: install -->
   ```sh
   docker compose up --detach --wait
   ```

4. Add your organization and its first admin. The command prints a link for choosing the password:

   <!-- test: install -->
   ```sh
   docker compose exec server kilroy admin create --org "Example Freight" --name "Dana Reyes" --email dana@example.com
   ```

5. Open the link, and sign in. To connect a phone, open **Connect phones** in the dashboard.

If something does not work, look at `docker compose ps --all` and `docker compose logs`.

### More settings

Every setting in the [README](../README.md#run-the-server) can go into `.env`, for example those for email. Then run `docker compose up --detach --wait` again. `compose.yaml` itself sets the address of the database, the public address, the proxy and the addresses to listen on. Leave that file as it is, because an upgrade replaces it.

- **Photos in an S3 bucket:** add the `KILROY_S3` settings and a line `KILROY_PHOTO_DIR=` with nothing after it.
- **Network conflict:** the proxy uses the private network `172.30.83.0/24`. If you use that already, set `KILROY_PROXY_SUBNET` to another one, and `KILROY_PROXY_IP` to a high address in it.
- **IPv6:** if Docker does not pass on the addresses of IPv6 visitors, they all count as one when wrong passwords are blocked. Remove the AAAA record of the domain if that happens.

### Check who built the image

GitHub signs each image when a release is built. With [cosign](https://docs.sigstore.dev/cosign/system_config/installation/):

<!-- not tested: needs a published release -->
```sh
cosign verify ghcr.io/wielandtech-labs/kilroy-fleet:0.1.0 \
  --certificate-identity https://github.com/wielandtech-labs/kilroy-fleet/.github/workflows/release.yml@refs/tags/v0.1.0 \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
```

## Back up

<!-- test: backup -->
```sh
./backup.sh
```

This saves one file in `backups/`, with the database and all photos as they were at that moment. The server keeps running. The script then deletes backups that are older than 14 days, or than `KEEP_DAYS` days.

- **Run it every day**, for example with `crontab -e` and the line `15 3 * * * /home/dana/kilroy/backup.sh`. Watch that it works: it ends with an error if there is no new backup.
- **Copy the file to another place.** A backup on the same server is lost with it.
- **Keep it private.** It holds inspection records, names, photos, password hashes and the secrets of webhooks and of the sign-in provider. It is not encrypted, so encrypt it before you give it to anyone, for example with `age` or `gpg`.
- **Try a restore** now and then, on another computer.
- The backup needs free space in the server's container for a compressed copy of the database.

A backup does **not** hold the file `.env`. Keep a copy of that apart from the backups, and make a new copy after each change.

A backup does not hold the master key for tags either, unless you ask for it:

<!-- test: backup-with-keys -->
```sh
./backup.sh --include-tag-keys
```

Whoever gets such a file can fake taps of your tags. This gets the key out of it again:

<!-- test: read-keys -->
```sh
tar -xOf backups/kilroy-2026-12-30T031500Z.tar tag-keys
```

If the backup says that a photo is lost, the photo folder or bucket no longer has it as it was saved. The rest of the backup is good, and the command ends with status 3.

## Restore

This also moves Kilroy to another server.

1. Install Docker on the new server, and make a folder with `compose.yaml`, `backup.sh`, your copy of `.env`, and the backup in `backups/`. If `.env` is lost, write a new one as in [Install](#install). The password for the database can be a new one, but the master key for tags cannot. The version must be that of the backup or a later one.

2. Start only Postgres, and fill it. Use the name of your backup:

   <!-- test: restore -->
   ```sh
   docker compose up --detach --wait postgres
   docker compose run --rm --no-deps -T server restore --file - < backups/kilroy-2026-12-30T031500Z.tar
   ```

3. Start everything:

   <!-- test: restore-start -->
   ```sh
   docker compose up --detach --wait
   ```

4. Point the domain to the new server.

A restore needs an empty database. If you started the server before it, delete the empty database and begin again with step 2. **This deletes everything that this server has**:

<!-- test: start-over -->
```sh
docker compose down --volumes
```

After a restore:

- Everyone signs in again, on phones too. Work that a phone has not sent yet stays there, and is sent once its driver has signed in.
- What reached the server after the backup is gone, such as inspections, repairs and changes to users. Phones do not send again what the old server had already accepted. If someone lost access after the backup, take it away again.
- Inspections that were lost this way count as missed, and the server may send alerts about them.
- The retention setting and the legal holds are those of the backup. What changed after it is lost, such as a new legal hold, a released one, or a longer period. **So the server removes no old records until an admin of each organization has confirmed both.** In the dashboard, open **Record retention**, and do this in order:
  1. Place every legal hold again that was placed after the backup.
  2. Check how long records are kept, and set it again if it was changed after the backup.
  3. Choose **Continue the removal**, look at how many records would go, and confirm. You cannot undo a removal.

  Until then, records only pile up. Legal holds that were released after the backup are in force again, so release them again if they are no longer needed.
- Webhooks can get events that they had before, with the same ID. Emails that were waiting at the time of the backup are not sent.

## Upgrade

Read the notes of the new release first. Then make a backup, get the new files, and change the version. The database is updated before the new server starts, and the server is away for about a minute:

<!-- test: upgrade -->
```sh
./backup.sh
curl -fsSLO https://raw.githubusercontent.com/wielandtech-labs/kilroy-fleet/v0.2.0/deploy/compose.yaml
curl -fsSLO https://raw.githubusercontent.com/wielandtech-labs/kilroy-fleet/v0.2.0/deploy/backup.sh
sed -i 's/^KILROY_VERSION=.*/KILROY_VERSION=0.2.0/' .env
docker compose up --detach --wait
```

An older version cannot use a database that a newer one has updated. To go back, restore the backup from before the upgrade with the files and the version that it was made with. What was recorded since is then lost.

`compose.yaml` stays with Postgres 18. A release that needs a newer major version will say how to move.

## The master key for tags

Secure NFC tags sign each tap. The server checks the signature with a key that it derives from the master key, `KILROY_TAG_KEYS` in `.env`. Printed QR codes and plain NFC tags do not need it.

- **If you lose the master key, nobody can get it back.** The server can then no longer check the taps of any tag that was written with it, and their verdicts stay `pending`. Every such tag must be written again with a new key, or replaced, at every vehicle. The records you already have stay as they are.
- **Backups do not include the master key** unless you ask for it with `--include-tag-keys`. So one stolen backup is not enough to fake taps, but the backup alone is not enough to run your tags either.
- **Keep two copies** apart from the server and from the backups, for example in a password manager and on paper in a safe.

This shows how many tags in use each version of the key belongs to:

<!-- test: count-keys -->
```sh
docker compose exec postgres psql --username kilroy --command \
  "SELECT key_version, count(*) FROM tags WHERE key_version IS NOT NULL AND status <> 'retired' GROUP BY key_version"
```

## Change keys and passwords

### The master key for tags

Change it if someone else may have it. A tag keeps the key that it was written with, so the old and the new key work side by side until every tag is done.

1. Add a key with the next version to `.env`, after the old one and a comma: `KILROY_TAG_KEYS=1:OLD_KEY,2:NEW_KEY`. `openssl rand -hex 32` makes one.
2. Copy `.env` to your safe places again, and run `docker compose up --detach --wait`.
3. Write each tag again with version 2, or replace it. `tagctl`, which writes tags, is [not finished yet](https://github.com/wielandtech-labs/kilroy-fleet/issues/23).
4. Once the command above no longer lists version 1, remove the old key from `.env`. Keep a copy of it for as long as phones may still send older scans, and to judge old scans again with `kilroy verdicts recompute`.

Until a tag is written again, someone with the old key can still fake its taps. Never change the key of a version that is in use, and never use a version twice.

### The password of the database

Choose a new one, with only letters and digits because it becomes part of an address. The first command asks for it:

<!-- not tested: asks for the password -->
```sh
docker compose exec postgres psql --username kilroy --command '\password kilroy'
```

Then change `POSTGRES_PASSWORD` in `.env`, and run `docker compose up --detach --wait`.

### Other secrets

- **Mail server and S3 bucket:** change the setting in `.env`, and run `docker compose up --detach --wait`.
- **Sign-in provider:** change its secret in the dashboard, under **Sign-in**.
- **Webhooks:** each has its own secret. Add a webhook with the same address, and delete the old one.

## Watch the server

The server has metrics for [Prometheus](https://prometheus.io) at `http://127.0.0.1:9464/metrics`, only for programs on the server itself:

<!-- test: metrics -->
```sh
curl -fsS http://127.0.0.1:9464/metrics
```

They say nothing about single people or vehicles. Do not open the port to the internet all the same.

| Metric | Meaning |
| --- | --- |
| `kilroy_database_up` | 0 if the server cannot read the database |
| `kilroy_jobs{queue,state}` | Background jobs that are not finished. `retryable` ones failed and are tried again, `discarded` ones failed for good. The queue `webhooks` waits for other people's servers |
| `kilroy_jobs_oldest_available_seconds{queue}` | How long the oldest job that is ready has waited. There is no value if none waits |
| `kilroy_job_runs_total{kind,result}` | Finished runs, `ok` or `failed` |
| `kilroy_job_last_success_timestamp_seconds{kind}` | When this kind of job last worked |
| `kilroy_sync_requests_total{operation,code}` | Answers to phones that send an `inspection`, `photo` or `review`, or get the `fleet`, by HTTP status. `5xx` is a fault of the server. `401` is normal, because phones then renew their sign-in |
| `kilroy_expected_inspections_overdue` | Expected inspections that should be marked as missed by now. The job runs every minute, so this is near 0 |
| `kilroy_phone_reports_held{state}` | Signed inspections and reviews that phones said they still hold: `waiting`, or `refused` by the server. The page "Phones" shows which |
| `kilroy_phone_reports_held_oldest_seconds` | How long ago the oldest of them was signed, or 0 if phones hold none |
| `kilroy_crash_reports_last_day{source}` | Crashes of the `app` and the `dashboard` that were reported in the last 24 hours. The page "Crash reports" shows them |
| `kilroy_build_info{version}` | The version that runs |

The job `missed_inspections` marks missed inspections each minute, and `expected_inspections` plans the coming days once a day. These alerts cover what matters most:

```yaml
groups:
  - name: kilroy
    rules:
      - alert: KilroyDown
        expr: up{job="kilroy"} == 0 or kilroy_database_up == 0
        for: 5m
      - alert: KilroySyncErrors
        expr: sum by (operation) (increase(kilroy_sync_requests_total{code=~"5.."}[15m])) > 0
      - alert: KilroyQueueStuck
        expr: kilroy_jobs_oldest_available_seconds > 600
      - alert: KilroyMissedInspectionsNotChecked
        expr: time() - kilroy_job_last_success_timestamp_seconds{kind="missed_inspections"} > 600
      - alert: KilroyInspectionsNotPlanned
        expr: time() - kilroy_job_last_success_timestamp_seconds{kind="expected_inspections"} > 2 * 86400
```

If several servers share one database, take the `max` of the last two over all of them.

## Use your own proxy

The image `ghcr.io/wielandtech-labs/kilroy-fleet` also runs without `compose.yaml`. Give it the settings in the README, let your proxy add `X-Forwarded-For`, and set `KILROY_TRUSTED_PROXIES` to the proxy's address. The proxy must accept uploads of 10 MB. Let it pass on the server's security headers, such as `Content-Security-Policy`, unchanged. One of them, `Strict-Transport-Security`, makes browsers open this address only over HTTPS for a year. Run `kilroy migrate` before each new version starts.
