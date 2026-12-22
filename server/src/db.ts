// D1 上的账号、令牌、卡密、订阅与验证码。

import type { Env, TierPolicies, TierPolicy } from "./env";
import { DEFAULT_TIERS, getTierPolicy, normalizeTierName, tierKey } from "./env";
import { passwordHashSupported } from "./crypto";
import { DAY_MS, PASSWORD_CODE_DIGITS, PASSWORD_CODE_MAX_ATTEMPTS, PASSWORD_CODE_RESEND_COOLDOWN_SECONDS, PASSWORD_CODE_TTL_MINUTES, REFRESH_GRACE_DAYS, newId, normalizeEmail, nowIso, parseUtc, sha256Hex } from "./util";

export interface UserRow {
  id: string;
  email: string;
  password_hash: string;
  tier: string | null;
  storage_bytes: number;
}

const USER_COLUMNS = "id,email,password_hash,tier,storage_bytes";

export async function getUserByEmail(env: Env, email: string): Promise<UserRow | null> {
  return env.DB.prepare(`SELECT ${USER_COLUMNS} FROM users WHERE email=?`).bind(email).first<UserRow>();
}

export async function getUserById(env: Env, id: string): Promise<UserRow | null> {
  return env.DB.prepare(`SELECT ${USER_COLUMNS} FROM users WHERE id=?`).bind(id).first<UserRow>();
}

export async function resolveUser(env: Env, emailOrUserId: string): Promise<UserRow | null> {
  return (await getUserByEmail(env, normalizeEmail(emailOrUserId))) ?? (await getUserById(env, emailOrUserId));
}

export async function insertUser(env: Env, id: string, email: string, passwordHash: string): Promise<boolean> {
  const now = nowIso();
  try {
    await env.DB.prepare("INSERT INTO users (id,email,password_hash,tier,storage_bytes,created_at,updated_at) VALUES (?,?,?,NULL,0,?,?)")
      .bind(id, email, passwordHash, now, now)
      .run();
    return true;
  } catch (e) {
    if (String(e).includes("UNIQUE")) return false;
    throw e;
  }
}

export function updatePasswordStatements(env: Env, userId: string, passwordHash: string): D1PreparedStatement[] {
  const now = nowIso();
  return [
    env.DB.prepare("UPDATE users SET password_hash=?, updated_at=? WHERE id=?").bind(passwordHash, now, userId),
    env.DB.prepare("UPDATE refresh_tokens SET revoked_at=? WHERE user_id=? AND revoked_at IS NULL").bind(now, userId),
  ];
}

export async function updateUserTier(env: Env, userId: string, tier: string | null): Promise<void> {
  await env.DB.prepare("UPDATE users SET tier=?, updated_at=? WHERE id=?").bind(tier, nowIso(), userId).run();
}

export async function setStorageBytes(env: Env, userId: string, bytes: number): Promise<void> {
  await env.DB.prepare("UPDATE users SET storage_bytes=? WHERE id=?").bind(bytes, userId).run();
}

// ---- 刷新令牌 ----

export async function insertRefreshToken(env: Env, tokenHash: string, userId: string, expiresAt: string): Promise<void> {
  await env.DB.prepare("INSERT INTO refresh_tokens (token_hash,user_id,expires_at,created_at,revoked_at) VALUES (?,?,?,?,NULL)")
    .bind(tokenHash, userId, expiresAt, nowIso())
    .run();
}

/**
 * 登录时发刷新令牌：只在用户的密码哈希仍是刚才验证过的那个时才插入。
 * 验证和插入之间如果密码被改了（改密码会同时作废全部令牌），这里就插不进去，
 * 旧密码换不到一个能活过改密码的令牌。返回是否插入成功。
 */
export async function insertRefreshTokenIfPassword(env: Env, tokenHash: string, userId: string, expiresAt: string, passwordHash: string): Promise<boolean> {
  const r = await env.DB.prepare(
    "INSERT INTO refresh_tokens (token_hash,user_id,expires_at,created_at,revoked_at) SELECT ?, id, ?, ?, NULL FROM users WHERE id=? AND password_hash=?",
  )
    .bind(tokenHash, expiresAt, nowIso(), userId, passwordHash)
    .run();
  return r.meta.changes === 1;
}

