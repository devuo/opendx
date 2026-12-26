-- Disable the enforcement of foreign-keys constraints
PRAGMA foreign_keys = off;
-- Create "new_persons" table
CREATE TABLE `new_persons` (`id` integer NOT NULL PRIMARY KEY AUTOINCREMENT, `slack_user_id` text NOT NULL, `name` text NOT NULL, `email` text NOT NULL, `avatar_url` text NOT NULL DEFAULT (''), `timezone` text NOT NULL DEFAULT (''), `admin` bool NOT NULL DEFAULT (false), `deactivated` bool NOT NULL DEFAULT (false), `deactivated_at` datetime NULL, `reactivated_at` datetime NULL);
-- Copy rows from old table "persons" to new temporary table "new_persons"
INSERT INTO `new_persons` (`id`, `slack_user_id`, `name`, `email`) SELECT `id`, `slack_user_id`, `name`, `email` FROM `persons`;
-- Drop "persons" table after copying rows
DROP TABLE `persons`;
-- Rename temporary table "new_persons" to "persons"
ALTER TABLE `new_persons` RENAME TO `persons`;
-- Create index "persons_slack_user_id_key" to table: "persons"
CREATE UNIQUE INDEX `persons_slack_user_id_key` ON `persons` (`slack_user_id`);
-- Enable back the enforcement of foreign-keys constraints
PRAGMA foreign_keys = on;
