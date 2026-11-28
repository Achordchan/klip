// Klip 云同步后端入口。接口与旧版（nas-agent-py）保持一致，客户端无需改动。

import type { Env } from "./env";
import { SUPPORTED_TIERS, TIER_LIMITS, getTierPolicy, normalizeTierName, tierKey } from "./env";
import { type Claims, signJwt, verifyJwt } from "./crypto";
import * as db from "./db";
import { blobKey, manifestKey, MAX_CHECK_HASHES, MAX_DECLARED_REFS, UserStore } from "./user_store";
import { isEmailConfigured } from "./smtp";
import {
  ACCESS_TOKEN_HOURS,
  ADMIN_AUDIENCE,
  ADMIN_TOKEN_HOURS,
  DAY_MS,
  HOUR_MS,
  HttpFailure,
  PASSWORD_CODE_RESEND_COOLDOWN_SECONDS,
  REFRESH_TOKEN_DAYS,
  TOKEN_LEEWAY_SECONDS,
  asInt,
  base64UrlDecode,
  base64UrlEncode,
  clamp,
  errorJson,
  httpError,
  isValidEmail,
  json,
  newId,
  normalizeBlobSha256,
  normalizeEmail,
  nowIso,
  randomBytes,
  readJson,
  sha256Hex,
  sseEvent,
  str,
} from "./util";

export { UserStore };

const NAME_ID_CLAIM = "http://schemas.xmlsoap.org/ws/2005/05/identity/claims/nameidentifier";
const EMAIL_CLAIM = "http://schemas.xmlsoap.org/ws/2005/05/identity/claims/emailaddress";
const EVENTS_KEEPALIVE_MS = 20_000;
const BLOB_CHECK_BATCH = 2000;
// 一条推送连接最长保持多久。免费版 Worker 每个请求累计只有 10ms CPU，
// 心跳会一点点用掉它；到时间就正常结束，客户端会立刻重连（并顺带同步一次）。
const EVENTS_WINDOW_MS = 15 * 60_000;

type Ctx = ExecutionContext;
type Handler = (req: Request, env: Env, ctx: Ctx, params: string[]) => Promise<Response>;

function userStub(env: Env, userId: string) {
  return env.USER.get(env.USER.idFromName(userId));
}

// ---- 鉴权 ----

function bearer(request: Request): string | null {
  const value = (request.headers.get("Authorization") ?? "").trim();
  if (!value.toLowerCase().startsWith("bearer ")) return null;
  return value.slice(7).trim() || null;
}

async function requireUser(request: Request, env: Env): Promise<db.UserRow> {
  const token = bearer(request);
  if (!token) throw new HttpFailure(httpError(401));
  const claims = await verifyJwt(token, env.AUTH_SIGNING_KEY, { audience: env.AUTH_AUDIENCE, issuer: env.AUTH_ISSUER, leewaySeconds: TOKEN_LEEWAY_SECONDS });
  const userId = str(claims?.sub || claims?.[NAME_ID_CLAIM]).trim();
  if (!userId) throw new HttpFailure(httpError(401));
  const user = await db.getUserById(env, userId);
  if (!user) throw new HttpFailure(httpError(401));
  return user;
}

type AdminSession = { email: string; authType: string; accessTokenExpiresAt: string | null; usingPreset: boolean };

/** 管理员密码的哈希和校验放在这个 DO 里做（Worker 里 CPU 不够，见 README）。它不存任何东西。 */
function adminStub(env: Env) {
  return env.USER.get(env.USER.idFromName("klip-admin-account"));
}

/** 后台登录名：邮箱或任意不含空白的名字，不区分大小写。 */
function normalizeAdminLogin(value: unknown): string {
  return normalizeEmail(value);
}

function isValidAdminLogin(login: string): boolean {
  return login.length >= 1 && login.length <= 100 && !/[\s\x00-\x1f\x7f]/.test(login);
}

/** 预设账号（没有 admin_account 那一行）签发的令牌上的 generation。随机生成的 generation 不会等于它。 */
const PRESET_ADMIN_GENERATION = "preset";

