-- Disable the enforcement of foreign-keys constraints
PRAGMA foreign_keys = off;
-- Create "new_persons" table
CREATE TABLE `new_persons` (`id` integer NOT NULL PRIMARY KEY AUTOINCREMENT, `slack_user_id` text NOT NULL, `name` text NOT NULL, `email` text NOT NULL, `avatar_url` text NOT NULL DEFAULT (''), `timezone` text NOT NULL DEFAULT (''), `admin` bool NOT NULL DEFAULT (false), `deactivated` bool NOT NULL DEFAULT (false), `deactivated_at` datetime NULL, `reactivated_at` datetime NULL, `signed_in_at` datetime NULL, `team_id` integer NULL, CONSTRAINT `persons_teams_members` FOREIGN KEY (`team_id`) REFERENCES `teams` (`id`) ON DELETE SET NULL);
-- Copy rows from old table "persons" to new temporary table "new_persons"
INSERT INTO `new_persons` (`id`, `slack_user_id`, `name`, `email`, `avatar_url`, `timezone`, `admin`, `deactivated`, `deactivated_at`, `reactivated_at`, `signed_in_at`) SELECT `id`, `slack_user_id`, `name`, `email`, `avatar_url`, `timezone`, `admin`, `deactivated`, `deactivated_at`, `reactivated_at`, `signed_in_at` FROM `persons`;
-- Drop "persons" table after copying rows
DROP TABLE `persons`;
-- Rename temporary table "new_persons" to "persons"
ALTER TABLE `new_persons` RENAME TO `persons`;
-- Create index "persons_slack_user_id_key" to table: "persons"
CREATE UNIQUE INDEX `persons_slack_user_id_key` ON `persons` (`slack_user_id`);
-- Create "hr_attributes" table
CREATE TABLE `hr_attributes` (`id` integer NOT NULL PRIMARY KEY AUTOINCREMENT, `key` text NOT NULL, `value` text NOT NULL, `person_id` integer NOT NULL, CONSTRAINT `hr_attributes_persons_hr_attributes` FOREIGN KEY (`person_id`) REFERENCES `persons` (`id`) ON DELETE CASCADE);
-- Create index "hrattribute_person_id_key" to table: "hr_attributes"
CREATE UNIQUE INDEX `hrattribute_person_id_key` ON `hr_attributes` (`person_id`, `key`);
-- Create "teams" table
CREATE TABLE `teams` (`id` integer NOT NULL PRIMARY KEY AUTOINCREMENT, `name` text NOT NULL, `lead_id` integer NULL, `parent_id` integer NULL, CONSTRAINT `teams_persons_led_teams` FOREIGN KEY (`lead_id`) REFERENCES `persons` (`id`) ON DELETE SET NULL, CONSTRAINT `teams_teams_children` FOREIGN KEY (`parent_id`) REFERENCES `teams` (`id`) ON DELETE SET NULL);
-- Create index "teams_name_key" to table: "teams"
CREATE UNIQUE INDEX `teams_name_key` ON `teams` (`name`);
-- Enable back the enforcement of foreign-keys constraints
PRAGMA foreign_keys = on;
