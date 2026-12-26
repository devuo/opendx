-- Create "respondents" table
CREATE TABLE `respondents` (`id` integer NOT NULL PRIMARY KEY AUTOINCREMENT, `person_name` text NOT NULL, `team_id` integer NOT NULL, `team_name` text NOT NULL, `person_id` integer NOT NULL, `snapshot_id` integer NOT NULL, CONSTRAINT `respondents_persons_person` FOREIGN KEY (`person_id`) REFERENCES `persons` (`id`) ON DELETE NO ACTION, CONSTRAINT `respondents_snapshots_respondents` FOREIGN KEY (`snapshot_id`) REFERENCES `snapshots` (`id`) ON DELETE NO ACTION);
-- Create index "respondent_snapshot_id_person_id" to table: "respondents"
CREATE UNIQUE INDEX `respondent_snapshot_id_person_id` ON `respondents` (`snapshot_id`, `person_id`);
-- Create "snapshots" table
CREATE TABLE `snapshots` (`id` integer NOT NULL PRIMARY KEY AUTOINCREMENT, `state` text NOT NULL DEFAULT ('Draft'), `send_date` datetime NOT NULL, `weeks` integer NOT NULL, `questions` json NULL);
-- Create index "snapshot_state" to table: "snapshots"
CREATE UNIQUE INDEX `snapshot_state` ON `snapshots` (`state`) WHERE state IN ('Draft', 'Open');