async function requireAdmin(request: Request, env: Env): Promise<AdminSession> {
  const token = bearer(request);
  if (!token) throw new HttpFailure(httpError(401));
  const { account, epoch } = await db.getAdminAuthState(env);
  const adminLogin = account ? account.login : normalizeAdminLogin(env.ADMIN_EMAIL);
  if (env.ADMIN_KEY && token === env.ADMIN_KEY) {
    return { email: adminLogin || "admin", authType: "legacy-key", accessTokenExpiresAt: null, usingPreset: !account };
  }
  const claims = await verifyJwt(token, env.AUTH_SIGNING_KEY, { audience: ADMIN_AUDIENCE, issuer: env.AUTH_ISSUER, leewaySeconds: TOKEN_LEEWAY_SECONDS });
  if (!claims || str(claims.role).trim().toLowerCase() !== "admin") throw new HttpFailure(httpError(401));
  // 令牌要签给现在这个账号（generation 对得上），而且签发时核对密码读到的纪元就是现在的纪元。
  // 纪元管的是：找回密码删掉 admin_account 之后，改账号之前（包括和改账号同时）签发的旧令牌不会重新生效。
  if (claims.gen !== (account?.generation ?? PRESET_ADMIN_GENERATION)) throw new HttpFailure(httpError(401));
  if (claims.epoch !== epoch) throw new HttpFailure(httpError(401));
  const exp = typeof claims.exp === "number" ? new Date(claims.exp * 1000).toISOString() : null;
  return { email: adminLogin || "admin", authType: "password", accessTokenExpiresAt: exp, usingPreset: !account };
}

/** generation 和 epoch 都要用核对密码时一起读到的值，不能事后再读。 */
async function adminTokenFor(env: Env, login: string, generation: string, epoch: string) {
  const now = Date.now();
  const iat = Math.floor(now / 1000);
  const expires = now + ADMIN_TOKEN_HOURS * HOUR_MS;
  const accessToken = await signJwt(
    { sub: "admin", email: login, role: "admin", gen: generation, epoch, iss: env.AUTH_ISSUER, aud: ADMIN_AUDIENCE, nbf: iat, iat, exp: Math.floor(expires / 1000) },
    env.AUTH_SIGNING_KEY,
  );
  return { accessToken, accessTokenExpiresAt: new Date(expires).toISOString(), email: login };
}

/** 核对管理员登录名和密码。账号改过就按 D1 里的，没改过按 ADMIN_EMAIL / ADMIN_PASSWORD（预设账号）。 */
async function checkAdminCredentials(
  env: Env, login: string, password: string,
): Promise<{ ok: boolean; account: db.AdminAccountRow | null; epoch: string; configured: boolean }> {
  const { account, epoch } = await db.getAdminAuthState(env);
  if (account) {
    const ok = login === account.login && password !== "" && (await adminStub(env).verifyPassword(account.password_hash, password));
    return { ok, account, epoch, configured: true };
  }
  const presetLogin = normalizeAdminLogin(env.ADMIN_EMAIL);
  if (!presetLogin || !env.ADMIN_PASSWORD) return { ok: false, account: null, epoch, configured: false };
  return { ok: login === presetLogin && password === env.ADMIN_PASSWORD, account: null, epoch, configured: true };
}

async function accessTokenFor(env: Env, userId: string, email: string) {
  const now = Date.now();
  const iat = Math.floor(now / 1000);
  const accessExpires = now + ACCESS_TOKEN_HOURS * HOUR_MS;
  const claims: Claims = {
    sub: userId,
    email,
    [NAME_ID_CLAIM]: userId,
    [EMAIL_CLAIM]: email,
    iss: env.AUTH_ISSUER,
    aud: env.AUTH_AUDIENCE,
    nbf: iat,
    iat,
    exp: Math.floor(accessExpires / 1000),
    // 每个令牌各不相同（同一秒签发的也是），调用方标识（callerId）靠它区分设备。
    jti: base64UrlEncode(randomBytes(12)),
    // 精确到毫秒的签发时间（iat 只到秒），见 tokenIssuedMs。
    iat_ms: now,
  };
  return { accessToken: await signJwt(claims, env.AUTH_SIGNING_KEY), accessTokenExpiresAt: new Date(accessExpires).toISOString() };
}

function newRefreshToken() {
  return { token: base64UrlEncode(randomBytes(32)), expiresAt: new Date(Date.now() + REFRESH_TOKEN_DAYS * DAY_MS).toISOString() };
}

async function issueTokens(env: Env, userId: string, email: string) {
  const refreshToken = newRefreshToken();
  await db.insertRefreshToken(env, await sha256Hex(refreshToken.token), userId, refreshToken.expiresAt);
  const access = await accessTokenFor(env, userId, email);
  return { accessToken: access.accessToken, refreshToken: refreshToken.token, accessTokenExpiresAt: access.accessTokenExpiresAt, email, userId };
}

/**
 * 调用方标识：访问令牌的哈希（每台设备登录、刷新各拿各的令牌）。用来把一台旧客户端的“查缺失”和
 * 它随后的快照上传对上（见 UserStore.legacyUploadAllowed）。
 */
async function callerId(request: Request): Promise<string> {
  return (await sha256Hex(bearer(request) ?? "")).slice(0, 32);
}

/**
 * 访问令牌的签发时间（毫秒），以及它是不是这一版签发的（有 jti 和 iat_ms，各不相同）。
 * 更早签发的令牌，两台设备同一秒登录时可能一模一样，不能当作设备标识（见 UserStore.snapshotRefs）。
 * 令牌已经在 requireSync 里验过签名，这里只读它的声明。
 */
