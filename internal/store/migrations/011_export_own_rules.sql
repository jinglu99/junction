-- 导出链接用独立规则（决策 D61）：不带主规则，rules 是全部规则，match_target 是兜底
ALTER TABLE export_links ADD COLUMN own_rules INTEGER NOT NULL DEFAULT 0;