/**
 * 用旧的刷新令牌换一个新的：作废旧的和插入新的在同一个事务里（D1 的 batch），
 * 插入只在作废真的改到一行时生效。所以改密码时的“全部作废”不可能夹在两步中间，
 * 也不会让一个已被作废的令牌换出新令牌。返回令牌所属的用户；旧令牌无效时返回 null。
 *
 * 客户端可能没收到换来的新令牌（断网、休眠、退出），手里只剩旧的。所以换过的旧令牌在
 * REFRESH_GRACE_DAYS 天内还能再换，只要换出来的令牌一个都没用过；其中一个一用，
 * 就说明客户端收到了，它的兄弟令牌一起作废，旧令牌也不能再换。
 * 再换时不作废先前换出的令牌：迟到的重复请求不能让客户端手里那个失效。
 * 改密码会把换出来的令牌也作废，旧令牌随之不能再换。
 */
export async function rotateRefreshToken(env: Env, oldHash: string, newHash: string, expiresAt: string): Promise<{ id: string; email: string } | null> {
  const now = nowIso();
  const graceStart = new Date(Date.now() - REFRESH_GRACE_DAYS * DAY_MS).toISOString();
  const [, , , owner] = await env.DB.batch([
    env.DB.prepare(
      "UPDATE refresh_tokens SET revoked_at=COALESCE(revoked_at, ?) WHERE token_hash=? AND expires_at > ? AND (revoked_at IS NULL OR (revoked_at > ? " +
        "AND EXISTS (SELECT 1 FROM refresh_tokens c WHERE c.parent_hash = refresh_tokens.token_hash) " +
        "AND NOT EXISTS (SELECT 1 FROM refresh_tokens c WHERE c.parent_hash = refresh_tokens.token_hash AND c.revoked_at IS NOT NULL)))",
    ).bind(now, oldHash, now, graceStart),
    env.DB.prepare(
      "INSERT INTO refresh_tokens (token_hash,user_id,expires_at,created_at,revoked_at,parent_hash) " +
        "SELECT ?, r.user_id, ?, ?, NULL, r.token_hash FROM refresh_tokens r JOIN users u ON u.id = r.user_id WHERE r.token_hash=? AND changes() = 1",
    ).bind(newHash, expiresAt, now, oldHash),
    env.DB.prepare(
      "UPDATE refresh_tokens SET revoked_at=? WHERE revoked_at IS NULL AND parent_hash = (SELECT parent_hash FROM refresh_tokens WHERE token_hash=?) " +
        "AND EXISTS (SELECT 1 FROM refresh_tokens WHERE token_hash=?)",
    ).bind(now, oldHash, newHash),
    env.DB.prepare("SELECT u.id, u.email FROM refresh_tokens r JOIN users u ON u.id = r.user_id WHERE r.token_hash=?").bind(newHash),
  ]);
  return (owner.results[0] as { id: string; email: string } | undefined) ?? null;
}

// ---- 订阅与卡密 ----

export async function getSubscription(env: Env, userId: string): Promise<string | null> {
  const row = await env.DB.prepare("SELECT expires_at FROM subscriptions WHERE user_id=?").bind(userId).first<{ expires_at: string }>();
  return row?.expires_at ?? null;
}

export function isActive(expiresAt: string | null): boolean {
  return expiresAt !== null && parseUtc(expiresAt) > Date.now();
}

// 到期时间在 SQL 里从当前值算出来（没到期就接着加，过期了就从现在加），
// 这样两次延长同时发生也不会互相覆盖。格式和 toISOString() 一样。
const ISO = "'%Y-%m-%dT%H:%M:%fZ'";
const EXTENDED = (days: string) => `strftime(${ISO}, max(julianday(subscriptions.expires_at), julianday('now')) + ${days})`;
const FROM_NOW = (days: string) => `strftime(${ISO}, julianday('now') + ${days})`;

