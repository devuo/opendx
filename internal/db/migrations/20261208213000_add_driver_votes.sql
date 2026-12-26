-- Add column "draft_driver_ratings" to table: "respondents"
ALTER TABLE `respondents` ADD COLUMN `draft_driver_ratings` json NULL;
-- Add column "driver_votes" to table: "responses"
ALTER TABLE `responses` ADD COLUMN `driver_votes` json NULL;
