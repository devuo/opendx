-- Create "deactivations" table
CREATE TABLE `deactivations` (`id` integer NOT NULL PRIMARY KEY AUTOINCREMENT, `recorded_at` datetime NOT NULL, `team_id` integer NOT NULL, `team_name` text NOT NULL);
-- Create index "deactivation_recorded_at" to table: "deactivations"
CREATE INDEX `deactivation_recorded_at` ON `deactivations` (`recorded_at`);
-- Preserve the latest deactivation recorded before Team history was captured.
INSERT INTO `deactivations` (`recorded_at`, `team_id`, `team_name`)
SELECT p.`deactivated_at`, t.`id`, t.`name`
FROM `persons` p JOIN `teams` t ON t.`id` = p.`team_id`
WHERE p.`deactivated_at` IS NOT NULL;
