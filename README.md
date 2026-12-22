# Backmaster

Backmaster is a modular, fleet-oriented backup and restore orchestrator. A **driver** creates
and restores the local payload, an **exporter** publishes and retrieves it, and the core coordinates
naming, staging, distributed locking, fallback, retention, and health checks.

PostgreSQL is the first bundled driver. Exporters are available for Microsoft's
AzCopy and for rclone; adding MongoDB, mail, or a new storage service does not
require changing the core.

## Start here

| If you want to… | Read |
| --- | --- |
| Install Backmaster | [Installation](docs/guides/installation.md) |
| Configure an instance | [Configuration reference](docs/guides/configuration.md) |
| Protect and rotate credentials | [Secrets and credentials](docs/guides/secrets.md) |
| Set up systemd services and schedules | [systemd units and timers](docs/guides/systemd.md) |
| Back up PostgreSQL/Patroni | [PostgreSQL driver](docs/drivers/postgresql.md) |
| Configure Azure Blob or another destination | [rclone exporter](docs/exporters/rclone.md) |
| Use Microsoft's Azure-native transfer tool | [AzCopy exporter](docs/exporters/azcopy.md) |
| Schedule, monitor, and maintain backups | [Operations guide](docs/guides/operations.md) |
| Restore PostgreSQL or perform PITR | [PostgreSQL restore runbook](docs/guides/postgres-restore.md) |
| Diagnose a failure | [Troubleshooting](docs/guides/troubleshooting.md) |
| Write a driver | [Driver contract](docs/drivers/index.md) |
| Write an exporter | [Exporter contract](docs/exporters/index.md) |

## Go core and tests

The migration package includes a Go canary alongside the default Bash CLI.
Read the [operational migration and rollback guide](docs/guides/go-migration.md)
and [executable protocol v1](protocol/v1/README.md) before enabling a canary.

On Linux, use Go 1.26+, GNU Make, Bash, jq, coreutils, zip, unzip, tar,
gzip, xz and zstd. Run `make test` to build `dist/backmaster-go` and
exercise unit tests and both implementations of the executable contract.

| Command | Checks |
| --- | --- |
| `make lint test-unit` | gofmt, vet, ShellCheck and Go tests |
| `make coverage` | 85% overall and 90% for each of configuration, policy, manifests and orchestration |
| `make test-contract` | Bash and Go argument, environment, CLI, staging, naming and archive compatibility |
| `make test-integration` | Real Consul lock contention, driver and exporter boundaries |
| `make test-recovery` | Interrupted writes and retries in both directions, including AzCopy catalogue failure |
| `make test-e2e` | PostgreSQL logical restore after an interrupted Go publication resumed by Bash |
| `make test-packaging` | Native Debian package layout and executable checks, optionally with `CORE_DEFAULT=go` |
| `make test-fuzz FUZZTIME=30s` | Config, CLI, manifest and numeric response fuzz targets |
| `make test-full` | Full local qualification, including physical recovery and both core directions |

For real backups and restores, see [E2E prerequisites and Compose instructions](tests/e2e/README.md).
The full local suite additionally needs ShellCheck, a C compiler for race detection and Debian packaging tools.
Set `CORE` and `OTHER` to absolute binary paths to choose the E2E producer
and recovery core. Keep a test reproducing each regression with its fix.

CI runs the pull request suites, race detection and native or emulated CLI tests
for amd64, arm64 and armhf. Scheduled and release qualification adds live storage
and the longer restore matrix. Missing required credentials fail that job.
Only select the repository variable `BACKMASTER_CORE_DEFAULT=go` after the
documented promotion gates have passed.

## Five-minute overview

Install the complete bundled flow after configuring the Nodsoft APT repository:

```bash
sudo apt update
sudo apt install backmaster
```

The `backmaster` metapackage installs:

| Package | Purpose |
| --- | --- |
| `backmaster-core` | CLI, lifecycle, staging, and systemd units |
| `backmaster-driver-postgres` | Physical/WAL and logical PostgreSQL backups |
| `backmaster-exporter-rclone` | Azure Blob and other rclone destinations |
| `backmaster` | Convenience metapackage for all three components |

Azure-only deployments may install `backmaster-exporter-azcopy` instead of the
rclone package. The `backmaster` metapackage retains rclone as its default
exporter for backward-compatible upgrades.

