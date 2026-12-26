-- Add column "draft_allocations" to table: "respondents"
ALTER TABLE `respondents` ADD COLUMN `draft_allocations` json NULL;
-- Add column "allocation_answers" to table: "responses"
ALTER TABLE `responses` ADD COLUMN `allocation_answers` json NULL;
