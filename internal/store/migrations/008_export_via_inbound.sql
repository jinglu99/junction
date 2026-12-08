-- 导出链接可以指定经家里的某个入站上网（决策 D53）；空表示照常导出订阅节点
ALTER TABLE export_links ADD COLUMN via_inbound TEXT NOT NULL DEFAULT '';
