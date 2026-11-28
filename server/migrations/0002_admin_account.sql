-- 后台管理员账号。只有一行（id = 1）：在后台改过账号或密码之后才会有，
-- 没有这一行时用 ADMIN_EMAIL / ADMIN_PASSWORD 登录（预设账号）。
-- version 每改一次加一，签进后台令牌；改完之后旧令牌全部失效。
CREATE TABLE IF NOT EXISTS admin_account (
  id INTEGER PRIMARY KEY CHECK (id = 1),
  login TEXT NOT NULL,
  password_hash TEXT NOT NULL,
  version INTEGER NOT NULL,
  updated_at TEXT NOT NULL
);
