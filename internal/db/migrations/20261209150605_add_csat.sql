-- Disable the enforcement of foreign-keys constraints
PRAGMA foreign_keys = off;
-- Add column "draft_csat_ratings" to table: "respondents"
ALTER TABLE `respondents` ADD COLUMN `draft_csat_ratings` json NULL;
-- Add column "draft_csat_comments" to table: "respondents"
ALTER TABLE `respondents` ADD COLUMN `draft_csat_comments` json NULL;
-- Add column "csat_ratings" to table: "responses"
ALTER TABLE `responses` ADD COLUMN `csat_ratings` json NULL;
-- Add column "csat_comments" to table: "responses"
ALTER TABLE `responses` ADD COLUMN `csat_comments` json NULL;
-- Create "new_csat_items" table
CREATE TABLE `new_csat_items` (`id` integer NOT NULL PRIMARY KEY AUTOINCREMENT, `key` text NOT NULL, `name` text NOT NULL, `description` text NOT NULL DEFAULT (''), `position` integer NOT NULL DEFAULT (0), `selected` bool NOT NULL DEFAULT (false), `archived` bool NOT NULL DEFAULT (false), `options` json NULL, `audience` json NULL);
-- Copy rows from old table "csat_items" to new temporary table "new_csat_items"
INSERT INTO `new_csat_items` (`id`, `key`, `name`, `description`, `position`, `archived`, `options`) SELECT `id`, `key`, `name`, `description`, `position`, `archived`, `options` FROM `csat_items`;
-- Drop "csat_items" table after copying rows
DROP TABLE `csat_items`;
-- Rename temporary table "new_csat_items" to "csat_items"
ALTER TABLE `new_csat_items` RENAME TO `csat_items`;
-- Create index "csat_items_key_key" to table: "csat_items"
CREATE UNIQUE INDEX `csat_items_key_key` ON `csat_items` (`key`);
-- Enable back the enforcement of foreign-keys constraints
PRAGMA foreign_keys = on;
-- Snapshots frozen before CSAT items could be selected copied every CSAT
-- item without ever asking it. No Response has CSAT ratings yet, so drop them.
UPDATE `snapshots` SET `questions` = (SELECT json_group_array(json(`value`)) FROM json_each(`snapshots`.`questions`) WHERE json_extract(`value`, '$.kind') <> 'csat') WHERE `questions` IS NOT NULL AND json_valid(`questions`);