function tokenIssue(request: Request): { issuedMs: number; unique: boolean } {
  try {
    const payload = JSON.parse(new TextDecoder().decode(base64UrlDecode((bearer(request) ?? "").split(".")[1] ?? "")));
    if (typeof payload.iat_ms === "number" && typeof payload.jti === "string") return { issuedMs: payload.iat_ms, unique: true };
    return { issuedMs: typeof payload.iat === "number" ? payload.iat * 1000 : 0, unique: false };
  } catch {
    return { issuedMs: 0, unique: false };
  }
}

/** 订阅有效且分配了档位才能同步。只读的同步接口用不到容量，不读套餐设置。 */
async function requireSync(request: Request, env: Env) {
  const user = await requireUser(request, env);
  checkSyncAllowed(user, await db.getSubscription(env, user.id));
  return { user };
}

/** 上传用：另外带上这个用户套餐现在的容量和保留天数（和订阅一起读），随上传交给 DO。 */
async function requireUpload(request: Request, env: Env) {
  const user = await requireUser(request, env);
  const [expiresAt, policies] = await Promise.all([db.getSubscription(env, user.id), db.loadTierPolicies(env)]);
  checkSyncAllowed(user, expiresAt);
  const tier = getTierPolicy(policies, user.tier);
  if (!tier) throw new HttpFailure(json({ code: "tier_not_assigned", error: "tier not assigned" }, 403));
  return { user, tier };
}

function checkSyncAllowed(user: db.UserRow, expiresAt: string | null): void {
  if (!db.isActive(expiresAt)) {
    throw new HttpFailure(json({ code: "subscription_expired", error: "subscription expired" }, 403));
  }
  if (normalizeTierName(user.tier) === null) throw new HttpFailure(json({ code: "tier_not_assigned", error: "tier not assigned" }, 403));
}

// ---- 首页与健康检查 ----

const index: Handler = async () =>
  new Response(
    '<!doctype html><html><body style="font-family:system-ui;padding:24px"><h1>Klip Sync</h1><p><a href="/health">health</a> | <a href="/admin">admin</a></p></body></html>',
    { headers: { "Content-Type": "text/html; charset=utf-8" } },
  );

const health: Handler = async () => json({ ok: true });

// ---- 账号 ----

const register: Handler = async (req, env) => {
  const p = await readJson(req);
  if (!p) return errorJson(400, "invalid request");
  const email = normalizeEmail(p.email);
  const password = str(p.password);
  if (!isValidEmail(email)) return errorJson(400, "invalid email");
  if (password.length < 8) return errorJson(400, "password must be at least 8 characters");
  if (await db.getUserByEmail(env, email)) return errorJson(400, "email already registered");
  const userId = newId();
  const hash = await userStub(env, userId).hashPassword(password);
  if (!(await db.insertUser(env, userId, email, hash))) return errorJson(400, "email already registered");
  return json(await issueTokens(env, userId, email));
};

const login: Handler = async (req, env) => {
  const p = await readJson(req);
  if (!p) return errorJson(400, "invalid request");
  const user = await db.getUserByEmail(env, normalizeEmail(p.email));
  if (!user) return errorJson(400, "invalid email or password");
  if (!(await userStub(env, user.id).verifyPassword(user.password_hash, str(p.password)))) return errorJson(400, "invalid email or password");
  // 刷新令牌只在密码哈希没被改过时才发（验证期间密码被重置的话，这次登录作废）。
  const refreshToken = newRefreshToken();
  if (!(await db.insertRefreshTokenIfPassword(env, await sha256Hex(refreshToken.token), user.id, refreshToken.expiresAt, user.password_hash))) {
    return errorJson(400, "invalid email or password");
  }
  const access = await accessTokenFor(env, user.id, user.email);
  return json({ accessToken: access.accessToken, refreshToken: refreshToken.token, accessTokenExpiresAt: access.accessTokenExpiresAt, email: user.email, userId: user.id });
};

const refresh: Handler = async (req, env) => {
  const p = await readJson(req);
  const token = p?.refreshToken;
  if (typeof token !== "string" || !token.trim()) return errorJson(400, "missing refresh token");
  const fresh = newRefreshToken();
  const user = await db.rotateRefreshToken(env, await sha256Hex(token.trim()), await sha256Hex(fresh.token), fresh.expiresAt);
  if (!user) return httpError(401);
  const access = await accessTokenFor(env, user.id, user.email);
  return json({ accessToken: access.accessToken, refreshToken: fresh.token, accessTokenExpiresAt: access.accessTokenExpiresAt, email: user.email, userId: user.id });
};

const me: Handler = async (req, env) => {
  const user = await requireUser(req, env);
  return json({ id: user.id, email: user.email });
};

