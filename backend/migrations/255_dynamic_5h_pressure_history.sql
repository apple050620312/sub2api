-- 號池壓力歷史：背景每分鐘紀錄一筆，供服務中心的壓力歷史圖表使用，保留 30 天
-- （由服務每小時刪除過期資料）。
-- Rollback: DROP TABLE IF EXISTS dynamic_5h_pressure_history;
CREATE TABLE IF NOT EXISTS dynamic_5h_pressure_history (
    sampled_at TIMESTAMPTZ PRIMARY KEY,
    pressure DOUBLE PRECISION NOT NULL,
    raw_pressure DOUBLE PRECISION NOT NULL,
    peak BOOLEAN NOT NULL,
    account_count INTEGER NOT NULL,
    blocked_account_count INTEGER NOT NULL,
    peak_threshold DOUBLE PRECISION NOT NULL,
    normal_threshold DOUBLE PRECISION NOT NULL
);
