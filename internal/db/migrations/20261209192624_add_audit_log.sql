-- Create "audit_entries" table
CREATE TABLE `audit_entries` (`id` integer NOT NULL PRIMARY KEY AUTOINCREMENT, `at` datetime NOT NULL, `actor_slack_user_id` text NOT NULL, `actor_name` text NOT NULL, `source` text NOT NULL, `action` text NOT NULL, `target` text NOT NULL DEFAULT (''), `details` text NOT NULL DEFAULT (''));
-- Create index "auditentry_at" to table: "audit_entries"
CREATE INDEX `auditentry_at` ON `audit_entries` (`at`);