const passwordCode: Handler = async (req, env) => {
  const p = await readJson(req);
  if (!p) return errorJson(400, "invalid request");
  const purpose = str(p.purpose).trim().toLowerCase();
  if (purpose !== "reset" && purpose !== "change") return errorJson(400, "invalid purpose");

  let user: db.UserRow | null;
  let email: string;
  if (purpose === "change") {
    user = await requireUser(req, env);
    email = normalizeEmail(user.email);
  } else {
    email = normalizeEmail(p.email);
    if (!isValidEmail(email)) return errorJson(400, "invalid email");
    user = await db.getUserByEmail(env, email);
    if (!user) return json({ success: true, cooldownSeconds: PASSWORD_CODE_RESEND_COOLDOWN_SECONDS });
  }
  if (!isEmailConfigured(env)) return errorJson(503, "email service not configured");

  try {
    const r = await userStub(env, user.id).issuePasswordCode(email, purpose);
    return json({ success: true, cooldownSeconds: r.cooldownSeconds });
  } catch (e) {
    console.error("send password code failed", String(e));
    return errorJson(503, "failed to send email");
  }
};

async function setPassword(env: Env, userId: string, password: string): Promise<void> {
  const hash = await userStub(env, userId).hashPassword(password);
  await env.DB.batch(db.updatePasswordStatements(env, userId, hash));
}

const passwordReset: Handler = async (req, env) => {
  const p = await readJson(req);
  if (!p) return errorJson(400, "invalid request");
  const email = normalizeEmail(p.email);
  const code = str(p.code).trim();
  const newPassword = str(p.newPassword);
  if (!isValidEmail(email)) return errorJson(400, "invalid email");
  if (newPassword.length < 8) return errorJson(400, "password must be at least 8 characters");
  const user = await db.getUserByEmail(env, email);
  if (!user) return errorJson(400, "invalid or expired code");
  const error = await db.verifyPasswordCode(env, email, "reset", code);
  if (error) return errorJson(400, error);
  await setPassword(env, user.id, newPassword);
  return json({ success: true });
};

const passwordChange: Handler = async (req, env) => {
  const user = await requireUser(req, env);
  const p = await readJson(req);
  if (!p) return errorJson(400, "invalid request");
  const code = str(p.code).trim();
  const newPassword = str(p.newPassword);
  if (newPassword.length < 8) return errorJson(400, "password must be at least 8 characters");
  const error = await db.verifyPasswordCode(env, normalizeEmail(user.email), "change", code);
  if (error) return errorJson(400, error);
  await setPassword(env, user.id, newPassword);
  return json({ success: true });
};

// ---- 订阅 ----

const subscriptionStatus: Handler = async (req, env) => {
  const user = await requireUser(req, env);
  const [expiresAt, policies] = await Promise.all([db.getSubscription(env, user.id), db.loadTierPolicies(env)]);
  const tier = getTierPolicy(policies, user.tier);
  const storageBytes = user.storage_bytes ?? 0;
  return json({
    subscribed: db.isActive(expiresAt),
    expiresAt,
    tier: tier?.name ?? null,
    storageBytes,
    storageLimitBytes: tier?.storageLimitBytes ?? null,
    retentionDays: tier?.retentionDays ?? null,
    overLimit: tier !== null && storageBytes > tier.storageLimitBytes,
  });
};

const redeemCard: Handler = async (req, env) => {
  const user = await requireUser(req, env);
  const p = await readJson(req);
  const raw = p?.code;
  if (typeof raw !== "string" || !raw.trim()) return errorJson(400, "missing code");
  const code = raw.trim().toUpperCase();
  const expiresAt = await db.redeemCard(env, user.id, code);
  if (!expiresAt) return errorJson(400, "card not found or used");
  return json({ success: true, expiresAt });
};

// ---- 同步 ----

const syncManifest: Handler = async (req, env) => {
  const { user } = await requireSync(req, env);
  const obj = await env.BUCKET.get(manifestKey(user.id));
  if (!obj) return httpError(404);
  return new Response(obj.body, { headers: { "Content-Type": "application/json; charset=utf-8" } });
};

const syncSnapshotGet: Handler = async (req, env) => {
  const { user } = await requireSync(req, env);
  // 读到 manifest 之后、取文件之前，可能正好有新快照发布并把旧的清掉了：
  // 文件不见了就重新读 manifest 再取。
  let obj: R2ObjectBody | null = null;
  for (let attempt = 0; attempt < 3 && !obj; attempt++) {
    const key = (await env.BUCKET.head(manifestKey(user.id)))?.customMetadata?.snapshotKey;
    if (!key) return httpError(404);
    obj = await env.BUCKET.get(key);
  }
  if (!obj) return httpError(404);
  return new Response(obj.body, {
    headers: { "Content-Type": "application/octet-stream", "Content-Length": String(obj.size), "Content-Disposition": 'attachment; filename="snapshot.sqlite"' },
  });
};

