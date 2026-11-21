-- 撤销的报工与驳回区分展示：work_report.review_status 增加 withdrawn。
ALTER TABLE work_report DROP CONSTRAINT IF EXISTS work_report_review_status_check;
ALTER TABLE work_report ADD CONSTRAINT work_report_review_status_check
  CHECK (review_status IN ('pending','approved','rejected','withdrawn'));
