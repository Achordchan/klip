-- 刷新令牌是由哪个旧令牌换来的。客户端没收到新令牌（断网、休眠、退出）时可以拿旧令牌再换一次，
-- 见 src/db.ts 的 rotateRefreshToken。登录发的令牌和升级前的令牌没有这个值。
ALTER TABLE refresh_tokens ADD COLUMN parent_hash TEXT;
CREATE INDEX IF NOT EXISTS idx_refresh_tokens_parent ON refresh_tokens (parent_hash);
