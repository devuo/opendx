# SQLite recovery drill

`opendx-recovery` takes a consistent local backup and tests a restore with this checkout’s embedded migrations. It leaves the source and running service in place. The command runs offline without HTTP listeners, a scheduler or Slack credentials.

## Run a drill

Test with synthetic data from the repository root.

```sh
go test ./cmd/opendx-recovery -count=1
go build -o ./bin/opendx-recovery ./cmd/opendx-recovery
```

Run the tool where you have local access to the data. The production image contains only the server. **Never start another OpenDX Machine against a copied volume.**

Use an existing SQLite file and a **new** output directory under a writable, private parent. Keep copies outside source control and running services’ data paths. This example uses a development database.

```sh
./bin/opendx-recovery -source ./data/opendx.db -out "$HOME/opendx-drill-001"
```

For a full recovery drill, retrieve an archived standalone backup and use it as `-source`. A live-source drill covers only local copying and migration.

- Allow space for two copies, temporary migration files and WAL growth. Keep live SQLite sidecars with the database. The online backup includes committed WAL changes that copying the main file alone can miss.
- Schedule large drills outside peak write periods. The read-only connection still uses SQLite locks and shared memory. Long reads can delay WAL recycling.
- The tool creates a directory with mode `0700` and files with mode `0600`. It refuses existing output paths. Protect all copies, sidecars and partial files as sensitive data containing individual Responses and named Comments. Provide encrypted storage, restricted access, retention and off-volume transfer separately.

## Check the result

Success returns exit status zero, one JSON report and two databases.

| File | Checks |
|---|---|
| `backup.db` | Full SQLite integrity and foreign-key checks. Applied Atlas revisions must match an unbroken prefix of the embedded migrations. |
| `restored.db` | Only this independent copy receives pending migrations. The tool repeats integrity and foreign-key checks, verifies all embedded revisions and compares core table counts with the backup. |

The report includes `backup_revisions`, `restored_revisions` and counts for People, Teams, Snapshots, Respondents, Responses and Notification deliveries. The backup supplies the reference counts because live data can change during verification. Restrict access to this operational metadata. Reports omit names, identifiers, answers, Comment text, paths and driver errors.

On a nonzero exit, preserve the last good backup and quarantine partial output. Check permissions, free space, locks and the build’s migration history. Missing counted tables, changed migration hashes, incomplete revisions and unknown newer revisions fail verification. Leave the migration ledger intact. Retry in a new directory.

## Recovery objectives

**Recovery point objective (RPO)** measures tolerable data loss in time. For a 24-hour RPO, keep a usable off-volume recovery point less than 24 hours old, including delays and failed jobs. Monitor its age and alert before the limit.

`started_utc` and `backup_finished_utc` bound the local copy. For a live source, record the start time with each successful off-volume backup. For an archive, use the original capture time.

**Recovery time objective (RTO)** covers the full incident, including retrieval, provisioning, stopping the old writer, validating the app and controlled restart. The drill times only local database work.

- `backup_ms` measures the source copy.
- `restore_ms` includes copying the backup, migration and verification.
- `total_ms` also includes the backup checks.

## Cut over

1. Stop the old writer. Preserve its database and sidecars.
2. Before enabling Slack, reconcile deliveries since the backup against Notification records. The restored scheduler could repeat messages still marked pending in the backup.
3. Review the cutover and start **exactly one** instance.

## Recover Admin access

If all Admins are deactivated, the bootstrap email cannot restore access.

1. Set `OPENDX_RECOVERY_ADMIN_ID` to an active Person’s Slack member ID in the directory. Restart OpenDX.
2. Have them sign in with Slack. Their verified email must match the directory entry.
3. Verify **Recover Admin** in the audit log. Unset the variable and restart.
