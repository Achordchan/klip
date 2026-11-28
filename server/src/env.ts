import type { UserStore } from "./user_store";

export interface Env {
  DB: D1Database;
  BUCKET: R2Bucket;
  USER: DurableObjectNamespace<UserStore>;
  ASSETS: Fetcher;

  AUTH_ISSUER: string;
  AUTH_AUDIENCE: string;
  AUTH_SIGNING_KEY: string;
  ADMIN_KEY: string;
  ADMIN_EMAIL: string;
  ADMIN_PASSWORD: string;

  SMTP_HOST: string;
  SMTP_PORT: string;
  SMTP_USER: string;
  SMTP_PASSWORD: string;
  SMTP_FROM: string;
  SMTP_FROM_NAME: string;
  SMTP_SSL: string;
  SMTP_STARTTLS: string;

  // blob 回收的时间（秒），不设就用默认值（见 user_store.ts）。BACKUP_RETENTION_SECONDS 只给测试用。
  BLOB_GC_GRACE_SECONDS?: string;
  BLOB_GC_DELAY_SECONDS?: string;
  BLOB_GC_DROP_HOLD_SECONDS?: string;
  BACKUP_RETENTION_SECONDS?: string;
  // 只给测试用：设成 1 时后台清空删完 manifest 就中断（模拟 DO 在这时重启），由下一次快照上传接着做完。
  TEST_INTERRUPT_RESET?: string;
}

export interface TierPolicy {
  name: string;
  retentionDays: number;
  storageLimitBytes: number;
}

export const MB = 1024 * 1024;
export const GB = 1024 * MB;

/** 各套餐的默认值。站长在后台改过的值存在 D1 的 tier_overrides 表里，优先于这里（见 db.loadTierPolicies）。 */
export const DEFAULT_TIERS: Readonly<Record<string, TierPolicy>> = {
  mini: { name: "Mini", retentionDays: 30, storageLimitBytes: 100 * MB },
  plus: { name: "Plus", retentionDays: 90, storageLimitBytes: 500 * MB },
  pro: { name: "Pro", retentionDays: 365, storageLimitBytes: 2 * GB },
  ultra: { name: "Ultra", retentionDays: 730, storageLimitBytes: 10 * GB },
};

/** 一次请求里用的全部套餐（默认值叠加后台改过的值），键是小写的套餐名。 */
export type TierPolicies = Readonly<Record<string, TierPolicy>>;

export const SUPPORTED_TIERS = ["Mini", "Plus", "Pro", "Ultra"];

/** 后台可以设的范围。 */
export const TIER_LIMITS = {
  minStorageLimitBytes: 1 * MB,
  maxStorageLimitBytes: 1024 * GB,
  minRetentionDays: 1,
  maxRetentionDays: 3650,
};

/** 小写的套餐名；不是这四个之一就是 null（只认自己的键，"constructor" 之类不会被当成套餐）。 */
export function tierKey(value: unknown): string | null {
  if (value === null || value === undefined) return null;
  const key = String(value).trim().toLowerCase();
  return Object.hasOwn(DEFAULT_TIERS, key) ? key : null;
}

export function normalizeTierName(value: unknown): string | null {
  const key = tierKey(value);
  return key === null ? null : DEFAULT_TIERS[key].name;
}

/** 按用户的套餐名取它的容量和保留天数。policies 要用这次请求读到的那份（db.loadTierPolicies）。 */
export function getTierPolicy(policies: TierPolicies, value: unknown): TierPolicy | null {
  const key = tierKey(value);
  return key === null ? null : policies[key] ?? null;
}

export function envFlag(value: string | undefined, fallback: boolean): boolean {
  if (value === undefined || value === "") return fallback;
  return ["1", "true", "yes", "on"].includes(value.trim().toLowerCase());
}
