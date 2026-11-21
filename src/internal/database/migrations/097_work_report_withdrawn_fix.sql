-- 兼容历史库：旧库上的 work_report.review_status 检查约束名为 work_report_review_status_check1。
ALTER TABLE work_report DROP CONSTRAINT IF EXISTS work_report_review_status_check1;