function forwardUpload(req: Request, env: Env, userId: string, path: string, extra: Record<string, string> = {}): Promise<Response> {
  const headers = new Headers({ "x-klip-user": userId, ...extra });
  const encoding = req.headers.get("content-encoding");
  if (encoding) headers.set("content-encoding", encoding);
  // 上传快照时声明它引用的 blob（见 UserStore.checkBlobs）。
  const refs = req.headers.get("x-klip-blob-refs");
  if (refs !== null) headers.set("x-klip-blob-refs", refs);
  return userStub(env, userId).fetch(new Request(`https://user-store${path}`, { method: "PUT", headers, body: req.body }));
}

const syncSnapshotPut: Handler = async (req, env) => {
  const { user, tier } = await requireUpload(req, env);
  return forwardUpload(req, env, user.id, "/snapshot", { "x-klip-tier": JSON.stringify(tier), "x-klip-caller": await callerId(req),
    "x-klip-caller-issued-ms": String(tokenIssue(req).issuedMs),
    "x-klip-caller-unique": tokenIssue(req).unique ? "1" : "0",
  });
};

const syncBlobCheck: Handler = async (req, env) => {
  const { user } = await requireSync(req, env);
  const p = (await readJson(req)) ?? {};
  if (!Array.isArray(p.hashes)) return errorJson(400, "missing hashes");
  const hashes = [...new Set(p.hashes.map(normalizeBlobSha256).filter((h): h is string => h !== null))];
  // DO 的 RPC 参数和返回值各限 1 MiB：分批问（每批 2000 个哈希，约 140 KB）。
  // 这份列表同时是一条引用声明（见 UserStore.checkBlobs）：每批都记进同一条声明，最后一批时收成一份；
  // refsToken 由客户端在上传快照时带上，服务端据此核对存储代数、回收不再被引用的 blob。
  // 列表太长（收成一份放不下）时只标记为“超长”，快照按“引用未知”记账。
  if (!hashes.length) return json({ missing: [] });
  if (hashes.length > MAX_CHECK_HASHES) return json({ code: "blob_check_too_large", error: "too many hashes in one check" }, 413);
  const stub = userStub(env, user.id);
  const missing: string[] = [];
  const collect = hashes.length <= MAX_DECLARED_REFS;
  const caller = await callerId(req);
  let refsToken: string | null = null;
  for (let i = 0; i < hashes.length; i += BLOB_CHECK_BATCH) {
    const batch = hashes.slice(i, i + BLOB_CHECK_BATCH);
    const r = await stub.checkBlobs(batch, { token: refsToken, final: i + BLOB_CHECK_BATCH >= hashes.length, collect, caller });
    // 声明中途没了（不该发生）：前面几批的结论没人担保，整次作废，让客户端重来。
    if (r.refsToken === null) return json({ code: "blob_check_interrupted", error: "blob check was interrupted; check again" }, 409);
    missing.push(...r.missing);
    refsToken = r.refsToken;
  }
  return json({ missing, refsToken });
};

const syncBlobPut: Handler = async (req, env, _ctx, [raw]) => {
  const { user, tier } = await requireUpload(req, env);
  const sha = normalizeBlobSha256(raw);
  if (!sha) return errorJson(400, "invalid blob hash");
  return forwardUpload(req, env, user.id, `/blobs/${sha}`, { "x-klip-tier": JSON.stringify(tier) });
};

const syncBlobGet: Handler = async (req, env, _ctx, [raw]) => {
  const { user } = await requireSync(req, env);
  const sha = normalizeBlobSha256(raw);
  if (!sha) return errorJson(400, "invalid blob hash");
  const obj = await env.BUCKET.get(blobKey(user.id, sha));
  if (!obj) return httpError(404);
  return new Response(obj.body, { headers: { "Content-Type": "application/octet-stream", "Content-Length": String(obj.size) } });
};

