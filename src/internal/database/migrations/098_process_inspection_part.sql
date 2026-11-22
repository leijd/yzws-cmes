-- 过程巡检记录部位快照：数据库允许为空（可悬空）
ALTER TABLE process_inspection ADD COLUMN part_text TEXT;
