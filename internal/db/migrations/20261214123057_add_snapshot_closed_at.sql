-- Add column "closed_at" to table: "snapshots"
ALTER TABLE `snapshots` ADD COLUMN `closed_at` datetime NULL;