const syncEvents: Handler = async (req, env, ctx) => {
  const { user } = await requireSync(req, env);
  const upstream = await userStub(env, user.id).fetch("https://user-store/events", { headers: { Upgrade: "websocket", "x-klip-user": user.id } });
  const ws = upstream.webSocket;
  if (!ws) return errorJson(502, "event channel unavailable");
  ws.accept();

  const { readable, writable } = new TransformStream<Uint8Array, Uint8Array>();
  const writer = writable.getWriter();
  const encoder = new TextEncoder();
  let closed = false;
  let wake: (() => void) | null = null;
  const finish = () => {
    if (closed) return;
    closed = true;
    try {
      ws.close(1000, "done");
    } catch {
      /* 已经关了 */
    }
    writer.close().catch(() => {});
    wake?.();
  };
  const send = (text: string) => {
    if (!closed) writer.write(encoder.encode(text)).catch(finish);
  };
  ws.addEventListener("message", (e) => send(typeof e.data === "string" ? e.data : ""));
  ws.addEventListener("close", finish);
  ws.addEventListener("error", finish);

  send(sseEvent("connected", { serverTime: nowIso() }));
  ctx.waitUntil(
    (async () => {
      const end = Date.now() + EVENTS_WINDOW_MS;
      while (!closed && Date.now() < end) {
        await new Promise<void>((resolve) => {
          wake = resolve;
          setTimeout(resolve, EVENTS_KEEPALIVE_MS);
        });
        send(": keepalive\n\n");
      }
      finish();
    })(),
  );

  return new Response(readable, {
    headers: { "Content-Type": "text/event-stream", "Cache-Control": "no-cache", Connection: "keep-alive", "X-Accel-Buffering": "no" },
  });
};

// ---- 后台 ----

const adminLogin: Handler = async (req, env) => {
  const p = await readJson(req);
  if (!p) return errorJson(400, "invalid request");
  const login = normalizeAdminLogin(p.email ?? p.login);
  const check = await checkAdminCredentials(env, login, str(p.password));
  if (!check.configured) return errorJson(503, "admin password login not configured");
  if (!check.ok) return httpError(401);
  return json({ ...(await adminTokenFor(env, login, check.account?.generation ?? PRESET_ADMIN_GENERATION, check.epoch)), usingPreset: !check.account });
};

/** 改后台登录名和密码：要输对当前密码。改完之后之前签发的后台令牌全部失效，响应里给一个新令牌。 */
const adminUpdateAccount: Handler = async (req, env) => {
  const session = await requireAdmin(req, env);
  const p = await readJson(req);
  if (!p) return errorJson(400, "invalid request");
  const newLogin = normalizeAdminLogin(p.newLogin);
  const newPassword = str(p.newPassword);
  if (!isValidAdminLogin(newLogin)) return errorJson(400, "invalid login");
  if (newPassword.length < 8) return errorJson(400, "password must be at least 8 characters");
  const check = await checkAdminCredentials(env, normalizeAdminLogin(session.email), str(p.currentPassword));
  if (!check.ok) return errorJson(400, "current password is incorrect");
  const hash = await adminStub(env).hashPassword(newPassword);
  const generation = base64UrlEncode(randomBytes(16));
  const epoch = base64UrlEncode(randomBytes(16));
  if (!(await db.replaceAdminAccount(env, check.account?.generation ?? null, newLogin, hash, generation, epoch))) {
    return errorJson(409, "admin account changed, please sign in again");
  }
  return json({ success: true, ...(await adminTokenFor(env, newLogin, generation, epoch)), usingPreset: false });
};

const adminMe: Handler = async (req, env) => json(await requireAdmin(req, env));

const adminUsers: Handler = async (req, env) => {
  await requireAdmin(req, env);
  return json({ users: await db.listUsers(env) });
};

const adminSubscriptions: Handler = async (req, env) => {
  await requireAdmin(req, env);
  return json({ subscriptions: await db.listSubscriptions(env) });
};

const adminCards: Handler = async (req, env) => {
  await requireAdmin(req, env);
  return json({ cards: await db.listCards(env) });
};

const adminGenerateCards: Handler = async (req, env) => {
  await requireAdmin(req, env);
  const p = (await readJson(req)) ?? {};
  const count = clamp(asInt(p.count, 1), 1, 100);
  const durationDays = clamp(asInt(p.durationDays, 30), 1, 3650);
  const codes = Array.from({ length: count }, db.generateCardCode);
  const now = nowIso();
  // 一条语句插入全部：免费版 D1 每次调用最多 50 条查询，batch 里的每条都算。
  await env.DB.prepare("INSERT INTO cards (code,duration_days,created_at) SELECT value, ?, ? FROM json_each(?)").bind(durationDays, now, JSON.stringify(codes)).run();
  return json({ codes, durationDays });
};

async function adminTarget(req: Request, env: Env): Promise<{ user: db.UserRow; p: Record<string, unknown> } | Response> {
  await requireAdmin(req, env);
  const p = await readJson(req);
  const key = str(p?.emailOrUserId).trim();
  if (!p || !key) return errorJson(400, "missing emailOrUserId");
  const user = await db.resolveUser(env, key);
  if (!user) return errorJson(400, "user not found");
  return { user, p };
}

