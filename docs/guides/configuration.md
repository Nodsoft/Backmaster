# Configuration reference

This guide covers shared instance configuration. Component-specific behavior is
documented with the installed component: see the
[PostgreSQL driver](../drivers/postgresql.md) and
[rclone](../exporters/rclone.md) or [AzCopy](../exporters/azcopy.md) exporter.

An instance joins one driver to one exporter. Its name is the filename below
`/etc/backmaster/instances.d` without `.env` and must contain lowercase letters,
digits, and hyphens.

The Bash core sources instance files. The [Go core](go-migration.md) reads literal assignments. Shell plugins continue to source their own policy and credential files. Use simple
`KEY=value` assignments, quote values containing spaces, and do not place
untrusted content in them. Credential file loading, permissions, and rotation
are covered in [Secrets and credentials](secrets.md).

## Instance file

### Go restore policies

Use `backmaster-go restore INSTANCE (NAME | --latest | --local DIR) [OPTIONS] [-- DRIVER_OPTIONS...]`.
CLI choices override the source instance file. Driver flags override the
target driver's policy file. Keep credentials in protected files.

| Instance key | CLI | Default and choices |
| --- | --- | --- |
| `RESTORE_SOURCE` | `--remote`, `--local DIR` | `remote` or absolute local directory |
| `RESTORE_SELECTION` | `NAME`, `--latest` | `named` requires a name, `latest` selects newest |
| `RESTORE_TARGET` | `--target INSTANCE` | Same instance or a different instance with the same driver |
| `RESTORE_TARGET_CONFIG` | `--target-config FILE` | Absolute replacement driver file instead of a named target |
| `RESTORE_LOCK_MODE` | `--lock-mode MODE`, `--offline` | `consul` or local-only `offline` |
| `RESTORE_CONFLICT_POLICY` | `--conflict POLICY`, `--overwrite` | `reject` or `replace` |
| `RESTORE_KEEP_STAGE` | `--keep-stage`, `--no-keep-stage` | `failure`, `always`, `never` |
| `RESTORE_DRY_RUN` | `--dry-run` | `false` or `true` |

The default conflict policy is `reject`. You can preview a configured
`replace` policy with `--dry-run`. Applying it always requires an explicit
`--overwrite` or `--conflict replace` on the command line.

An explicit name or `--latest` selects remote storage. A local directory
must contain the manifest and original files or archive. Include both
instance and driver identity in legacy manifests. Do not edit the manifest
to bypass a mismatch. A backup can originate from a different node.

The source exporter supplies remote data. A named target supplies its own
driver, credentials and staging directory. A replacement policy file runs
under the source instance lock and omits the original driver secret file.
Both instances must use matching Consul connection settings. The command
locks distinct keys in sorted order. A target file needs ACL permission for
`service/backmaster/restore-config/` keys. Use the same absolute file path
on all nodes. Offline mode locks the target state and any target file locally.
Keep configuration files unchanged throughout restore. Stop all competing
writers and timers across the fleet before using this mode.

### Example instance

Example: `/etc/backmaster/instances.d/production-postgres.env`

```bash
INSTANCE_NAME=production-postgres
DRIVER=postgres
EXPORTER=rclone
NODE_NAME=axon

DRIVER_CONFIG=/etc/backmaster/drivers/postgres/production-postgres.env
EXPORTER_CONFIG=/etc/backmaster/exporters/rclone/production-postgres.env
EXPORTER_SECRET_FILE=/etc/backmaster/secrets/production-postgres-exporter.env

STAGING_ROOT=/var/lib/backmaster
BACKUP_ARCHIVE_FORMAT=files
# BACKUP_ARCHIVE_COMPRESSION_LEVEL=6
MAX_AGE_SECONDS=82800
CONSUL_LOCK_KEY=service/backmaster/production-postgres
CONSUL_LOCK_TIMEOUT=30s

BACKUP_NAME_MODE=daily-time
BACKUP_NAME_SUFFIX_MODE=custom
BACKUP_NAME_SUFFIX_VALUE=axon
```

