-- 经家里上网时是否同时带上订阅节点（决策 D60）
ALTER TABLE export_links ADD COLUMN with_nodes INTEGER NOT NULL DEFAULT 0;
