-- Disable the enforcement of foreign-keys constraints
PRAGMA foreign_keys = off;
-- Add column "draft_driver_votes" to table: "respondents"
ALTER TABLE `respondents` ADD COLUMN `draft_driver_votes` json NULL;
-- Add column "outcome_answers" to table: "responses"
ALTER TABLE `responses` ADD COLUMN `outcome_answers` json NULL;
-- Create "new_outcomes" table
CREATE TABLE `new_outcomes` (`id` integer NOT NULL PRIMARY KEY AUTOINCREMENT, `key` text NOT NULL, `name` text NOT NULL, `survey_item` text NOT NULL, `options` json NOT NULL, `audience` text NOT NULL DEFAULT ('everyone'), `position` integer NOT NULL DEFAULT (0), `archived` bool NOT NULL DEFAULT (false));
-- Copy rows from old table "outcomes" to new temporary table "new_outcomes"
INSERT INTO `new_outcomes` (`id`, `key`, `name`, `survey_item`, `options`, `position`, `archived`) SELECT `id`, `key`, `name`, `survey_item`, `options`, `position`, `archived` FROM `outcomes`;
-- Drop "outcomes" table after copying rows
DROP TABLE `outcomes`;
-- Rename temporary table "new_outcomes" to "outcomes"
ALTER TABLE `new_outcomes` RENAME TO `outcomes`;
-- Create index "outcomes_key_key" to table: "outcomes"
CREATE UNIQUE INDEX `outcomes_key_key` ON `outcomes` (`key`);
-- Enable back the enforcement of foreign-keys constraints
PRAGMA foreign_keys = on;
-- Ease of delivery is only asked of Respondents who write code
UPDATE `outcomes` SET `audience` = 'writes_code' WHERE `key` = 'ease_of_delivery';
