-- 號池壓力歷史加入號池總覽的 5 小時與 7 天平均用量（百分比），供服務中心的號池用量歷史圖表使用。
-- 舊資料沒有這兩個值，保持 NULL。
-- Rollback: ALTER TABLE dynamic_5h_pressure_history DROP COLUMN IF EXISTS pool_5h_used_percent, DROP COLUMN IF EXISTS pool_7d_used_percent;
ALTER TABLE dynamic_5h_pressure_history
    ADD COLUMN IF NOT EXISTS pool_5h_used_percent DOUBLE PRECISION,
    ADD COLUMN IF NOT EXISTS pool_7d_used_percent DOUBLE PRECISION;
