# Backmaster executable protocol v1

The Bash implementation defines v1. The contract applies to any executable,
including third-party plugins. Run `bash tests/contract/run.bash` with
`BACKMASTER_BIN` set to the absolute path of the core under test. With no
override, the suite exercises the Bash reference.

## Discovery and environment

Given `INSTANCE`, load `/etc/backmaster/instances.d/INSTANCE.env`. Both selected
plugins must be executable, including during direct pass-through. The defaults
are `/usr/lib/backmaster/drivers/DRIVER/driver` and
`/usr/lib/backmaster/exporters/EXPORTER/exporter`. The process environment may
override these roots via `BACKMASTER_CONFIG_ROOT` and `BACKMASTER_INSTALL_ROOT`.

The core passes each argument separately, inherits the working directory and
runs the executable directly. No shell command string or file extension is
part of v1. Installation paths and payload paths must be usable by the service
identity. Plugins receive the instance assignments including the following.

| Variable | Contract |
| --- | --- |
| `INSTANCE_NAME`, `NODE_NAME`, `DRIVER`, `EXPORTER` | Validated instance identity and plugin selections |
| `DRIVER_EXEC`, `EXPORTER_EXEC` | Resolved executables, including direct exporter calls for WAL |
| `DRIVER_CONFIG`, `EXPORTER_CONFIG` | Plugin policy file paths, when configured |
| `DRIVER_SECRET_FILE`, `EXPORTER_SECRET_FILE` | Optional secret file paths |
| `STAGING_ROOT`, `BACKMASTER_STATE_DIRECTORY` | Stage root and instance state directory |
| `BACKUP_NAME` | Assigned for preparation, publication and retention, restored from the sealed manifest on retry |
| `MAX_AGE_SECONDS`, `CONSUL_LOCK_KEY`, `CONSUL_LOCK_TIMEOUT` | Resolved instance policy |
| `BACKUP_NAME_MODE`, `BACKUP_NAME_SUFFIX_MODE`, `BACKUP_NAME_SUFFIX_VALUE` | Resolved naming settings, suffix value when present |
| `BACKUP_ARCHIVE_FORMAT`, `BACKUP_ARCHIVE_COMPRESSION_LEVEL` | Resolved layout and compression level |

The [configuration reference](../../docs/guides/configuration.md) defines the
defaults and ranges. Plugins load their policy file followed by the secret file.
Instance files for both cores must use literal `KEY=value` assignments,
single or double quotes, escapes, comments and blank lines. Bash also accepts
executable syntax. Go rejects it. A plugin cannot rely on general ambient
service variables being forwarded. Use plugin-owned files for such settings.

## Commands, streams and exits

| Executable | Arguments | Required behavior |
| --- | --- | --- |
| Driver | `prepare PAYLOAD_DIR` | Produce a self-contained backup in the supplied empty directory. Write only there except documented transient work. The core sends preparation output to stderr. |
| Either | `connectivitycheck` | Validate tools and source or destination access. |
| Either | `healthcheck` | Check source readiness or destination freshness. |
| Exporter | `latest-epoch` | Print one unsigned base-10 epoch on stdout. Exit 3 for an empty catalogue. |
| Exporter | `next-serial DATE` | Accept a UTC YYYY-MM-DD day. Print one positive base-10 integer without leading zeros. |
| Exporter | `publish STAGE_DIR` | Upload payload or archive before the per-backup manifest. Succeed only after all required objects are durable. |
| Exporter | `retain` | Apply exporter retention after publication and local cleanup. |
| Exporter, optional | `put-file SOURCE KEY`, `get-file KEY DESTINATION` | Transfer continuous-recovery objects using relative keys under `objects/`. |

Exit 0 means success. Query stdout carries only the specified answer, with an
optional trailing line terminator. Diagnostics go to stderr. Except for
`latest-epoch` exit 3, nonzero exits indicate failure. Bundled plugins use 64
for invalid argument counts on verbs where enforced. Health may return 2.
The core invokes the driver first for health and connectivity, stopping if it
fails. Error text is for operators and is never a machine-readable protocol.