/** 后台加时：原子地把订阅延长 days 天。 */
export function extendSubscriptionStatement(env: Env, userId: string, days: number): D1PreparedStatement {
  const now = nowIso();
  return env.DB.prepare(
    `INSERT INTO subscriptions (user_id,expires_at,created_at,updated_at) VALUES (?, ${FROM_NOW("?")}, ?, ?) ` +
      `ON CONFLICT(user_id) DO UPDATE SET expires_at=${EXTENDED("?")}, updated_at=excluded.updated_at`,
  ).bind(userId, days, now, now, days);
}

/**
 * 兑换卡密：认领卡密和延长订阅在同一个事务里（D1 的 batch）。
 * 延长那条只在认领真的改到一行时生效（changes() = 1），所以同一张卡并发兑换
 * 只有一次成功；任何一步失败整体回滚，不会出现卡用掉了却没加时间。
 * 返回新的到期时间；卡不存在或已被用掉时返回 null。
 */
export async function redeemCard(env: Env, userId: string, code: string): Promise<string | null> {
  const now = nowIso();
  const [claim, , current] = await env.DB.batch([
    env.DB.prepare("UPDATE cards SET used_at=?, used_by=? WHERE code=? AND used_by IS NULL").bind(now, userId, code),
    env.DB.prepare(
      `INSERT INTO subscriptions (user_id,expires_at,created_at,updated_at) ` +
        `SELECT ?, ${FROM_NOW("c.duration_days")}, ?, ? FROM cards c WHERE c.code=? AND changes() = 1 ` +
        `ON CONFLICT(user_id) DO UPDATE SET expires_at=${EXTENDED("(SELECT duration_days FROM cards WHERE code=?)")}, updated_at=excluded.updated_at`,
    ).bind(userId, now, now, code, code),
    env.DB.prepare("SELECT expires_at FROM subscriptions WHERE user_id=?").bind(userId),
  ]);
  if (claim.meta.changes !== 1) return null;
  return (current.results[0] as { expires_at: string } | undefined)?.expires_at ?? null;
}

export function generateCardCode(): string {
  const bytes = crypto.getRandomValues(new Uint8Array(8));
  const code = [...bytes].map((b) => b.toString(16).padStart(2, "0")).join("").toUpperCase();
  return `${code.slice(0, 4)}-${code.slice(4, 8)}-${code.slice(8, 12)}-${code.slice(12, 16)}`;
}

// ---- 套餐（见 migrations/0003_tier_overrides.sql） ----

interface TierOverrideRow {
  tier: string;
  storage_limit_bytes: number;
  retention_days: number;
  updated_at: string;
}

async function readTierOverrides(env: Env): Promise<TierOverrideRow[]> {
  try {
    const { results } = await env.DB.prepare("SELECT tier,storage_limit_bytes,retention_days,updated_at FROM tier_overrides").all<TierOverrideRow>();
    return results;
  } catch (e) {
    // 只有“还没跑迁移、没有这张表”时才退回默认值（先部署了代码、后跑迁移的那一小段时间）。
    // 别的错误照抛：读失败时悄悄退回默认的保留天数，可能会把站长调长了保留期的备份提前删掉。
    if (String(e).includes("no such table")) return [];
    throw e;
  }
}

function applyOverrides(rows: TierOverrideRow[]): Record<string, TierPolicy> {
  const policies: Record<string, TierPolicy> = {};
  for (const [key, policy] of Object.entries(DEFAULT_TIERS)) policies[key] = { ...policy };
  for (const row of rows) {
    const key = tierKey(row.tier);
    if (key === null) continue;
    policies[key] = { name: DEFAULT_TIERS[key].name, storageLimitBytes: row.storage_limit_bytes, retentionDays: row.retention_days };
  }
  return policies;
}

/**
 * 这次请求要用的套餐：默认值叠加后台改过的值。一个请求只读一次，读到的同一份传给所有用到它的地方
 * （上传时 Worker 把算好的档位随请求交给 DO）。不跨请求缓存：Worker 有很多个实例，
 * 缓存会让改完之后有的请求用新值、有的用旧值。读的是一张最多四行的表，是 I/O，不占 CPU。
 */
export async function loadTierPolicies(env: Env): Promise<TierPolicies> {
  return applyOverrides(await readTierOverrides(env));
}

