-- 分组流量：按天（服务器时区）、按分组累计；group_key 是分组 ID，配置里找不到的分组记作 name:<名称>
CREATE TABLE group_traffic (
  day       TEXT    NOT NULL,
  group_key TEXT    NOT NULL,
  name      TEXT    NOT NULL,
  upload    INTEGER NOT NULL,
  download  INTEGER NOT NULL,
  PRIMARY KEY (day, group_key)
);