const adminUpgrade: Handler = async (req, env) => {
  const t = await adminTarget(req, env);
  if (t instanceof Response) return t;
  const { user, p } = t;
  const durationDays = clamp(asInt(p.durationDays, 0), 0, 3650);
  const hasTier = p.tier !== null && p.tier !== undefined && str(p.tier).trim() !== "";
  const tier = normalizeTierName(p.tier);
  if (hasTier && tier === null) return json({ error: "invalid tier", supportedTiers: SUPPORTED_TIERS }, 400);
  if (durationDays <= 0 && !hasTier) return errorJson(400, "missing operation (durationDays or tier required)");

  const statements: D1PreparedStatement[] = [];
  if (durationDays > 0) statements.push(db.extendSubscriptionStatement(env, user.id, durationDays));
  if (hasTier) statements.push(env.DB.prepare("UPDATE users SET tier=?, updated_at=? WHERE id=?").bind(tier, nowIso(), user.id));
  statements.push(env.DB.prepare("SELECT expires_at FROM subscriptions WHERE user_id=?").bind(user.id));
  const results = await env.DB.batch(statements);
  const expiresAt = (results[results.length - 1].results[0] as { expires_at: string } | undefined)?.expires_at ?? null;
  return json({ success: true, expiresAt, email: user.email, userId: user.id, tier: tier ?? normalizeTierName(user.tier) });
};

const adminSetTier: Handler = async (req, env) => {
  const t = await adminTarget(req, env);
  if (t instanceof Response) return t;
  const { user, p } = t;
  const tier = normalizeTierName(p.tier);
  if (p.tier !== null && p.tier !== undefined && p.tier !== "" && tier === null) return json({ error: "invalid tier", supportedTiers: SUPPORTED_TIERS }, 400);
  const [, policies] = await Promise.all([db.updateUserTier(env, user.id, tier), db.loadTierPolicies(env)]);
  // 一并给出新套餐下的容量字段，后台不用等列表刷新就能显示对的上限和超额状态。
  return json({ success: true, userId: user.id, email: user.email, tier, ...db.usageFields(policies, tier, user.storage_bytes) });
};

const adminResetPassword: Handler = async (req, env) => {
  const t = await adminTarget(req, env);
  if (t instanceof Response) return t;
  const { user, p } = t;
  const newPassword = str(p.newPassword);
  if (newPassword.length < 8) return errorJson(400, "password must be at least 8 characters");
  await setPassword(env, user.id, newPassword);
  return json({ success: true, userId: user.id, email: user.email });
};

const adminResetStorage: Handler = async (req, env) => {
  const t = await adminTarget(req, env);
  if (t instanceof Response) return t;
  const { user } = t;
  const r = await userStub(env, user.id).resetStorage(user.id);
  return json({ success: true, userId: user.id, email: user.email, removedObjects: r.removedObjects });
};

// ---- 从旧服务器迁移（tools/migrate_nas_to_cf.py） ----

/** 账号表：用户、刷新令牌、卡密、订阅，原样写进 D1（见 db.importAccounts）。 */
const adminImportAccounts: Handler = async (req, env) => {
  await requireAdmin(req, env);
  const p = await readJson(req);
  if (!p) return errorJson(400, "invalid json");
  return json({ success: true, ...(await db.importAccounts(env, p as db.ImportAccounts)) });
};

/** 导入的数据属于已经导入的用户：先导账号，再导它的 blob 和快照。 */
async function importTarget(req: Request, env: Env, raw: string): Promise<db.UserRow | Response> {
  await requireAdmin(req, env);
  let id: string;
  try {
    id = decodeURIComponent(raw);
  } catch {
    return errorJson(400, "invalid user id");
  }
  return (await db.getUserById(env, id)) ?? errorJson(404, "user not found; import the accounts first");
}

function forwardImport(req: Request, env: Env, userId: string, path: string): Promise<Response> {
  const headers = new Headers({ "x-klip-user": userId });
  for (const [k, v] of req.headers) if (k === "content-encoding" || k.startsWith("x-klip-import-")) headers.set(k, v);
  return userStub(env, userId).fetch(new Request(`https://user-store${path}`, { method: "PUT", headers, body: req.body }));
}

const adminImportBlob: Handler = async (req, env, _ctx, [rawUser, rawSha]) => {
  const user = await importTarget(req, env, rawUser);
  if (user instanceof Response) return user;
  const sha = normalizeBlobSha256(rawSha);
  if (!sha) return errorJson(400, "invalid blob hash");
  return forwardImport(req, env, user.id, `/import/blobs/${sha}`);
};

/** 当前快照，带原版本号、更新时间和 sha256（请求头 x-klip-import-*，见 UserStore.importSnapshot）。 */
const adminImportSnapshot: Handler = async (req, env, _ctx, [rawUser]) => {
  const user = await importTarget(req, env, rawUser);
  if (user instanceof Response) return user;
  return forwardImport(req, env, user.id, "/import/snapshot");
};

// ---- 套餐 ----

const adminTiers: Handler = async (req, env) => {
  await requireAdmin(req, env);
  return json({ tiers: await db.listTierSettings(env), limits: TIER_LIMITS });
};