/** 后台的套餐列表：现在生效的值、默认值、是否改过。 */
export async function listTierSettings(env: Env) {
  const rows = await readTierOverrides(env);
  const policies = applyOverrides(rows);
  return Object.entries(DEFAULT_TIERS).map(([key, defaults]) => {
    const row = rows.find((r) => tierKey(r.tier) === key);
    return {
      tier: defaults.name,
      storageLimitBytes: policies[key].storageLimitBytes,
      retentionDays: policies[key].retentionDays,
      defaultStorageLimitBytes: defaults.storageLimitBytes,
      defaultRetentionDays: defaults.retentionDays,
      overridden: row !== undefined,
      updatedAt: row?.updated_at ?? null,
    };
  });
}

/** key 是 tierKey() 的结果。值已经由调用方校验过。 */
export async function setTierOverride(env: Env, key: string, storageLimitBytes: number, retentionDays: number): Promise<void> {
  await env.DB.prepare(
    "INSERT INTO tier_overrides (tier,storage_limit_bytes,retention_days,updated_at) VALUES (?,?,?,?) " +
      "ON CONFLICT(tier) DO UPDATE SET storage_limit_bytes=excluded.storage_limit_bytes, retention_days=excluded.retention_days, updated_at=excluded.updated_at",
  )
    .bind(key, storageLimitBytes, retentionDays, nowIso())
    .run();
}

export async function deleteTierOverride(env: Env, key: string): Promise<void> {
  await env.DB.prepare("DELETE FROM tier_overrides WHERE tier=?").bind(key).run();
}

// ---- 后台列表 ----

export function usageFields(policies: TierPolicies, tier: string | null, storageBytes: number) {
  const policy = getTierPolicy(policies, tier);
  return {
    storage_bytes: storageBytes,
    storage_limit_bytes: policy?.storageLimitBytes ?? null,
    retention_days: policy?.retentionDays ?? null,
    over_limit: policy !== null && storageBytes > policy.storageLimitBytes,
  };
}

export async function listUsers(env: Env) {
  const [policies, { results }] = await Promise.all([loadTierPolicies(env), env.DB.prepare(
    "SELECT u.id,u.email,u.tier,u.storage_bytes,u.created_at,u.updated_at,s.expires_at " +
      "FROM users u LEFT JOIN subscriptions s ON s.user_id=u.id ORDER BY u.created_at DESC",
  ).all<{ id: string; email: string; tier: string | null; storage_bytes: number; created_at: string; updated_at: string; expires_at: string | null }>()]);
  return results.map((r) => {
    const tier = normalizeTierName(r.tier);
    return { id: r.id, email: r.email, tier, created_at: r.created_at, updated_at: r.updated_at, expires_at: r.expires_at, ...usageFields(policies, tier, r.storage_bytes) };
  });
}

export async function listSubscriptions(env: Env) {
  const [policies, { results }] = await Promise.all([loadTierPolicies(env), env.DB.prepare(
    "SELECT s.user_id,u.email,u.tier,u.storage_bytes,s.expires_at,s.created_at,s.updated_at " +
      "FROM subscriptions s LEFT JOIN users u ON u.id=s.user_id ORDER BY s.updated_at DESC",
  ).all<{ user_id: string; email: string | null; tier: string | null; storage_bytes: number | null; expires_at: string; created_at: string; updated_at: string }>()]);
  return results.map((r) => {
    const tier = normalizeTierName(r.tier);
    return {
      user_id: r.user_id,
      email: r.email,
      tier,
      expires_at: r.expires_at,
      created_at: r.created_at,
      updated_at: r.updated_at,
      ...usageFields(policies, tier, r.storage_bytes ?? 0),
    };
  });
}

export async function listCards(env: Env) {
  const { results } = await env.DB.prepare("SELECT code,duration_days,used_by,used_at,created_at FROM cards ORDER BY created_at DESC").all();
  return results;
}

// ---- 改密码 / 找回密码的验证码 ----

export function hashPasswordCode(email: string, purpose: string, code: string): Promise<string> {
  return sha256Hex(`${normalizeEmail(email)}:${purpose}:${code.trim()}`);
}

