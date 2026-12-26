-- Add column "draft_attributes" to table: "respondents"
ALTER TABLE `respondents` ADD COLUMN `draft_attributes` json NULL;
-- Add column "attributes" to table: "responses"
ALTER TABLE `responses` ADD COLUMN `attributes` json NULL;
-- Add column "self_reported_attributes" to table: "settings"
ALTER TABLE `settings` ADD COLUMN `self_reported_attributes` json NULL;