/** 改一个套餐的容量和保留天数：{ tier, storageLimitBytes, retentionDays }；恢复默认：{ tier, reset: true }。 */
const adminUpdateTier: Handler = async (req, env) => {
  await requireAdmin(req, env);
  const p = await readJson(req);
  if (!p) return errorJson(400, "invalid request");
  const key = tierKey(p.tier);
  if (key === null) return json({ error: "invalid tier", supportedTiers: SUPPORTED_TIERS }, 400);
  if (p.reset === true) {
    await db.deleteTierOverride(env, key);
  } else {
    const bytes = p.storageLimitBytes;
    const days = p.retentionDays;
    if (typeof bytes !== "number" || !Number.isSafeInteger(bytes) || bytes < TIER_LIMITS.minStorageLimitBytes || bytes > TIER_LIMITS.maxStorageLimitBytes) {
      return json({ error: "invalid storage limit", limits: TIER_LIMITS }, 400);
    }
    if (typeof days !== "number" || !Number.isSafeInteger(days) || days < TIER_LIMITS.minRetentionDays || days > TIER_LIMITS.maxRetentionDays) {
      return json({ error: "invalid retention days", limits: TIER_LIMITS }, 400);
    }
    await db.setTierOverride(env, key, bytes, days);
  }
  return json({ success: true, tiers: await db.listTierSettings(env) });
};

// ---- 路由表 ----

const ROUTES: Array<[string, RegExp, Handler]> = [
  ["GET", /^\/$/, index],
  ["GET", /^\/health$/, health],
  ["POST", /^\/auth\/register$/, register],
  ["POST", /^\/auth\/login$/, login],
  ["POST", /^\/auth\/refresh$/, refresh],
  ["GET", /^\/auth\/me$/, me],
  ["POST", /^\/auth\/password\/code$/, passwordCode],
  ["POST", /^\/auth\/password\/reset$/, passwordReset],
  ["POST", /^\/auth\/password\/change$/, passwordChange],
  ["GET", /^\/subscription\/status$/, subscriptionStatus],
  ["POST", /^\/card\/redeem$/, redeemCard],
  ["GET", /^\/sync\/manifest$/, syncManifest],
  ["GET", /^\/sync\/snapshot$/, syncSnapshotGet],
  ["PUT", /^\/sync\/snapshot$/, syncSnapshotPut],
  ["GET", /^\/sync\/events$/, syncEvents],
  ["POST", /^\/sync\/blobs\/check$/, syncBlobCheck],
  ["PUT", /^\/sync\/blobs\/([^/]+)$/, syncBlobPut],
  ["GET", /^\/sync\/blobs\/([^/]+)$/, syncBlobGet],
  ["POST", /^\/admin\/auth\/login$/, adminLogin],
  ["GET", /^\/admin\/auth\/me$/, adminMe],
  ["GET", /^\/admin\/users\/list$/, adminUsers],
  ["GET", /^\/admin\/subscriptions\/list$/, adminSubscriptions],
  ["GET", /^\/admin\/cards\/list$/, adminCards],
  ["POST", /^\/admin\/card\/generate$/, adminGenerateCards],
  ["POST", /^\/admin\/user\/upgrade$/, adminUpgrade],
  ["POST", /^\/admin\/user\/tier$/, adminSetTier],
  ["POST", /^\/admin\/user\/reset-password$/, adminResetPassword],
  ["POST", /^\/admin\/user\/reset-storage$/, adminResetStorage],
  ["POST", /^\/admin\/account$/, adminUpdateAccount],
  ["GET", /^\/admin\/tiers$/, adminTiers],
  ["POST", /^\/admin\/tiers$/, adminUpdateTier],
  ["POST", /^\/admin\/import\/accounts$/, adminImportAccounts],
  ["PUT", /^\/admin\/import\/users\/([^/]+)\/blobs\/([^/]+)$/, adminImportBlob],
  ["PUT", /^\/admin\/import\/users\/([^/]+)\/snapshot$/, adminImportSnapshot],
];

export default {
  async fetch(request: Request, env: Env, ctx: ExecutionContext): Promise<Response> {
    const path = new URL(request.url).pathname;
    let pathMatched = false;
    for (const [method, pattern, handler] of ROUTES) {
      const m = path.match(pattern);
      if (!m) continue;
      pathMatched = true;
      if (method !== request.method && !(method === "GET" && request.method === "HEAD")) continue;
      try {
        return await handler(request, env, ctx, m.slice(1).map(decodeURIComponent));
      } catch (e) {
        if (e instanceof HttpFailure) return e.response;
        console.error(request.method, path, e instanceof Error ? e.stack : String(e));
        return errorJson(500, "internal error");
      }
    }
    return httpError(pathMatched ? 405 : 404);
  },
} satisfies ExportedHandler<Env>;