export function generatePasswordCode(): string {
  const n = crypto.getRandomValues(new Uint32Array(1))[0] % 10 ** PASSWORD_CODE_DIGITS;
  return String(n).padStart(PASSWORD_CODE_DIGITS, "0");
}

export async function passwordCodeCooldown(env: Env, email: string, purpose: string): Promise<number> {
  const row = await env.DB.prepare(
    "SELECT created_at FROM password_verification_codes WHERE email=? AND purpose=? ORDER BY created_at DESC LIMIT 1",
  )
    .bind(normalizeEmail(email), purpose)
    .first<{ created_at: string }>();
  if (!row) return 0;
  const remaining = PASSWORD_CODE_RESEND_COOLDOWN_SECONDS - (Date.now() - parseUtc(row.created_at)) / 1000;
  return remaining <= 0 ? 0 : Math.max(1, Math.ceil(remaining));
}

/** 发新验证码：同一邮箱同一用途之前还没用的码一并作废，只有最新的这个有效。 */
export async function createPasswordCode(env: Env, email: string, purpose: string, code: string): Promise<string> {
  const id = newId();
  const now = Date.now();
  const nowText = new Date(now).toISOString();
  await env.DB.batch([
    env.DB.prepare("UPDATE password_verification_codes SET used_at=? WHERE email=? AND purpose=? AND used_at IS NULL").bind(nowText, normalizeEmail(email), purpose),
    env.DB.prepare(
      "INSERT INTO password_verification_codes (id,email,purpose,code_hash,expires_at,attempts,used_at,created_at) VALUES (?,?,?,?,?,0,NULL,?)",
    ).bind(id, normalizeEmail(email), purpose, await hashPasswordCode(email, purpose, code), new Date(now + PASSWORD_CODE_TTL_MINUTES * 60_000).toISOString(), nowText),
  ]);
  return id;
}

export async function deletePasswordCode(env: Env, id: string): Promise<void> {
  await env.DB.prepare("DELETE FROM password_verification_codes WHERE id=?").bind(id).run();
}

/**
 * 校验并消耗验证码。返回错误文字，成功为 null。
 * 并发安全：猜错的计数用 attempts = attempts + 1 原子累加，成功消耗用带条件的
 * UPDATE，只有真正把 used_at 从空改成有值的那个请求算成功。
 */
export async function verifyPasswordCode(env: Env, email: string, purpose: string, code: string): Promise<string | null> {
  const normalizedEmail = normalizeEmail(email);
  const normalizedCode = code.trim();
  // 只看最新的那个码，用过了就拒绝：不会退回去用更早的码。
  const row = await env.DB.prepare(
    "SELECT id,code_hash,expires_at,used_at FROM password_verification_codes " +
      "WHERE email=? AND purpose=? ORDER BY created_at DESC LIMIT 1",
  )
    .bind(normalizedEmail, purpose)
    .first<{ id: string; code_hash: string; expires_at: string; used_at: string | null }>();
  if (!row || row.used_at) return "invalid or expired code";

  const now = nowIso();
  const retire = () => env.DB.prepare("UPDATE password_verification_codes SET used_at=? WHERE id=? AND used_at IS NULL").bind(now, row.id).run();
  if (parseUtc(row.expires_at) <= Date.now()) {
    await retire();
    return "invalid or expired code";
  }

  const wellFormed = new RegExp(`^\\d{${PASSWORD_CODE_DIGITS}}$`).test(normalizedCode);
  if (wellFormed && (await hashPasswordCode(normalizedEmail, purpose, normalizedCode)) === row.code_hash) {
    const consumed = await env.DB.prepare(
      "UPDATE password_verification_codes SET used_at=? WHERE id=? AND used_at IS NULL AND attempts < ? AND expires_at > ?",
    )
      .bind(now, row.id, PASSWORD_CODE_MAX_ATTEMPTS, now)
      .run();
    return consumed.meta.changes === 1 ? null : "invalid or expired code";
  }

  const counted = await env.DB.prepare(
    "UPDATE password_verification_codes SET attempts = attempts + 1 WHERE id=? AND used_at IS NULL RETURNING attempts",
  )
    .bind(row.id)
    .first<{ attempts: number }>();
  if (counted && counted.attempts >= PASSWORD_CODE_MAX_ATTEMPTS) {
    await retire();
    return "too many code attempts";
  }
  return "invalid or expired code";
}

