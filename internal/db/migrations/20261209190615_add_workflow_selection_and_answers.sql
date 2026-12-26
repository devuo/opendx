-- Disable the enforcement of foreign-keys constraints
PRAGMA foreign_keys = off;
-- Add column "draft_outcome_answers" to table: "respondents"
ALTER TABLE `respondents` ADD COLUMN `draft_outcome_answers` json NULL;
-- Add column "workflow_answers" to table: "responses"
ALTER TABLE `responses` ADD COLUMN `workflow_answers` json NULL;
-- Create "new_workflows" table
CREATE TABLE `new_workflows` (`id` integer NOT NULL PRIMARY KEY AUTOINCREMENT, `key` text NOT NULL, `name` text NOT NULL, `survey_item` text NOT NULL, `options` json NOT NULL, `unit` text NOT NULL, `optimal_min` real NULL, `optimal_max` real NULL, `lower_is_better` bool NOT NULL DEFAULT (false), `time_loss` bool NOT NULL DEFAULT (false), `position` integer NOT NULL DEFAULT (0), `selected` bool NOT NULL DEFAULT (true), `archived` bool NOT NULL DEFAULT (false));
-- Copy rows from old table "workflows" to new temporary table "new_workflows"
INSERT INTO `new_workflows` (`id`, `key`, `name`, `survey_item`, `options`, `unit`, `optimal_min`, `optimal_max`, `lower_is_better`, `time_loss`, `position`, `archived`) SELECT `id`, `key`, `name`, `survey_item`, `options`, `unit`, `optimal_min`, `optimal_max`, `lower_is_better`, `time_loss`, `position`, `archived` FROM `workflows`;
-- Drop "workflows" table after copying rows
DROP TABLE `workflows`;
-- Rename temporary table "new_workflows" to "workflows"
ALTER TABLE `new_workflows` RENAME TO `workflows`;
-- Create index "workflows_key_key" to table: "workflows"
CREATE UNIQUE INDEX `workflows_key_key` ON `workflows` (`key`);
-- Enable back the enforcement of foreign-keys constraints
PRAGMA foreign_keys = on;
