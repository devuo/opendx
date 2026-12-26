-- Create "nudges" table
CREATE TABLE `nudges` (`id` integer NOT NULL PRIMARY KEY AUTOINCREMENT, `day` text NOT NULL, `sender` text NOT NULL, `message` text NOT NULL, `overrides` json NULL, `snapshot_id` integer NOT NULL, CONSTRAINT `nudges_snapshots_snapshot` FOREIGN KEY (`snapshot_id`) REFERENCES `snapshots` (`id`) ON DELETE NO ACTION);
-- Create index "nudge_snapshot_id_day" to table: "nudges"
CREATE UNIQUE INDEX `nudge_snapshot_id_day` ON `nudges` (`snapshot_id`, `day`);
