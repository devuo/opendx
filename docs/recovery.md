# SQLite recovery drill

Use the recovery command to take a consistent local copy and rehearse restoring it with this checkout's embedded migrations. It opens no HTTP listeners, starts no scheduler and sends no Slack messages. It needs no Slack credentials. The command never replaces the source or switches a running OpenDX instance to the restored database.

## Run a drill

Test first with synthetic data from the repository root.

```sh
go test ./cmd/opendx-recovery -count=1
go build -o ./bin/opendx-recovery ./cmd/opendx-recovery
```

For an existing development database, choose a **new** directory under a trusted, private location. Keep both database copies outside source control and away from any path used by a running service.

```sh
./bin/opendx-recovery -source ./data/opendx.db -out "$HOME/opendx-drill-001"
```

To test an archived backup, use the recovered standalone backup file as `-source`. A drill against a live database tests local copying and migration. A drill against a retrieved backup also checks that the stored file can be recovered. The default production image only contains the server binary. Run this command in an appropriate maintenance environment with local access to the data. Never start another OpenDX Machine against a copied volume.

- Provide an existing regular SQLite file and a writable parent directory. The tool exclusively creates the output directory with mode 0700 and the two files with mode 0600. It refuses to reuse an existing output path.
- Budget space for two copies, temporary migration files and WAL growth. The online backup API reads a consistent view of committed pages, including committed changes in the WAL. Keep a live database and its SQLite sidecars together. Copying just the live main file may lose committed changes.
- The source connection uses SQLite read-only mode. Normal SQLite locking and shared-memory coordination still apply. A long read can delay WAL recycling. Schedule large drills outside peak write periods.
- Treat both files, sidecars and partial files as sensitive. They contain individual Responses and named Comments. Use encrypted storage with restricted access and an explicit retention policy. The tool neither encrypts nor uploads backups.

## Check the result

Exit status zero and a single JSON report indicate success. The private output directory contains two databases.

| File | Checks |
|---|---|
| `backup.db` | SQLite online backup. Full integrity and foreign-key checks. Applied Atlas revisions must be a complete matching prefix of the embedded migrations. |
| `restored.db` | Independent copy of the backup. Pending migrations run here only. Integrity and foreign keys are checked again, all embedded revisions must be present, and core table counts must match the backup. |

The report includes `backup_revisions`, `restored_revisions`, and organization-wide counts for People, Teams, Snapshots, Respondents, Responses and Notification deliveries. No names, identifiers, answers, Comment text, paths or driver errors are printed. Restrict access to reports as operational metadata. The source can change during verification, so the reference counts come from the consistent backup.

An unsuccessful drill exits nonzero. Keep the last known good backup. Quarantine partial output, investigate permissions, disk space, locks and the build's migration history, then retry with a new directory. A database predating any counted table, a changed migration hash, an incomplete revision or a newer unknown revision fails verification. Do not edit the migration ledger to force a pass.

## Recovery objectives

`started_utc` and `backup_finished_utc` bound the time of the **local copy**. For a live source, record the start time with each successful off-volume backup as a conservative recovery point. For an archived source, use the original capture time from its archive metadata. Recopying an archive today does not make its contents more recent.

The recovery point objective (RPO) is the tolerable interval of lost writes. For example, a 24-hour RPO requires the most recent usable, independently stored recovery point to remain within 24 hours, including delays and failed jobs. Measure the age of that point and alert before the limit. A copy on the original volume cannot recover a lost volume.

`backup_ms` measures copying the source. `restore_ms` covers copying the backup, migration and verification. `total_ms` includes the backup checks as well. Compare the full incident timeline with the recovery time objective (RTO), including retrieval, provisioning, stopping the old writer, validating the application and controlled restart. The drill measures only the local database portion.

Before a real cutover, stop the old writer and preserve its database and sidecars. Reconcile any Notification deliveries made after the backup point against delivery records before enabling Slack access. A restored scheduler could repeat messages the backup still considers pending. Start exactly one instance only after the cutover has been reviewed.

## Recover Admin access

If all Admins are deactivated, the bootstrap email cannot grant access again.

1. Choose an active Person already in the directory. Set `OPENDX_RECOVERY_ADMIN_ID` to their Slack member ID and restart.
2. Have them sign in with Slack. Their verified email must match their directory entry.
3. Check **Recover Admin** in the audit log. Unset the recovery variable and restart.