// ---- 后台管理员账号（见 migrations/0002_admin_account.sql） ----

export interface AdminAccountRow {
  login: string;
  password_hash: string;
  generation: string;
}

export interface AdminAuthState {
  account: AdminAccountRow | null;
  /** 后台令牌的纪元，见 migrations/0002_admin_account.sql。 */
  epoch: string;
}

/** 从没改过账号时的纪元。随机生成的纪元不会等于它。 */
export const INITIAL_ADMIN_TOKEN_EPOCH = "initial";

/** 账号和纪元在一个批次里读，两者是同一时刻的。 */
export async function getAdminAuthState(env: Env): Promise<AdminAuthState> {
  const [account, policy] = await env.DB.batch([
    env.DB.prepare("SELECT login,password_hash,generation FROM admin_account WHERE id=1"),
    env.DB.prepare("SELECT epoch FROM admin_token_policy WHERE id=1"),
  ]);
  return {
    account: (account.results[0] as AdminAccountRow | undefined) ?? null,
    epoch: (policy.results[0] as { epoch: string } | undefined)?.epoch ?? INITIAL_ADMIN_TOKEN_EPOCH,
  };
}

/**
 * 换成新的账号和密码（新的 generation），同时换一个新的令牌纪元。
 * expectedGeneration 是读到的 generation（还没有这一行时是 null）：期间别人先改了，就什么都不写，返回 false。
 * 两条语句在一个批次（事务）里，令牌策略只在账号真的写进去时才更新。
 */
export async function replaceAdminAccount(
  env: Env, expectedGeneration: string | null, login: string, passwordHash: string, generation: string, epoch: string,
): Promise<boolean> {
  const now = nowIso();
  const write = expectedGeneration === null
    ? env.DB.prepare("INSERT INTO admin_account (id,login,password_hash,generation,updated_at) VALUES (1,?,?,?,?) ON CONFLICT(id) DO NOTHING")
        .bind(login, passwordHash, generation, now)
    : env.DB.prepare("UPDATE admin_account SET login=?, password_hash=?, generation=?, updated_at=? WHERE id=1 AND generation=?")
        .bind(login, passwordHash, generation, now, expectedGeneration);
  const policy = env.DB.prepare(
    `INSERT INTO admin_token_policy (id,epoch) SELECT 1, ? WHERE EXISTS (SELECT 1 FROM admin_account WHERE id=1 AND generation=?)
     ON CONFLICT(id) DO UPDATE SET epoch=excluded.epoch`,
  ).bind(epoch, generation);
  const [result] = await env.DB.batch([write, policy]);
  return result.meta.changes === 1;
}

// ---- 从旧服务器迁移账号（后台的导入接口） ----

export interface ImportAccounts {
  users?: Array<Record<string, unknown>>;
  refreshTokens?: Array<Record<string, unknown>>;
  cards?: Array<Record<string, unknown>>;
  subscriptions?: Array<Record<string, unknown>>;
}

export interface ImportCount {
  inserted: number;
  skipped: number; // 已经在了（同一个主键或邮箱）
  invalid: number;
  /** 只有 users 有：密码哈希在这里验证不了的用户（邮箱）。照样导入，导入后要找回密码或由管理员重置。 */
  passwordResetNeeded?: string[];
}

/** 时间统一成本服务的写法（toISOString）：D1 里的过期时间按字符串比较，旧服务器写的是 Python 的 isoformat。 */
function importTime(value: unknown, optional: boolean): string | null | undefined {
  if (value === null || value === undefined || value === "") return optional ? null : undefined;
  if (typeof value !== "string") return undefined;
  const ms = Date.parse(value);
  return Number.isNaN(ms) ? undefined : new Date(ms).toISOString();
}

function importText(value: unknown, max: number): string | undefined {
  return typeof value === "string" && value.trim() !== "" && value.length <= max ? value.trim() : undefined;
}

