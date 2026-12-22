# Migrating the Backmaster core

The core package includes both implementations. The initial package selects Bash
at /usr/bin/backmaster. The Go executable is /usr/bin/backmaster-go. During and
after cutover, /usr/lib/backmaster/compat/backmaster-bash selects the previous
implementation. Both use the same executable driver and exporter packages.

## Preflight

Install matching versions of the core, driver, exporter and any metapackage.
Keep a copy of the complete previous package set. On each eligible node, as the
effective service user, run:

```bash
backmaster-go check-config --all
backmaster-go check-config production-postgres
backmaster-go connectivity production-postgres
backmaster-go health production-postgres
```

The checker reads instance files only. It validates the instance name, executable
paths and core settings without sourcing files, running plugins or contacting a
database. Check each instance separately when service users have different
access. A nonzero result blocks selection of the Go core for that instance.

Use one literal KEY=value per line. Blank lines, comments, single or double
quotes, backslash escapes and repeated assignments (last wins) are supported.
Single quotes preserve literal dollar signs. In double quotes escape dollar
signs and backticks. Use explicit absolute paths. Replace variable expansions,
command substitutions, functions, redirects, export statements and multiline
Shell expressions with literal values **in instance files**. Component policy
and secret files continue to be loaded by their plugins, in that order.
The Go checker rejects interpreter startup and tracing settings
(`BASH_ENV`, `ENV`, `SHELLOPTS`, `BASHOPTS`) and loader hooks
(`LD_PRELOAD`, `LD_AUDIT`) in instance files. Use trusted configuration
files and keep write access restricted to administrators.

The Go runner passes instance assignments, computed defaults and executable
paths, state and configuration roots, PATH, home, locale, user, temporary,
proxy and CA settings. Consul variables go to the lock process. Move implicit
service-environment plugin settings to their policy or credential files.
Direct driver and exporter calls preserve their streams, including diagnostics.
Do not pass credentials in arguments. The runner is not a sandbox.

## Handling a blocked retry

Both packaged cores check a pending stage before publication. Leave the stage
in place on an integrity error. Compare its manifest with the instance and
driver, check the file list and checksums, and investigate unexpected files.
Go health checks reject invalid stage metadata. Full payload verification
runs during resume because it reads the entire backup.

The bundled exporters refuse to replace a committed backup. A retry must
match the remote manifest and, for files backups, the checksum list. AzCopy
can then finish its catalogue update without rewriting backup data. If a
forced daily run reused an existing name, preserve both copies and confirm
which one can be restored before moving the conflicting local stage aside.
Use daily-serial when more than one backup can run each day. Changing naming
policy leaves the name of an already sealed stage intact.

## Canary one instance

Pause scheduling for the instance on all participating nodes and wait for
active runs to finish. Check for pending stages and inspect the remote manifest
if an earlier publish result is unclear. Never run two backup flows for comparison.

Use systemctl edit backmaster@production-postgres.service to add this drop-in:

```ini
[Service]
ExecStart=
ExecStart=/usr/bin/backmaster-go run %i
```

Use systemctl edit backmaster-health@production-postgres.service with:

```ini
[Service]
ExecStart=
ExecStart=/usr/bin/backmaster-go health %i
```

Keep existing identity, hardening and StateDirectory directives. Reload systemd,
inspect the effective units, start the backup and health services and restore
from the actual destination into an isolated database. Include WAL archival
and retrieval in physical qualification. Absolute /usr/bin/backmaster WAL hooks
still use the package default until cutover. Resume timers only after checking
the results. A forced run still resumes a pending stage before creating a backup.

## Promotion and rollback

Monitor journal events for lock acquisition, pending-stage age, preparation,
publication duration, retention, health and freshness. A successful export
followed by a retention error remains committed. V1 exporters may report the
same critical status for several health failures. Inspect their diagnostics,
connectivity and latest-epoch before intervening.

Record the package versions, machine architectures, plugin pair, layout,
restore duration and data checks per cohort. Require seven days and at least
three scheduled cycles per instance with successful restore evidence and no
unexplained regression. Expand from one canary to a representative cohort and
then the remaining fleet. Promote only a fully qualified package set built
with CORE_DEFAULT=go. Retain the Bash executable for at least one supported
release line. Remove only the migration overrides once the default is accepted.

For immediate rollback, pause scheduling and drain running services. In the two
overrides above substitute /usr/lib/backmaster/compat/backmaster-bash for the
Go path. Reload systemd and inspect the units. To revert all commands including
WAL hooks, downgrade all installed Backmaster packages together. For example,
when using the PostgreSQL and rclone metapackage:

```bash
sudo apt-get install --allow-downgrades \
  "backmaster=$PREVIOUS_VERSION" "backmaster-core=$PREVIOUS_VERSION" \
  "backmaster-driver-postgres=$PREVIOUS_VERSION" "backmaster-exporter-rclone=$PREVIOUS_VERSION"
```

Include any other installed exporter or driver at that same version. Before
downgrading to a package without the compatibility path, switch the overrides
back to /usr/bin/backmaster. Do not purge packages or delete configuration,
stages or remote objects.

### Verify the active core

Both cores print the same package version. After reloading systemd, check the
effective service commands and the default used by absolute WAL hooks.

```bash
systemctl show -p ExecStart backmaster@production-postgres.service
systemctl show -p ExecStart backmaster-health@production-postgres.service
readlink -f /usr/bin/backmaster
```

During a service-only rollback both units should invoke
`/usr/lib/backmaster/compat/backmaster-bash`. The package default still
controls WAL hooks that call `/usr/bin/backmaster`. In a dual-core package,
`readlink` prints `/usr/lib/backmaster/compat/backmaster-bash` for the Bash
default and `/usr/bin/backmaster` for the Go default. Older Bash-only packages
also install a regular file at `/usr/bin/backmaster`. Check the package
version against the saved package set when reverting to one of those.

Verify connectivity, a locked resume, health and an
[isolated PostgreSQL restore](postgres-restore.md) before resuming timers.
If the manifest is present but
publication was interrupted, preserve the original ready stage and investigate
before retrying. AzCopy may still need to publish its online catalogue record.
