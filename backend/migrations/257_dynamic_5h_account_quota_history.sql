-- 各 OpenAI 账号每分钟的 5 小时／7 天用量，用于实测号池消耗速度与分析各模型实际
-- 消耗的账号额度。由 Dynamic5hPressureService 每分钟写入，保留 30 天。
-- 回复方式：DROP TABLE IF EXISTS dynamic_5h_account_quota_history;（只影响历史与实测
-- 速度，压力值会回到以窗口已用量推估消耗速度）。
CREATE TABLE IF NOT EXISTS dynamic_5h_account_quota_history (
    account_id             BIGINT           NOT NULL,
    sampled_at             TIMESTAMPTZ      NOT NULL,
    five_hour_used_percent DOUBLE PRECISION,
    seven_day_used_percent DOUBLE PRECISION,
    five_hour_reset_at     TIMESTAMPTZ,
    seven_day_reset_at     TIMESTAMPTZ,
    PRIMARY KEY (account_id, sampled_at)
);

CREATE INDEX IF NOT EXISTS idx_dynamic_5h_account_quota_history_sampled_at
    ON dynamic_5h_account_quota_history (sampled_at);
