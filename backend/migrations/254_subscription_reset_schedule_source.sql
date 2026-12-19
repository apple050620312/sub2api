-- Automatic triggers (the Telegram Codex reset watcher) tag the schedules they create
-- with a source key so the same announcement can never book two resets.
-- Rollback: DROP INDEX IF EXISTS subscription_reset_schedules_source_uniq;
--           ALTER TABLE subscription_reset_schedules DROP COLUMN IF EXISTS source;
ALTER TABLE subscription_reset_schedules ADD COLUMN IF NOT EXISTS source VARCHAR(128) NOT NULL DEFAULT '';

CREATE UNIQUE INDEX IF NOT EXISTS subscription_reset_schedules_source_uniq
    ON subscription_reset_schedules (source) WHERE source <> '';
