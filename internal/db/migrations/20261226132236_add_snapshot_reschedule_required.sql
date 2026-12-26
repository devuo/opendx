-- Disable the enforcement of foreign-keys constraints
PRAGMA foreign_keys = off;
-- Create "new_snapshots" table
CREATE TABLE `new_snapshots` (`id` integer NOT NULL PRIMARY KEY AUTOINCREMENT, `state` text NOT NULL DEFAULT ('Draft'), `send_date` datetime NOT NULL, `closed_at` datetime NULL, `reschedule_required` bool NOT NULL DEFAULT (false), `weeks` integer NOT NULL, `questions` json NULL);
-- Copy rows from old table "snapshots" to new temporary table "new_snapshots"
INSERT INTO `new_snapshots` (`id`, `state`, `send_date`, `closed_at`, `weeks`, `questions`) SELECT `id`, `state`, `send_date`, `closed_at`, `weeks`, `questions` FROM `snapshots`;
-- Drop "snapshots" table after copying rows
DROP TABLE `snapshots`;
-- Rename temporary table "new_snapshots" to "snapshots"
ALTER TABLE `new_snapshots` RENAME TO `snapshots`;
-- Create index "snapshot_state" to table: "snapshots"
CREATE UNIQUE INDEX `snapshot_state` ON `snapshots` (`state`) WHERE state IN ('Draft', 'Open');
-- Enable back the enforcement of foreign-keys constraints
PRAGMA foreign_keys = on;
