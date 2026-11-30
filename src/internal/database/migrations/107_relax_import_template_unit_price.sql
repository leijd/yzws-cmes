-- 工序单价不是必填项，导入时空白单价按 0 处理

UPDATE import_template
   SET required_columns = COALESCE((
         SELECT jsonb_agg(elem)
           FROM jsonb_array_elements(required_columns) AS elem
          WHERE elem <> '"unit_price"'::jsonb
       ), '[]'::jsonb),
       updated_at = (extract(epoch FROM now()) * 1000)::bigint
 WHERE job_type = 'product_process_sheet'
   AND required_columns ? 'unit_price';
