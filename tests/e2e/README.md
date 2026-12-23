# Backup and restore qualification

Use a non-root Linux account with Bash, Consul, jq, rclone, PostgreSQL 15+
server and client binaries including pg_config, and the archive utilities
zip, unzip, gzip, xz, zstd and tar. Run from the repository root.

```bash
bash tests/e2e/run.bash
BACKMASTER_BIN="$PWD/bin/backmaster" OTHER_BIN="$PWD/dist/backmaster-go" \
    E2E_FULL=1 bash tests/e2e/run.bash
```

Run `make build` first. The drill uses the Go restore command and native
PostgreSQL helper for both producers. Set `RESTORE_BIN` to test an installed
Go command. The smoke drill uses a real isolated Consul dev agent, private PostgreSQL
Unix sockets, a disposable source cluster, the PostgreSQL driver and rclone's
local backend. It verifies connectivity, backup, exporter health, fallback
skipping and a logical restore to a fresh cluster. The restore re-creates
roles, checks selected databases and validates row values, ownership, database
settings and permissions. It verifies dry-run and overwrite behavior, rollback
data, relocated tablespaces, unrelated data, role drift and offline recovery.

- `BACKMASTER_BIN` selects the core. Bash is the default.
- `E2E_INSTALL_ROOT` selects the root containing installed drivers and
  exporters. The source checkout is the default.
- `OTHER_BIN` causes the initial rclone run to fail during the final
  manifest copy. The drill changes the source data, resumes using the
  second binary and checks that the original backup is restored.
- `E2E_FULL=1` adds all four archive layouts, plain SQL, physical backup,
  WAL transport and PostgreSQL point-in-time recovery to a named restore point.
  When the MongoDB driver is installed, this also requires mongod, mongosh,
  mongodump, mongorestore and openssl. The MongoDB drill uses authenticated
  TLS on the source, complete and selective dumps, archive and directory
  formats, and validates data, indexes, roles and users after restoration.
- `E2E_EXPORTER=azcopy` opts into live Azure qualification. Use only a
  dedicated test container. Supply its HTTPS URL without a query string
  through `E2E_AZURE_CONTAINER` and a short-lived read/list/create/write/delete
  SAS through the protected environment variable `E2E_AZURE_SAS`. The drill
  allocates a unique prefix and removes that prefix on exit. Never use a
  production container. An interrupted job may leave a test prefix behind.

Run both core directions for release qualification. Keep provider credentials
out of logs and disable Shell tracing. Missing required tools fail the drill.

## Disposable Linux environment

For the PostgreSQL and rclone suite on a workstation, run
`docker compose -f tests/infrastructure/compose.yaml run --build --rm qualification`
or its Podman Compose equivalent. The image includes Go, PostgreSQL, Consul,
rclone and archive tools. It mounts the checkout read-only, copies the
necessary sources into an ephemeral Linux working directory and runs both
core directions without external network access. Set `E2E_FULL=1` for PITR
and additional layouts. Use a host with the required provider tools for
live Azure and MongoDB drills.