Direct `driver INSTANCE VERB [ARG...]` and `exporter INSTANCE VERB [ARG...]`
calls pass through arbitrary verbs, empty arguments, streams and exit codes.
Examples include PostgreSQL `wal-archive PATH`, `wal-restore NAME DESTINATION`
and AzCopy `catalogue-import NAME`. They do not acquire a backup lock.

The outer run delegates to `consul lock` with child error reporting, shell
expansion disabled, the configured timeout, lock name
`backmaster-INSTANCE-NODE` and configured key. Consul may map a failing
child to exit 2. A lost lock or signal is a failure, never permission to
commit or discard the pending stage. Plugins should respond to TERM and INT
and stop their subprocesses. Bash pass-through replaces the core process.
The Go runner also bounds shutdown of supervised process groups.

## Optional restore extension (Go)

| Executable | Invocation | Contract |
| --- | --- | --- |
| Exporter | `latest-backup` | Print one decimal epoch, a tab, the name and an optional newline. Exit 3 on an empty catalogue. |
| Exporter | `fetch NAME STAGE_DIR` | Retrieve the committed stage into the supplied empty directory, preserving relative paths. |
| Driver | `restore-plan PAYLOAD_DIR [ARGS...]` | Validate the proposed operation and describe its effects. Never mutate the target. |
| Driver | `restore PAYLOAD_DIR [ARGS...]` | Apply the verified payload according to the resolved policies. |
| Driver | `restore-check PAYLOAD_DIR [ARGS...]` | Validate the result and finish cleanup. |

These are separate supervised processes. Unknown verbs must fail. The core
stops on the first failure and stops after planning on a dry run. Arguments
after the CLI separator are passed to each driver phase unchanged. Treat the
payload as read-only. Write private inter-phase data in `RESTORE_WORKSPACE`.
The driver receives `RESTORE_MANIFEST` (absolute file path), `BACKUP_NAME`,
`RESTORE_SOURCE_INSTANCE`, target `INSTANCE_NAME`, `RESTORE_DRY_RUN` (true or
false) and `RESTORE_CONFLICT_POLICY` (reject or replace). Never take replacement
permission from a backup. Route diagnostics through stderr without secrets.

The exporter runs under the source identity. The selected name and epoch must
match the retrieved manifest. A local restore bypasses the exporter. Both
paths require matching source instance and driver, regardless of producer node.
The core never invokes publish, retain or a backup retry during recovery.

## Storage and recovery

The core creates a private hidden partial directory below the instance state
directory. After preparation, it writes SHA-256 checksums of regular files
using relative `payload/` paths. It seals a schema 2 manifest and promotes the
directory to `BACKUP_NAME.ready` on the same filesystem.

- Files stages contain `payload/`, `checksums.sha256` and `manifest.json`.
- Archive stages contain `backup.zip`, `backup.tar.gz`, `backup.tar.xz` or
  `backup.tar.zst` plus `manifest.json`. The archive contains the payload
  and checksums. The manifest artifact identifies its format, file,
  compression level and SHA-256 digest.
- The manifest includes `schema`, `backup_name`, `instance`, `driver`,
  `node`, `created_epoch` and `artifact.layout`. A missing artifact means a
  legacy files stage. Fixtures normalize dynamic names and timestamps.

Only a committed `basebackups/BACKUP_NAME/manifest.json` makes a remote backup
complete. AzCopy also writes an online `catalogue/EPOCH/BACKUP_NAME.json`
record after that marker. If this last operation fails, the local ready
stage must remain available for retry. A successful publish permits cleanup.
Retention failure leaves the backup committed.

The next locked run prioritizes a pending ready stage even with `--force`.
That flag only bypasses the remote freshness check. Never prepare a second
payload during a retry. Abandoned partial directories are for investigation.
The packaged cores reject empty payload trees, unexpected top-level files
and damaged pending stages. The bundled exporters compare a committed
manifest and the files layout's checksum list before acknowledging a retry.
They never replace a different backup sharing the same name.
Use `bash tests/recovery/run.bash` with `BACKMASTER_BIN` and `OTHER_BIN` to
exercise upgrade or rollback across implementations.
