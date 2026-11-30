-- 默认模板示例行不应包含表头，模板下载时会自动写入表头

UPDATE import_template
   SET sample_rows = sample_rows - 0,
       updated_at = (extract(epoch FROM now()) * 1000)::bigint
 WHERE code = 'PRODUCT_PROCESS_DEFAULT'
   AND jsonb_typeof(sample_rows) = 'array'
   AND jsonb_array_length(sample_rows) > 0
   AND sample_rows -> 0 ->> 0 = '查询码';
