-- Scheduled "reset quota for every active subscription" jobs created by admins.
-- Rollback: DROP TABLE IF EXISTS subscription_reset_schedules; (no other table is touched)
CREATE TABLE IF NOT EXISTS subscription_reset_schedules (
    id BIGSERIAL PRIMARY KEY,
    run_at TIMESTAMPTZ NOT NULL,
    reset_daily BOOLEAN NOT NULL DEFAULT FALSE,
    reset_weekly BOOLEAN NOT NULL DEFAULT FALSE,
    reset_monthly BOOLEAN NOT NULL DEFAULT FALSE,
    status VARCHAR(20) NOT NULL DEFAULT 'pending',
    affected_count INTEGER NOT NULL DEFAULT 0,
    failed_count INTEGER NOT NULL DEFAULT 0,
    error_message TEXT NOT NULL DEFAULT '',
    created_by BIGINT,
    created_by_email TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    started_at TIMESTAMPTZ,
    finished_at TIMESTAMPTZ,
    CONSTRAINT subscription_reset_schedules_window_check CHECK (reset_daily OR reset_weekly OR reset_monthly),
    CONSTRAINT subscription_reset_schedules_status_check CHECK (status IN ('pending', 'running', 'completed', 'failed', 'canceled'))
);

CREATE INDEX IF NOT EXISTS subscription_reset_schedules_due_idx
    ON subscription_reset_schedules (run_at, id) WHERE status = 'pending';
CREATE INDEX IF NOT EXISTS subscription_reset_schedules_created_idx
    ON subscription_reset_schedules (created_at DESC, id DESC);
