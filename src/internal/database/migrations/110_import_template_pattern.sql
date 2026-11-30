-- 导入模板绑定输入文件模式，决定解析规则

ALTER TABLE import_template ADD COLUMN IF NOT EXISTS pattern_code TEXT NOT NULL DEFAULT 'grouped_by_product_code';
COMMENT ON COLUMN import_template.pattern_code IS '输入文件模式代码，决定数据行分组与继承规则';
