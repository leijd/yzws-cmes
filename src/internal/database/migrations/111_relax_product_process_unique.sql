-- 产品工序表导入允许同一产品内出现重复工序名与重复工序号：
-- Excel 中同一款号的不同部件（如马甲/裙子）常同时使用相同工序（分料、修剪线头等），
-- 且各自从 1 开始编号。原有两个唯一约束会阻止这类合法数据落地。
-- 节点级幂等仍由 ux_product_process_node_key 保证。
ALTER TABLE product_process DROP CONSTRAINT IF EXISTS product_process_tenant_id_product_id_product_version_proces_key;
ALTER TABLE product_process DROP CONSTRAINT IF EXISTS product_process_tenant_id_product_id_product_version_sequen_key;