Create three configuration files for an instance named `production-postgres`:

```text
/etc/backmaster/instances.d/production-postgres.env
/etc/backmaster/drivers/postgres/production-postgres.env
/etc/backmaster/exporters/rclone/production-postgres.env
```

Put storage credentials in a separate file:

```text
/etc/backmaster/secrets/production-postgres-exporter.env
```

See [Secrets and credentials](docs/guides/secrets.md) for file precedence,
ownership, permissions, managed identities, validation, and rotation.

Then validate both ends and make an intentional first backup:

```bash
sudo -u postgres backmaster connectivity production-postgres
sudo systemctl start backmaster@production-postgres.service
sudo -u postgres backmaster health production-postgres
```

Run backups through systemd so `StateDirectory=` creates the instance staging
directory for the unit's effective user. See [Operations](docs/guides/operations.md#direct-cli-runs)
before invoking `backmaster run` directly.

Do not enable an unattended timer until those commands succeed and an isolated
restore drill has passed.

## Restore a backup

Use the Go executable with matching plugin packages. First preview the selected
backup and target as the service account. Only restore trusted backups.

```bash
backmaster-go restore production-postgres --latest --dry-run
backmaster-go restore production-postgres 2026-12-20-001-axon --target recovery-postgres
backmaster-go restore production-postgres --local /mnt/recovery/copy --offline --dry-run
```

The core retrieves the committed backup, verifies the manifest, archive and
payload, then asks the driver to plan, apply and check recovery. Existing data
is protected by default. See the [PostgreSQL restore runbook](docs/guides/postgres-restore.md)
before using `--overwrite`. The Bash executable continues to support backup
and WAL operations. It cannot run the new restore command.

## How a backup moves

```mermaid
flowchart TD
    A["Core acquires Consul lock"] --> B["Driver creates local payload"]
    B --> C["Core seals ready stage"]
    C --> D["Exporter publishes payload"]
    D --> E["Manifest commits backup"]
    E --> F["Core cleans local stage"]
```

The driver can only write to `payload/`. The core adds checksums and a JSON
manifest and can optionally bundle the checksummed payload as ZIP, gzip, xz, or
Zstandard, then atomically promotes the stage to `*.ready`. The exporter uploads
the manifest last, making it the remote commit marker. If export fails, the
ready stage stays local and is resumed before any new backup is created.

By default, stages live below `/var/lib/backmaster/INSTANCE`; Backmaster has no
dependency on `/mnt/data`.

## Fleet fallback

Install the same instance on every node capable of producing it. Give all nodes
the same `INSTANCE_NAME`, destination, freshness threshold, and Consul lock key,
but a distinct `NODE_NAME`.

A preferred node runs first. A fallback node runs later and consults the shared
remote catalogue. If a fresh completed backup already exists, it exits without
creating another one. If not, it acquires the same Consul lock and proceeds.
The included Axon/Myelin examples schedule attempts at 02:15 and 03:15 UTC.

## Backup names

All names use UTC:

| `BACKUP_NAME_MODE` | Example |
| --- | --- |
| `daily` | `2026-08-02` |
| `daily-serial` | `2026-08-02-001` |
| `daily-time` | `2026-08-02T151423Z` |

`BACKUP_NAME_SUFFIX_MODE` accepts `none`, `hostname`, or `custom`. With a custom
suffix of `axon`, a serial name becomes `2026-08-02-001-axon`. Serial allocation
comes from the shared exporter catalogue while the Consul lock is held.

## CLI

```text
backmaster run INSTANCE [--force]
backmaster health INSTANCE
backmaster connectivity INSTANCE
backmaster driver INSTANCE VERB [ARG...]
backmaster exporter INSTANCE VERB [ARG...]
backmaster --version
```

`run` skips creation when the exporter reports a fresh completed backup.
`--force` bypasses only that freshness decision; it does not bypass locking,
staging safety, or retention.

## Safety model

- Credentials stay outside instance, driver, and exporter policy files.
- A remote backup is complete only when its `manifest.json` exists.
- Local staging is deleted only after successful publication.
- Retention protects a configured minimum count of newest completed backups;
  both base-backup and WAL cleanup can be set to `unlimited`.
- PostgreSQL physical mode supports WAL/PITR; logical mode supports per-database
  selection.
- Backups are not proven until restore drills are automated and monitored.