<!-- markdownlint-disable MD013 -->
| Setting | Required | Meaning |
| --- | --- | --- |
| `INSTANCE_NAME` | yes | Must exactly match the requested instance filename |
| `DRIVER` | yes | Installed driver directory name |
| `EXPORTER` | yes | Installed exporter directory name |
| `NODE_NAME` | yes | Node identity used in logs and manifests |
| `DRIVER_CONFIG` | by driver | Driver policy file |
| `DRIVER_SECRET_FILE` | no | Optional driver credential file |
| `EXPORTER_CONFIG` | by exporter | Exporter policy file |
| `EXPORTER_SECRET_FILE` | no | Optional exporter credential file |
| `STAGING_ROOT` | no | Stage parent; default `/var/lib/backmaster` |
| `BACKUP_ARCHIVE_FORMAT` | no | Remote artifact layout; `files` (default), `zip`, `tar.gz`, `tar.xz`, or `tar.zst` |
| `BACKUP_ARCHIVE_COMPRESSION_LEVEL` | no | Compression effort; format-specific default and range below |
| `MAX_AGE_SECONDS` | no | Freshness gate for `run`; default `82800` (23 h) |
| `CONSUL_LOCK_KEY` | no | Shared lock; default `service/backmaster/INSTANCE` |
| `CONSUL_LOCK_TIMEOUT` | no | Lock wait; default `30s` |
<!-- markdownlint-enable MD013 -->

Use the same `INSTANCE_NAME`, `CONSUL_LOCK_KEY`, exporter destination, and
`MAX_AGE_SECONDS` on all fallback-capable nodes. Give each node a distinct
`NODE_NAME`. `NODE_NAME` is metadata; it is independent from a name suffix.

## Archive and compression policy

The default `BACKUP_ARCHIVE_FORMAT=files` publishes the driver payload as
individual objects. Archive modes first checksum the complete driver payload,
then place `payload/` and `checksums.sha256` into one downloadable archive. The
exporter publishes that archive and uploads `manifest.json` separately and
last, preserving the remote commit-marker guarantee.

<!-- markdownlint-disable MD013 -->
| Format | Output | Level range | Default | Trade-off |
| --- | --- | ---: | ---: | --- |
| `files` | Individual payload objects | fixed `0` | `0` | Selective downloads; no extra archive pass |
| `zip` | `backup.zip` | `0`–`9` | `6` | Widely supported and easy to browse |
| `tar.gz` | `backup.tar.gz` | `1`–`9` | `6` | Broad Unix compatibility and moderate CPU use |
| `tar.xz` | `backup.tar.xz` | `0`–`9` | `6` | Smaller output at higher CPU and memory cost |
| `tar.zst` | `backup.tar.zst` | `1`–`19` | `3` | Fast compression/decompression with strong ratios |
<!-- markdownlint-enable MD013 -->

Higher levels generally reduce transfer and storage size at the cost of more
CPU, memory, and staging time. Compression gains depend on driver output:
PostgreSQL custom dumps and compressed physical tar files may already be highly
compressed. Archive creation temporarily requires space for both the payload
and completed archive. The manifest records the selected format, filename,
compression level, and archive SHA-256 so restore tooling does not need to
infer them from policy files.

## Naming

| Setting | Values | Default |
| --- | --- | --- |
| `BACKUP_NAME_MODE` | `daily`, `daily-serial`, `daily-time` | `daily-time` |
| `BACKUP_NAME_SUFFIX_MODE` | `none`, `hostname`, `custom` | `hostname` |
| `BACKUP_NAME_SUFFIX_VALUE` | Safe custom name | required for `custom` |

`daily` permits only one committed name per day and suffix. Use it when one
backup per node per day is guaranteed. `daily-serial` queries the shared remote
catalogue and chooses the next serial while the distributed lock is held.
`daily-time` is the safest general-purpose choice.

All dates and times are UTC. Hostname suffixes use `hostname --short`.

## PostgreSQL driver file

Example: `/etc/backmaster/drivers/postgres/production-postgres.env`

```bash
PGHOST=/var/run/postgresql
PGPORT=5431
PGUSER=postgres
PG_BACKUP_MODE=physical
PGDATABASE=postgres
PG_COMPRESSION=client-gzip:level=6
PG_CHECKPOINT=fast
PG_LOGICAL_FORMAT=custom
PG_LOGICAL_FILE_NAMING=sha256
PG_LOGICAL_COMPRESSION=6
PG_LOGICAL_GLOBALS_GZIP_LEVEL=6
# PG_DATABASE_INCLUDE=$'app\nmatrix'
# PG_DATABASE_EXCLUDE=$'scratch\ntest'
```

Logical mode discovers every connectable, non-template database. If an include
list is present, every named database must exist; a typo fails the backup rather
than silently creating an incomplete set. Exclusions are applied after includes
and therefore take precedence. If the filters select no databases, the backup
fails. Database names are passed directly to PostgreSQL tools, while dump
filenames use the configured SHA-256 or plain naming policy. Plain names and
plain SQL output make individual database downloads directly recognizable;
SHA-256/custom remain the compatibility defaults.

