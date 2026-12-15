/* 返工单记录来源问题件号：总检/线检按件返工时每件只生成一张返工单，复检按件且同一件只做一次复检。 */
ALTER TABLE rework_order ADD COLUMN IF NOT EXISTS piece_no TEXT;
COMMENT ON COLUMN rework_order.piece_no IS '来源问题件号（按件返工/复检用，同一检验单同一问题件只复检一次）';
CREATE INDEX IF NOT EXISTS ix_rework_order_piece ON rework_order(tenant_id,inspection_id,piece_no);
