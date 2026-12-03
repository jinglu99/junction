-- 更新历史区分手动和自动：manual | auto
ALTER TABLE kernel_updates ADD COLUMN source TEXT NOT NULL DEFAULT 'manual';
