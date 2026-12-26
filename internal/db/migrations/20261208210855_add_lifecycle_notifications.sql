-- Disable the enforcement of foreign-keys constraints
PRAGMA foreign_keys = off;
-- Create "new_settings" table
CREATE TABLE `new_settings` (`id` integer NOT NULL PRIMARY KEY AUTOINCREMENT, `organization_name` text NOT NULL DEFAULT (''), `lifecycle_sender` text NOT NULL DEFAULT (''), `lifecycle_begins` text NOT NULL DEFAULT ('The Snapshot is open.'), `lifecycle_closes` text NOT NULL DEFAULT ('The Snapshot has closed. Results are published.'), `library_loaded` bool NOT NULL DEFAULT (false));
-- Copy rows from old table "settings" to new temporary table "new_settings"
INSERT INTO `new_settings` (`id`, `organization_name`, `library_loaded`) SELECT `id`, `organization_name`, `library_loaded` FROM `settings`;
-- Drop "settings" table after copying rows
DROP TABLE `settings`;
-- Rename temporary table "new_settings" to "settings"
ALTER TABLE `new_settings` RENAME TO `settings`;
-- Create "notification_deliveries" table
CREATE TABLE `notification_deliveries` (`id` integer NOT NULL PRIMARY KEY AUTOINCREMENT, `snapshot_id` integer NOT NULL, `kind` text NOT NULL, `recipient` text NOT NULL, `text` text NOT NULL, `sender_name` text NOT NULL, `sender_avatar_url` text NOT NULL, `attempted` bool NOT NULL DEFAULT (false));
-- Create index "notificationdelivery_snapshot_id_kind_recipient" to table: "notification_deliveries"
CREATE UNIQUE INDEX `notificationdelivery_snapshot_id_kind_recipient` ON `notification_deliveries` (`snapshot_id`, `kind`, `recipient`);
-- Create index "notificationdelivery_attempted" to table: "notification_deliveries"
CREATE INDEX `notificationdelivery_attempted` ON `notification_deliveries` (`attempted`) WHERE attempted = false;
-- Enable back the enforcement of foreign-keys constraints
PRAGMA foreign_keys = on;