Use ANSI-C quoting for multiple exact names in the shell environment file:

```bash
PG_DATABASE_INCLUDE=$'backmaster\nmatrix\nsynapse'
PG_DATABASE_EXCLUDE=$'scratch\ntest'
```

No storage credentials belong in the driver file. The
[PostgreSQL driver reference](../drivers/postgresql.md#configuration-reference)
is the canonical list of every driver setting, PostgreSQL/libpq pass-through
variable, default, validation rule, and mode-specific dependency.

## Rclone exporter file

Example: `/etc/backmaster/exporters/rclone/production-postgres.env`

```bash
RCLONE_DESTINATION=azure:backups/production-postgresql
RETENTION_DAYS=14
MINIMUM_REDUNDANCY=2
HEALTHCHECK_MAX_AGE_SECONDS=129600
WAL_RETENTION_DAYS=15
```

Backup retention removes an item only when it is both older than
`RETENTION_DAYS` and outside the newest `MINIMUM_REDUNDANCY` items. Choose WAL
retention long enough to cover every retained physical backup you may restore.
Logical instances do not produce WAL objects.

`MINIMUM_REDUNDANCY` counts committed Backmaster backups in this destination;
it does not configure storage replicas. Set it to `0` to remove the count guard.
Set `RETENTION_DAYS=unlimited` and/or `WAL_RETENTION_DAYS=unlimited` to disable
the corresponding cleanup. The alias `none` is also accepted. Numeric `0`
means a zero-day threshold, not unlimited.

Do not point unrelated instances at the same destination root. Backmaster owns
the `basebackups/` and `objects/` namespaces below it.

## Rclone secrets

For an environment-defined Azure remote named `azure`:

```bash
RCLONE_CONFIG_AZURE_TYPE=azureblob
RCLONE_CONFIG_AZURE_ACCOUNT=REPLACE_ME
RCLONE_CONFIG_AZURE_KEY=REPLACE_ME
```

Where supported, prefer managed identity:

```bash
RCLONE_CONFIG_AZURE_TYPE=azureblob
RCLONE_CONFIG_AZURE_ACCOUNT=REPLACE_ME
RCLONE_CONFIG_AZURE_USE_MSI=true
```

Protect the file for the service identity:

```bash
sudo chown root:postgres \
  /etc/backmaster/secrets/production-postgres-exporter.env
sudo chmod 0640 \
  /etc/backmaster/secrets/production-postgres-exporter.env
```

Never commit secret files. Verify that the chosen rclone authentication method
can list, read, write, and delete within only the intended destination. The
[rclone exporter reference](../exporters/rclone.md#configuration) is the
canonical setting list and also documents other backends, commands, remote
layout, and retention behavior.

## AzCopy exporter

Select `EXPORTER=azcopy`, point `EXPORTER_CONFIG` at an AzCopy policy file, and
use an HTTPS Blob container URL with an optional instance-specific prefix:

```bash
AZCOPY_DESTINATION=https://example.blob.core.windows.net/backups/production-postgresql
RETENTION_DAYS=14
MINIMUM_REDUNDANCY=2
HEALTHCHECK_MAX_AGE_SECONDS=129600
WAL_RETENTION_DAYS=15
```

Keep `AZCOPY_AUTO_LOGIN_TYPE` and service-principal or SAS values in the
protected exporter secret file. Prefer `AZCOPY_AUTO_LOGIN_TYPE=MSI` on Azure
hosts. The [AzCopy exporter reference](../exporters/azcopy.md) documents all
supported settings, authentication patterns, catalogue behavior, commands,
and retention.

## Remote layout

```text
EXPORTER_DESTINATION/
├── basebackups/
│   └── BACKUP_NAME/
│       ├── payload/ + checksums.sha256 (files layout), or backup.ARCHIVE
│       └── manifest.json
└── objects/
    └── wal/
```

`manifest.json` is uploaded last. Its presence defines a completed backup;
payload left without a manifest is incomplete and ignored by the catalogue.
For archive layouts, the archive contains both `payload/` and
`checksums.sha256`; the manifest remains outside it as the commit marker.
Physical payloads contain `pg_basebackup` tar archives. Logical payloads contain
`globals.sql.gz`, `databases.json`, and configurable custom (`.dump`) or plain
SQL (`.sql`) dumps under `databases/`. Filenames can be SHA-256 hashes or plain
database names; see the [PostgreSQL driver reference](../drivers/postgresql.md).