/**
 * 把旧服务器的账号表原样写进 D1：用户（原 id、原密码哈希）、刷新令牌（原哈希）、卡密、订阅。
 * 一律 INSERT OR IGNORE，重复导入不改已有的行；格式不对的行不写，计入 invalid。验证码不迁。
 */
export async function importAccounts(env: Env, p: ImportAccounts): Promise<Record<keyof ImportAccounts, ImportCount>> {
  const out = {} as Record<keyof ImportAccounts, ImportCount>;
  const run = async (name: keyof ImportAccounts, rows: Array<Record<string, unknown>> | undefined, make: (r: Record<string, unknown>) => D1PreparedStatement | null) => {
    const count: ImportCount = { inserted: 0, skipped: 0, invalid: 0 };
    const statements: D1PreparedStatement[] = [];
    for (const r of rows ?? []) {
      const s = r && typeof r === "object" ? make(r) : null;
      if (s) statements.push(s);
      else count.invalid++;
    }
    for (let i = 0; i < statements.length; i += 50) {
      for (const result of await env.DB.batch(statements.slice(i, i + 50))) {
        if ((result.meta?.changes ?? 0) > 0) count.inserted++;
        else count.skipped++;
      }
    }
    out[name] = count;
  };
  const resetNeeded: string[] = [];
  await run("users", p.users, (r) => {
    const id = importText(r.id, 128);
    const email = importText(r.email, 320)?.toLowerCase();
    const hash = importText(r.password_hash, 1024);
    const tier = r.tier === null || r.tier === undefined || r.tier === "" ? null : importText(r.tier, 64);
    const created = importTime(r.created_at, false);
    const updated = importTime(r.updated_at, false);
    if (!id || !email || !hash || tier === undefined || !created || !updated) return null;
    if (!passwordHashSupported(hash)) resetNeeded.push(email);
    return env.DB.prepare("INSERT OR IGNORE INTO users (id,email,password_hash,tier,storage_bytes,created_at,updated_at) VALUES (?,?,?,?,0,?,?)").bind(
      id,
      email,
      hash,
      tier,
      created,
      updated,
    );
  });
  if (out.users) out.users.passwordResetNeeded = resetNeeded;
  await run("refreshTokens", p.refreshTokens, (r) => {
    const hash = typeof r.token_hash === "string" && /^[0-9a-f]{64}$/.test(r.token_hash) ? r.token_hash : undefined;
    const user = importText(r.user_id, 128);
    const expires = importTime(r.expires_at, false);
    const created = importTime(r.created_at, false);
    const revoked = importTime(r.revoked_at, true);
    if (!hash || !user || !expires || !created || revoked === undefined) return null;
    return env.DB.prepare("INSERT OR IGNORE INTO refresh_tokens (token_hash,user_id,expires_at,created_at,revoked_at) VALUES (?,?,?,?,?)").bind(
      hash,
      user,
      expires,
      created,
      revoked,
    );
  });
  await run("cards", p.cards, (r) => {
    const code = importText(r.code, 128);
    const days = typeof r.duration_days === "number" && Number.isInteger(r.duration_days) && r.duration_days > 0 ? r.duration_days : undefined;
    const created = importTime(r.created_at, false);
    const used = importTime(r.used_at, true);
    const usedBy = r.used_by === null || r.used_by === undefined || r.used_by === "" ? null : importText(r.used_by, 128);
    if (!code || !days || !created || used === undefined || usedBy === undefined) return null;
    return env.DB.prepare("INSERT OR IGNORE INTO cards (code,duration_days,created_at,used_at,used_by) VALUES (?,?,?,?,?)").bind(code, days, created, used, usedBy);
  });
  await run("subscriptions", p.subscriptions, (r) => {
    const user = importText(r.user_id, 128);
    const expires = importTime(r.expires_at, false);
    const created = importTime(r.created_at, false);
    const updated = importTime(r.updated_at, false);
    if (!user || !expires || !created || !updated) return null;
    return env.DB.prepare("INSERT OR IGNORE INTO subscriptions (user_id,expires_at,created_at,updated_at) VALUES (?,?,?,?)").bind(user, expires, created, updated);
  });
  return out;
}
