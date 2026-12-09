-- 导出链接单独分流（决策 D59）：额外规则（JSON 数组，排在主规则前面）和兜底 MATCH 目标（空表示沿用主规则）
ALTER TABLE export_links ADD COLUMN rules TEXT NOT NULL DEFAULT '[]';
ALTER TABLE export_links ADD COLUMN match_target TEXT NOT NULL DEFAULT '';
