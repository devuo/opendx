-- Add column "draft_writes_code" to table: "respondents"
ALTER TABLE `respondents` ADD COLUMN `draft_writes_code` bool NULL;
-- Create "responses" table
CREATE TABLE `responses` (`id` integer NOT NULL PRIMARY KEY AUTOINCREMENT, `writes_code` bool NOT NULL, `driver_ratings` json NOT NULL, `respondent_id` integer NOT NULL, CONSTRAINT `responses_respondents_response` FOREIGN KEY (`respondent_id`) REFERENCES `respondents` (`id`) ON DELETE NO ACTION);
-- Create index "responses_respondent_id_key" to table: "responses"
CREATE UNIQUE INDEX `responses_respondent_id_key` ON `responses` (`respondent_id`);
