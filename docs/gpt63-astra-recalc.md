# GPT-6.3 Astra 價格調整與歷史用量回算

部署後，GPT-6.3 Astra 的預設 token 單價為 GPT-6.2 Astra 的三分之一。首次啟動完成資料庫遷移後，服務會在背景自動回算啟動時已入庫的 GPT-6.3 Astra 用量，包含系統識別的日期版本與別名。健康檢查和 API 可照常服務。

回算使用既有計價邏輯與當前渠道、分組價卡，並沿用歷史紀錄的有效倍率、服務層級和長上下文標記。搜尋等非 token 附加費沿用歷史金額。歷史紀錄以模型映射和費用分項判定實際計價模型。若資訊不足以區分兩個模型，該筆列入 `rows_ambiguous_billing_model`。帳號費用統計中獨立計價的金額沿用原紀錄。

回算把舊、新 `ActualCost` 的正差額扣回訂閱使用量。日、週、月各自比對週期起點，僅扣回仍在當期的用量，最低扣至零。已重置的週期及尚未設定起點的週期不計入扣回金額。餘額計費或缺少訂閱的紀錄只更新費用明細。重算後金額較高的紀錄維持原費用。每個有扣回金額的訂閱都會留下「GPT-6.3 Astra 價格調整，減少訂閱已用量」稽核紀錄。

## 部署日誌

- `gpt63_astra_price_recalc_started` 與 `gpt63_astra_price_recalc_batch` 顯示開始位置及已提交的批次進度。
- `gpt63_astra_price_recalc_completed` 顯示掃描、修正、訂閱調整與排除筆數，以及各週期實際扣回的金額。`usage_reduced_usd` 以每筆用量扣回最多的週期計算一次。
- `gpt63_astra_price_recalc_failed` 顯示失敗原因。下次啟動會從最後提交的批次接續。
- `gpt63_astra_price_recalc_skipped` 表示同一個資料庫已完成回算。`gpt63_astra_price_recalc_in_progress` 表示已有另一個執行個體處理。

資料庫以 `gpt63_astra_price_recalc_v1` 保存範圍、進度與完成時間。每批的費用明細、訂閱扣回和進度同一交易提交，因此重新啟動不會重複扣回。
