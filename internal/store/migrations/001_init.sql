-- 工作副本：整份快照存一行 JSON
CREATE TABLE working (
  id            INTEGER PRIMARY KEY CHECK (id = 1),
  snapshot_json TEXT    NOT NULL,
  version       INTEGER NOT NULL
);

CREATE TABLE revisions (
  id              INTEGER PRIMARY KEY,
  created_at      INTEGER NOT NULL,
  message         TEXT    NOT NULL,
  snapshot_json   TEXT    NOT NULL,
  snapshot_hash   TEXT    NOT NULL,
  kernel          TEXT    NOT NULL,
  rendered_config TEXT    NOT NULL
);

CREATE TABLE state (
  id                  INTEGER PRIMARY KEY CHECK (id = 1),
  applied_revision_id INTEGER NOT NULL REFERENCES revisions(id),
  auto_apply          INTEGER NOT NULL DEFAULT 0,
  kernel_active       TEXT    NOT NULL DEFAULT 'mihomo'
);
