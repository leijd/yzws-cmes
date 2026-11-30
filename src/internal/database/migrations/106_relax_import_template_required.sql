-- 款号不再是模板级必填字段：纯工序字典模板不需要 product_code

UPDATE import_template
   SET required_columns = COALESCE((
         SELECT jsonb_agg(elem)
           FROM jsonb_array_elements(required_columns) AS elem
          WHERE elem <> '"product_code"'::jsonb
       ), '[]'::jsonb),
       updated_at = (extract(epoch FROM now()) * 1000)::bigint
 WHERE job_type = 'product_process_sheet'
   AND required_columns ? 'product_code';
