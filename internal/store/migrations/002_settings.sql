-- 键值设置：管理密码哈希、内核 secret 等
CREATE TABLE settings (
  key   TEXT PRIMARY KEY,
  value TEXT NOT NULL
);
