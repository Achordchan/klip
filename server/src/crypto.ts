// JWT（HS256）与密码哈希（ASP.NET Core Identity v3 格式）。
//
// JWT 签名很便宜，放在 Worker 里做；密码哈希每次要几十毫秒 CPU，
// 超过免费版 Worker 每个请求 10ms 的上限，只在 Durable Object 里调用。

import { base64UrlDecode, base64UrlEncode, utf8 } from "./util";

export type Claims = Record<string, unknown>;

async function hmacKey(secret: string): Promise<CryptoKey> {
  return crypto.subtle.importKey("raw", utf8(secret), { name: "HMAC", hash: "SHA-256" }, false, ["sign", "verify"]);
}

export async function signJwt(claims: Claims, secret: string): Promise<string> {
  const header = base64UrlEncode(utf8(JSON.stringify({ alg: "HS256", typ: "JWT" })));
  const payload = base64UrlEncode(utf8(JSON.stringify(claims)));
  const input = `${header}.${payload}`;
  const sig = await crypto.subtle.sign("HMAC", await hmacKey(secret), utf8(input));
  return `${input}.${base64UrlEncode(new Uint8Array(sig))}`;
}

/** 校验签名、aud、iss、exp、nbf（带容差）。不通过返回 null。 */
export async function verifyJwt(
  token: string,
  secret: string,
  expect: { audience: string; issuer: string; leewaySeconds: number },
): Promise<Claims | null> {
  const parts = token.split(".");
  if (parts.length !== 3) return null;
  try {
    const header = JSON.parse(new TextDecoder().decode(base64UrlDecode(parts[0]))) as Claims;
    if (header.alg !== "HS256") return null;
    const ok = await crypto.subtle.verify("HMAC", await hmacKey(secret), base64UrlDecode(parts[2]), utf8(`${parts[0]}.${parts[1]}`));
    if (!ok) return null;
    const claims = JSON.parse(new TextDecoder().decode(base64UrlDecode(parts[1]))) as Claims;
    const now = Math.floor(Date.now() / 1000);
    const leeway = expect.leewaySeconds;
    if (typeof claims.exp === "number" && claims.exp + leeway <= now) return null;
    if (typeof claims.nbf === "number" && claims.nbf - leeway > now) return null;
    if (typeof claims.iat === "number" && claims.iat - leeway > now) return null;
    if (claims.iss !== expect.issuer) return null;
    const aud = claims.aud;
    if (Array.isArray(aud) ? !aud.includes(expect.audience) : aud !== expect.audience) return null;
    return claims;
  } catch {
    return null;
  }
}

// ---- 密码哈希 ----
// 格式：0x01 | prf(u32 BE) | iter(u32 BE) | saltLen(u32 BE) | salt | subkey，整体 base64。
// prf：0 = SHA-1，1 = SHA-256，2 = SHA-512。

const PRF_HASH: Record<number, string> = { 0: "SHA-1", 1: "SHA-256", 2: "SHA-512" };
const DEFAULT_PRF = 2;
// workerd 的 PBKDF2 单次调用最多 100000 次迭代，而且迭代是在一次调用里完成的，没法拆开接着算。
// 所以迭代次数更高的哈希在这里验证不了。旧服务器生成的都是 100000 次，迁移脚本导入前会先检查；
// 万一有验证不了的，导入后这些用户要找回密码，或者由管理员在后台重置
// （POST /admin/user/reset-password），见 server/README.md。
const DEFAULT_ITERATIONS = 100_000;
const SALT_SIZE = 16;
const SUBKEY_LENGTH = 32;

async function pbkdf2(password: string, salt: Uint8Array, iterations: number, hash: string, length: number): Promise<Uint8Array> {
  const key = await crypto.subtle.importKey("raw", utf8(password), "PBKDF2", false, ["deriveBits"]);
  const bits = await crypto.subtle.deriveBits({ name: "PBKDF2", hash, salt, iterations }, key, length * 8);
  return new Uint8Array(bits);
}

function u32(view: DataView, offset: number): number {
  return view.getUint32(offset, false);
}

export async function hashPassword(password: string): Promise<string> {
  const salt = crypto.getRandomValues(new Uint8Array(SALT_SIZE));
  const subkey = await pbkdf2(password, salt, DEFAULT_ITERATIONS, PRF_HASH[DEFAULT_PRF], SUBKEY_LENGTH);
  const out = new Uint8Array(13 + salt.length + subkey.length);
  const view = new DataView(out.buffer);
  out[0] = 0x01;
  view.setUint32(1, DEFAULT_PRF, false);
  view.setUint32(5, DEFAULT_ITERATIONS, false);
  view.setUint32(9, salt.length, false);
  out.set(salt, 13);
  out.set(subkey, 13 + salt.length);
  let s = "";
  for (const b of out) s += String.fromCharCode(b);
  return btoa(s);
}

function timingSafeEqual(a: Uint8Array, b: Uint8Array): boolean {
  if (a.length !== b.length) return false;
  let diff = 0;
  for (let i = 0; i < a.length; i++) diff |= a[i] ^ b[i];
  return diff === 0;
}

type ParsedHash = { hash: string; iterations: number; salt: Uint8Array; expected: Uint8Array };

/**
 * 解析存下来的哈希。两种格式都认（和旧服务器 nas-agent-py 一样）：
 * - v3（0x01）：prf、迭代次数、盐长度写在里面；
 * - v2（0x00）：PBKDF2-SHA1、1000 次、16 字节盐、32 字节子密钥，共 49 字节。
 * 这里验证不了的（迭代次数超过 100000、未知 prf、长度不对）返回 null。
 */
function parseHash(stored: string): ParsedHash | null {
  let decoded: Uint8Array;
  try {
    decoded = Uint8Array.from(atob(stored), (c) => c.charCodeAt(0));
  } catch {
    return null;
  }
  if (decoded.length === 49 && decoded[0] === 0x00) {
    return { hash: "SHA-1", iterations: 1000, salt: decoded.slice(1, 17), expected: decoded.slice(17) };
  }
  if (decoded.length < 13 || decoded[0] !== 0x01) return null;
  const view = new DataView(decoded.buffer, decoded.byteOffset, decoded.byteLength);
  const prf = u32(view, 1);
  const iterations = u32(view, 5);
  const saltLength = u32(view, 9);
  const hash = PRF_HASH[prf];
  // 超过 100000 次的哈希验证不了（见 DEFAULT_ITERATIONS 的说明）。
  if (!hash || saltLength < 16 || iterations < 1 || iterations > DEFAULT_ITERATIONS) return null;
  if (decoded.length < 13 + saltLength + 16) return null;
  return { hash, iterations, salt: decoded.slice(13, 13 + saltLength), expected: decoded.slice(13 + saltLength) };
}

/** 这个哈希在这里能不能验证。导入账号时用它找出需要重设密码的用户。 */
export function passwordHashSupported(stored: string): boolean {
  return parseHash(stored) !== null;
}

/** 验证不了的哈希按密码错误处理。 */
export async function verifyPassword(stored: string, password: string): Promise<boolean> {
  const parsed = parseHash(stored);
  if (!parsed) return false;
  const actual = await pbkdf2(password, parsed.salt, parsed.iterations, parsed.hash, parsed.expected.length);
  return timingSafeEqual(parsed.expected, actual);
}
