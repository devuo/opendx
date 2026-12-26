-- Create "persons" table
CREATE TABLE `persons` (`id` integer NOT NULL PRIMARY KEY AUTOINCREMENT, `slack_user_id` text NOT NULL, `name` text NOT NULL, `email` text NOT NULL);
-- Create index "persons_slack_user_id_key" to table: "persons"
CREATE UNIQUE INDEX `persons_slack_user_id_key` ON `persons` (`slack_user_id`);
