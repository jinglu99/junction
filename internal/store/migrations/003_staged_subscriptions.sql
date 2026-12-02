-- 订阅预检暂存：保存新地址时写入，应用时写进内核的订阅缓存，丢弃修改时删除
CREATE TABLE staged_subscriptions (
  subscription_id TEXT PRIMARY KEY,
  url             TEXT    NOT NULL,
  content         BLOB    NOT NULL,
  filtered_count  INTEGER NOT NULL,
  fetched_at      INTEGER NOT NULL
);
