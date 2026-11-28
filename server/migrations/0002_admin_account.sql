-- 后台管理员账号。只有一行（id = 1）：在后台改过账号或密码之后才会有，
-- 没有这一行时用 ADMIN_EMAIL / ADMIN_PASSWORD 登录（预设账号）。
-- generation 是每次修改时新生成的随机串，签进后台令牌：令牌上的和这里的对不上就作废。
CREATE TABLE IF NOT EXISTS admin_account (
  id INTEGER PRIMARY KEY CHECK (id = 1),
  login TEXT NOT NULL,
  password_hash TEXT NOT NULL,
  generation TEXT NOT NULL,
  updated_at TEXT NOT NULL
);

-- 后台令牌的纪元：每次改账号时换成新的随机串。登录时把核对密码那一刻读到的纪元签进令牌，
-- 令牌上的纪元和这里的对不上就作废（从没改过账号时没有这一行，纪元算 "initial"）。
-- 和 admin_account 分开放：找回密码时删掉 admin_account 那一行，这里不动，
-- 改账号之前签发的旧令牌（包括预设账号的）不会因此重新生效。
CREATE TABLE IF NOT EXISTS admin_token_policy (
  id INTEGER PRIMARY KEY CHECK (id = 1),
  epoch TEXT NOT NULL
);
