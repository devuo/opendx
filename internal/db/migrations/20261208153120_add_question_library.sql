-- Create "allocation_questions" table
CREATE TABLE `allocation_questions` (`id` integer NOT NULL PRIMARY KEY AUTOINCREMENT, `key` text NOT NULL, `name` text NOT NULL, `survey_item` text NOT NULL, `categories` json NOT NULL, `audience` text NOT NULL DEFAULT ('everyone'), `position` integer NOT NULL DEFAULT (0));
-- Create index "allocation_questions_key_key" to table: "allocation_questions"
CREATE UNIQUE INDEX `allocation_questions_key_key` ON `allocation_questions` (`key`);
-- Create "csat_items" table
CREATE TABLE `csat_items` (`id` integer NOT NULL PRIMARY KEY AUTOINCREMENT, `key` text NOT NULL, `name` text NOT NULL, `description` text NOT NULL DEFAULT (''), `audience` text NOT NULL DEFAULT ('everyone'), `position` integer NOT NULL DEFAULT (0));
-- Create index "csat_items_key_key" to table: "csat_items"
CREATE UNIQUE INDEX `csat_items_key_key` ON `csat_items` (`key`);
-- Create "drivers" table
CREATE TABLE `drivers` (`id` integer NOT NULL PRIMARY KEY AUTOINCREMENT, `key` text NOT NULL, `name` text NOT NULL, `survey_item` text NOT NULL, `vote_label` text NOT NULL, `audience` text NOT NULL DEFAULT ('everyone'), `position` integer NOT NULL DEFAULT (0), `selected` bool NOT NULL DEFAULT (false));
-- Create index "drivers_key_key" to table: "drivers"
CREATE UNIQUE INDEX `drivers_key_key` ON `drivers` (`key`);
-- Create "outcomes" table
CREATE TABLE `outcomes` (`id` integer NOT NULL PRIMARY KEY AUTOINCREMENT, `key` text NOT NULL, `name` text NOT NULL, `survey_item` text NOT NULL, `options` json NOT NULL, `position` integer NOT NULL DEFAULT (0));
-- Create index "outcomes_key_key" to table: "outcomes"
CREATE UNIQUE INDEX `outcomes_key_key` ON `outcomes` (`key`);
-- Create "settings" table
CREATE TABLE `settings` (`id` integer NOT NULL PRIMARY KEY AUTOINCREMENT, `organization_name` text NOT NULL DEFAULT (''), `library_loaded` bool NOT NULL DEFAULT (false));
-- Create "workflows" table
CREATE TABLE `workflows` (`id` integer NOT NULL PRIMARY KEY AUTOINCREMENT, `key` text NOT NULL, `name` text NOT NULL, `survey_item` text NOT NULL, `options` json NOT NULL, `unit` text NOT NULL, `optimal_min` real NULL, `optimal_max` real NULL, `lower_is_better` bool NOT NULL DEFAULT (false), `time_loss` bool NOT NULL DEFAULT (false), `audience` text NOT NULL DEFAULT ('everyone'), `position` integer NOT NULL DEFAULT (0));
-- Create index "workflows_key_key" to table: "workflows"
CREATE UNIQUE INDEX `workflows_key_key` ON `workflows` (`key`);
-- Create "driver_question_workflows" table
CREATE TABLE `driver_question_workflows` (`driver_question_id` integer NOT NULL, `workflow_id` integer NOT NULL, PRIMARY KEY (`driver_question_id`, `workflow_id`), CONSTRAINT `driver_question_workflows_driver_question_id` FOREIGN KEY (`driver_question_id`) REFERENCES `drivers` (`id`) ON DELETE CASCADE, CONSTRAINT `driver_question_workflows_workflow_id` FOREIGN KEY (`workflow_id`) REFERENCES `workflows` (`id`) ON DELETE CASCADE);
