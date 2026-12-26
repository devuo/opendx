-- Disable the enforcement of foreign-keys constraints
PRAGMA foreign_keys = off;
-- Create "new_settings" table
CREATE TABLE `new_settings` (`id` integer NOT NULL PRIMARY KEY AUTOINCREMENT, `organization_name` text NOT NULL DEFAULT (''), `respondent_reminder_frequency` text NOT NULL DEFAULT ('off'), `notification_delivery_time` text NOT NULL DEFAULT ('09:00'), `lifecycle_sender` text NOT NULL DEFAULT (''), `lifecycle_begins` text NOT NULL DEFAULT ('The Snapshot is open.'), `lifecycle_closes` text NOT NULL DEFAULT ('The Snapshot has closed. Results are published.'), `library_loaded` bool NOT NULL DEFAULT (false));
-- Copy rows from old table "settings" to new temporary table "new_settings"
INSERT INTO `new_settings` (`id`, `organization_name`, `lifecycle_sender`, `lifecycle_begins`, `lifecycle_closes`, `library_loaded`) SELECT `id`, `organization_name`, `lifecycle_sender`, `lifecycle_begins`, `lifecycle_closes`, `library_loaded` FROM `settings`;
-- Drop "settings" table after copying rows
DROP TABLE `settings`;
-- Rename temporary table "new_settings" to "settings"
ALTER TABLE `new_settings` RENAME TO `settings`;
-- Create "new_notification_deliveries" table
CREATE TABLE `new_notification_deliveries` (`id` integer NOT NULL PRIMARY KEY AUTOINCREMENT, `snapshot_id` integer NOT NULL, `kind` text NOT NULL, `local_day` text NOT NULL DEFAULT (''), `attempted_at` datetime NULL, `recipient` text NOT NULL, `text` text NOT NULL, `sender_name` text NOT NULL, `sender_avatar_url` text NOT NULL, `attempted` bool NOT NULL DEFAULT (false));
-- Copy rows from old table "notification_deliveries" to new temporary table "new_notification_deliveries"
INSERT INTO `new_notification_deliveries` (`id`, `snapshot_id`, `kind`, `recipient`, `text`, `sender_name`, `sender_avatar_url`, `attempted`) SELECT `id`, `snapshot_id`, `kind`, `recipient`, `text`, `sender_name`, `sender_avatar_url`, `attempted` FROM `notification_deliveries`;
-- Drop "notification_deliveries" table after copying rows
DROP TABLE `notification_deliveries`;
-- Rename temporary table "new_notification_deliveries" to "notification_deliveries"
ALTER TABLE `new_notification_deliveries` RENAME TO `notification_deliveries`;
-- Create index "notificationdelivery_snapshot_id_kind_recipient_local_day" to table: "notification_deliveries"
CREATE UNIQUE INDEX `notificationdelivery_snapshot_id_kind_recipient_local_day` ON `notification_deliveries` (`snapshot_id`, `kind`, `recipient`, `local_day`);
-- Create index "notificationdelivery_attempted" to table: "notification_deliveries"
CREATE INDEX `notificationdelivery_attempted` ON `notification_deliveries` (`attempted`) WHERE attempted = false;
-- Enable back the enforcement of foreign-keys constraints
PRAGMA foreign_keys = on;
