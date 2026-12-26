-- Disable the enforcement of foreign-keys constraints
PRAGMA foreign_keys = off;
-- Create "new_respondents" table
CREATE TABLE `new_respondents` (`id` integer NOT NULL PRIMARY KEY AUTOINCREMENT, `person_name` text NOT NULL, `draft_driver_ratings` json NULL, `draft_attributes` json NULL, `draft_driver_votes` json NULL, `team_id` integer NOT NULL, `team_name` text NOT NULL, `person_id` integer NOT NULL, `snapshot_id` integer NOT NULL, CONSTRAINT `respondents_persons_person` FOREIGN KEY (`person_id`) REFERENCES `persons` (`id`) ON DELETE NO ACTION, CONSTRAINT `respondents_snapshots_respondents` FOREIGN KEY (`snapshot_id`) REFERENCES `snapshots` (`id`) ON DELETE NO ACTION);
-- Copy rows from old table "respondents" to new temporary table "new_respondents"
INSERT INTO `new_respondents` (`id`, `person_name`, `draft_driver_ratings`, `draft_attributes`, `draft_driver_votes`, `team_id`, `team_name`, `person_id`, `snapshot_id`) SELECT `id`, `person_name`, `draft_driver_ratings`, `draft_attributes`, `draft_driver_votes`, `team_id`, `team_name`, `person_id`, `snapshot_id` FROM `respondents`;
-- Drop "respondents" table after copying rows
DROP TABLE `respondents`;
-- Rename temporary table "new_respondents" to "respondents"
ALTER TABLE `new_respondents` RENAME TO `respondents`;
-- Create index "respondent_snapshot_id_person_id" to table: "respondents"
CREATE UNIQUE INDEX `respondent_snapshot_id_person_id` ON `respondents` (`snapshot_id`, `person_id`);
-- Create "new_responses" table
CREATE TABLE `new_responses` (`id` integer NOT NULL PRIMARY KEY AUTOINCREMENT, `attributes` json NULL, `driver_ratings` json NOT NULL, `driver_votes` json NULL, `outcome_answers` json NULL, `respondent_id` integer NOT NULL, CONSTRAINT `responses_respondents_response` FOREIGN KEY (`respondent_id`) REFERENCES `respondents` (`id`) ON DELETE NO ACTION);
-- Copy rows from old table "responses" to new temporary table "new_responses"
INSERT INTO `new_responses` (`id`, `attributes`, `driver_ratings`, `driver_votes`, `outcome_answers`, `respondent_id`) SELECT `id`, `attributes`, `driver_ratings`, `driver_votes`, `outcome_answers`, `respondent_id` FROM `responses`;
-- Drop "responses" table after copying rows
DROP TABLE `responses`;
-- Rename temporary table "new_responses" to "responses"
ALTER TABLE `new_responses` RENAME TO `responses`;
-- Create index "responses_respondent_id_key" to table: "responses"
CREATE UNIQUE INDEX `responses_respondent_id_key` ON `responses` (`respondent_id`);
-- Create "new_allocation_questions" table
CREATE TABLE `new_allocation_questions` (`id` integer NOT NULL PRIMARY KEY AUTOINCREMENT, `key` text NOT NULL, `name` text NOT NULL, `survey_item` text NOT NULL, `categories` json NOT NULL, `position` integer NOT NULL DEFAULT (0), `archived` bool NOT NULL DEFAULT (false));
-- Copy rows from old table "allocation_questions" to new temporary table "new_allocation_questions"
INSERT INTO `new_allocation_questions` (`id`, `key`, `name`, `survey_item`, `categories`, `position`, `archived`) SELECT `id`, `key`, `name`, `survey_item`, `categories`, `position`, `archived` FROM `allocation_questions`;
-- Drop "allocation_questions" table after copying rows
DROP TABLE `allocation_questions`;
-- Rename temporary table "new_allocation_questions" to "allocation_questions"
ALTER TABLE `new_allocation_questions` RENAME TO `allocation_questions`;
-- Create index "allocation_questions_key_key" to table: "allocation_questions"
CREATE UNIQUE INDEX `allocation_questions_key_key` ON `allocation_questions` (`key`);
-- Create "new_csat_items" table
CREATE TABLE `new_csat_items` (`id` integer NOT NULL PRIMARY KEY AUTOINCREMENT, `key` text NOT NULL, `name` text NOT NULL, `description` text NOT NULL DEFAULT (''), `position` integer NOT NULL DEFAULT (0), `archived` bool NOT NULL DEFAULT (false), `options` json NULL);
-- Copy rows from old table "csat_items" to new temporary table "new_csat_items"
INSERT INTO `new_csat_items` (`id`, `key`, `name`, `description`, `position`, `archived`, `options`) SELECT `id`, `key`, `name`, `description`, `position`, `archived`, `options` FROM `csat_items`;
-- Drop "csat_items" table after copying rows
DROP TABLE `csat_items`;
-- Rename temporary table "new_csat_items" to "csat_items"
ALTER TABLE `new_csat_items` RENAME TO `csat_items`;
-- Create index "csat_items_key_key" to table: "csat_items"
CREATE UNIQUE INDEX `csat_items_key_key` ON `csat_items` (`key`);
-- Create "new_drivers" table
CREATE TABLE `new_drivers` (`id` integer NOT NULL PRIMARY KEY AUTOINCREMENT, `key` text NOT NULL, `name` text NOT NULL, `survey_item` text NOT NULL, `vote_label` text NOT NULL, `position` integer NOT NULL DEFAULT (0), `selected` bool NOT NULL DEFAULT (false), `archived` bool NOT NULL DEFAULT (false), `options` json NULL);
-- Copy rows from old table "drivers" to new temporary table "new_drivers"
INSERT INTO `new_drivers` (`id`, `key`, `name`, `survey_item`, `vote_label`, `position`, `selected`, `archived`, `options`) SELECT `id`, `key`, `name`, `survey_item`, `vote_label`, `position`, `selected`, `archived`, `options` FROM `drivers`;
-- Drop "drivers" table after copying rows
DROP TABLE `drivers`;
-- Rename temporary table "new_drivers" to "drivers"
ALTER TABLE `new_drivers` RENAME TO `drivers`;
-- Create index "drivers_key_key" to table: "drivers"
CREATE UNIQUE INDEX `drivers_key_key` ON `drivers` (`key`);
-- Create "new_workflows" table
CREATE TABLE `new_workflows` (`id` integer NOT NULL PRIMARY KEY AUTOINCREMENT, `key` text NOT NULL, `name` text NOT NULL, `survey_item` text NOT NULL, `options` json NOT NULL, `unit` text NOT NULL, `optimal_min` real NULL, `optimal_max` real NULL, `lower_is_better` bool NOT NULL DEFAULT (false), `time_loss` bool NOT NULL DEFAULT (false), `position` integer NOT NULL DEFAULT (0), `archived` bool NOT NULL DEFAULT (false));
-- Copy rows from old table "workflows" to new temporary table "new_workflows"
INSERT INTO `new_workflows` (`id`, `key`, `name`, `survey_item`, `options`, `unit`, `optimal_min`, `optimal_max`, `lower_is_better`, `time_loss`, `position`, `archived`) SELECT `id`, `key`, `name`, `survey_item`, `options`, `unit`, `optimal_min`, `optimal_max`, `lower_is_better`, `time_loss`, `position`, `archived` FROM `workflows`;
-- Drop "workflows" table after copying rows
DROP TABLE `workflows`;
-- Rename temporary table "new_workflows" to "workflows"
ALTER TABLE `new_workflows` RENAME TO `workflows`;
-- Create index "workflows_key_key" to table: "workflows"
CREATE UNIQUE INDEX `workflows_key_key` ON `workflows` (`key`);
-- Create "new_outcomes" table
CREATE TABLE `new_outcomes` (`id` integer NOT NULL PRIMARY KEY AUTOINCREMENT, `key` text NOT NULL, `name` text NOT NULL, `survey_item` text NOT NULL, `options` json NOT NULL, `position` integer NOT NULL DEFAULT (0), `archived` bool NOT NULL DEFAULT (false));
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
