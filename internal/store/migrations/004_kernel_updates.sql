-- 内核更新历史：每次更新、回滚的结果
CREATE TABLE kernel_updates (
  id           INTEGER PRIMARY KEY,
  created_at   INTEGER NOT NULL,
  kernel       TEXT    NOT NULL,
  from_version TEXT    NOT NULL,
  to_version   TEXT    NOT NULL,
  result       TEXT    NOT NULL,
  message      TEXT    NOT NULL,
  duration_ms  INTEGER NOT NULL
);
