# 数据库表结构（SQLite）

```sql
-- 工作副本：整份快照存一行 JSON，规模小、读写简单、天然支持哈希和回滚
CREATE TABLE working (
  id            INTEGER PRIMARY KEY CHECK (id = 1),
  snapshot_json TEXT    NOT NULL,
  version       INTEGER NOT NULL           -- workingVersion，乐观锁
);

CREATE TABLE revisions (
  id              INTEGER PRIMARY KEY,
  created_at      INTEGER NOT NULL,
  message         TEXT    NOT NULL,
  snapshot_json   TEXT    NOT NULL,
  snapshot_hash   TEXT    NOT NULL,
  kernel          TEXT    NOT NULL,        -- 应用时的内核
  rendered_config TEXT    NOT NULL         -- 下发给内核的配置（含真实地址，只在服务端使用）
);

CREATE TABLE state (
  id                  INTEGER PRIMARY KEY CHECK (id = 1),
  applied_revision_id INTEGER NOT NULL REFERENCES revisions(id),
  auto_apply          INTEGER NOT NULL DEFAULT 0,
  kernel_active       TEXT    NOT NULL DEFAULT 'mihomo'
);

-- 订阅预检暂存（迁移 003；应用时写入 provider 缓存，丢弃时删除）
CREATE TABLE staged_subscriptions (
  subscription_id TEXT PRIMARY KEY,
  url             TEXT    NOT NULL,
  content         BLOB    NOT NULL,
  filtered_count  INTEGER NOT NULL,
  fetched_at      INTEGER NOT NULL
);

CREATE TABLE export_links (
  id                 TEXT PRIMARY KEY,
  name               TEXT    NOT NULL,
  token_hash         TEXT    NOT NULL UNIQUE,  -- 只存哈希；明文只在创建 / 重置时返回一次并加密存储供页面展示
  token_enc          BLOB    NOT NULL,
  include_tun        INTEGER NOT NULL DEFAULT 0,
  allow_public       INTEGER NOT NULL DEFAULT 0,
  created_at         INTEGER NOT NULL,
  last_fetched_at    INTEGER,
  fetch_count        INTEGER NOT NULL DEFAULT 0,
  public_fetch_count INTEGER NOT NULL DEFAULT 0,
  last_ip            TEXT,
  last_source        TEXT,                     -- lan | public
  via_inbound        TEXT NOT NULL DEFAULT '', -- 经家里哪个入站上网（D58，迁移 008）
  rules              TEXT NOT NULL DEFAULT '[]', -- 额外规则 JSON（D59，迁移 009）
  match_target       TEXT NOT NULL DEFAULT '', -- 兜底 MATCH 目标，空表示沿用主规则
  with_nodes         INTEGER NOT NULL DEFAULT 0, -- 经家里时同时带上订阅节点（D60，迁移 010）
  own_rules          INTEGER NOT NULL DEFAULT 0  -- 独立规则：不带主规则（D61，迁移 011）
);

CREATE TABLE settings (                       -- 公网访问、管理密码哈希、内核 secret、入站对外地址等键值
  key   TEXT PRIMARY KEY,
  value TEXT NOT NULL
);

CREATE TABLE kernel_updates (                 -- 内核更新历史
  id           INTEGER PRIMARY KEY,
  created_at   INTEGER NOT NULL,
  kernel       TEXT    NOT NULL,
  from_version TEXT    NOT NULL,              -- 更新前 current 指向的版本
  to_version   TEXT    NOT NULL,
  result       TEXT    NOT NULL,              -- updated | rolled_back | failed | installed
  message      TEXT    NOT NULL,
  duration_ms  INTEGER NOT NULL,
  source       TEXT    NOT NULL DEFAULT 'manual' -- manual | auto（迁移 005）
);

CREATE TABLE ban_list (                       -- 订阅端口的临时封禁
  ip         TEXT PRIMARY KEY,
  until      INTEGER NOT NULL,
  fail_count INTEGER NOT NULL
);

CREATE TABLE group_traffic (                  -- 分组流量（D50，迁移 007）：按天、按分组累计，保留 90 天
  day       TEXT    NOT NULL,                 -- 2026-12-05（服务器时区）
  group_key TEXT    NOT NULL,                 -- 分组 ID；name:<名称>（内核自带分组）、_none（未经分组）、_total（合计）
  name      TEXT    NOT NULL,                 -- 最后一次记下的名称
  upload    INTEGER NOT NULL,
  download  INTEGER NOT NULL,
  PRIMARY KEY (day, group_key)
);
```

- 工作副本以整份 JSON 存储，结构定义以 Go 的 `model.Snapshot` 为准（与前端 `web/src/types.ts` 保持一致）。
- 数据库文件权限 600。备份用 `GET /api/backup`（`Store.Export`：`VACUUM INTO` 生成一致快照，去掉本机的密码和内核 secret 后再压缩一遍，不留痕迹）；直接拷贝文件会带上这两项，也拿不到 WAL 里还没合并的内容。
- schema 变更用递增的迁移脚本（`internal/store/migrations/NNN_xxx.sql`），启动时自动执行。
