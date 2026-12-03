-- 导出链接与订阅端口临时封禁
CREATE TABLE export_links (
  id                 TEXT PRIMARY KEY,
  name               TEXT    NOT NULL,
  token_hash         TEXT    NOT NULL UNIQUE,
  token_enc          BLOB    NOT NULL,
  include_tun        INTEGER NOT NULL DEFAULT 0,
  allow_public       INTEGER NOT NULL DEFAULT 0,
  created_at         INTEGER NOT NULL,
  last_fetched_at    INTEGER NOT NULL DEFAULT 0,
  fetch_count        INTEGER NOT NULL DEFAULT 0,
  public_fetch_count INTEGER NOT NULL DEFAULT 0,
  last_ip            TEXT    NOT NULL DEFAULT '',
  last_source        TEXT    NOT NULL DEFAULT ''
);

CREATE TABLE ban_list (
  ip         TEXT PRIMARY KEY,
  until      INTEGER NOT NULL,
  fail_count INTEGER NOT NULL
);
