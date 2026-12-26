-- Disable the enforcement of foreign-keys constraints
PRAGMA foreign_keys = off;
-- Create "new_audit_entries" table
CREATE TABLE `new_audit_entries` (`id` integer NOT NULL PRIMARY KEY AUTOINCREMENT, `at` datetime NOT NULL, `actor_slack_user_id` text NOT NULL, `actor_name` text NOT NULL, `source` text NOT NULL, `action` text NOT NULL, `target` text NOT NULL DEFAULT (''), `target_name` text NOT NULL DEFAULT (''), `details` text NOT NULL DEFAULT (''));
-- Copy rows from old table "audit_entries" to new temporary table "new_audit_entries"
INSERT INTO `new_audit_entries` (`id`, `at`, `actor_slack_user_id`, `actor_name`, `source`, `action`, `target`, `details`) SELECT `id`, `at`, `actor_slack_user_id`, `actor_name`, `source`, `action`, `target`, `details` FROM `audit_entries`;
-- Drop "audit_entries" table after copying rows
DROP TABLE `audit_entries`;
-- Rename temporary table "new_audit_entries" to "audit_entries"
ALTER TABLE `new_audit_entries` RENAME TO `audit_entries`;
-- Create index "auditentry_at" to table: "audit_entries"
CREATE INDEX `auditentry_at` ON `audit_entries` (`at`);
-- Enable back the enforcement of foreign-keys constraints
PRAGMA foreign_keys = on;
