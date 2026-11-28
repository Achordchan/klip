-- 站长在后台改过的套餐容量和备份保留天数。一个套餐一行，没有这一行的套餐用代码里的默认值（src/env.ts 的 DEFAULT_TIERS）。
-- tier 存小写的套餐名。在后台“恢复默认”就是删掉这一行。
CREATE TABLE IF NOT EXISTS tier_overrides (
  tier TEXT PRIMARY KEY CHECK (tier IN ('mini', 'plus', 'pro', 'ultra')),
  storage_limit_bytes INTEGER NOT NULL CHECK (storage_limit_bytes > 0),
  retention_days INTEGER NOT NULL CHECK (retention_days > 0),
  updated_at TEXT NOT NULL
);
