-- 102_employee_skill_defaults.sql（2026-11-24 测试缺陷修复 D-02 续）
-- employee_skill.skill_level 为 NOT NULL 且无默认值，建档写入专长时 23502。
-- 设计 4.8 中熟练度为可选属性：补默认值，建档未指定时落 skilled。
ALTER TABLE employee_skill ALTER COLUMN skill_level SET DEFAULT 'skilled';
UPDATE employee_skill SET skill_level = 'skilled' WHERE skill_level IS NULL;
