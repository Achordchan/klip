const STORAGE = {
  token: "maccy_admin_token",
  email: "maccy_admin_email",
  theme: "maccy_admin_theme"
};

const state = {
  view: "users",
  users: [],
  cards: [],
  tiers: [],
  tierLimits: null,
  tierPending: false,
  auth: null,
  loaded: { users: false, cards: false, tiers: false },
  filter: "all",
  search: "",
  selectedId: null,
  cardFilter: "all",
  newCodes: [],
  // 每个列表的请求序号和“本地改动”序号：只有最后发出、而且发出之后本地没有再改过的那次刷新才会写回，
  // 晚到的旧响应不会盖掉更新的状态（每次改动之后都会再刷新一次，最终一定和服务端对上）。
  seq: { users: { load: 0, mutation: 0 }, cards: { load: 0, mutation: 0 }, tiers: { load: 0, mutation: 0 } }
};

function beginLoad(list) {
  const s = state.seq[list];
  s.load += 1;
  return { load: s.load, mutation: s.mutation };
}

function isCurrentLoad(list, ticket) {
  const s = state.seq[list];
  return ticket.load === s.load && ticket.mutation === s.mutation;
}

function markMutated(list) {
  state.seq[list].mutation += 1;
}

const $ = (id) => document.getElementById(id);

// ---- 工具 ----

function toast(message, kind = "ok") {
  const el = $("toast");
  el.textContent = message;
  el.classList.toggle("error", kind === "error");
  el.classList.add("show");
  clearTimeout(toast.timer);
  toast.timer = setTimeout(() => el.classList.remove("show"), kind === "error" ? 4200 : 2600);
}

function escapeHtml(value) {
  return String(value ?? "")
    .replaceAll("&", "&amp;")
    .replaceAll("<", "&lt;")
    .replaceAll(">", "&gt;")
    .replaceAll("\"", "&quot;")
    .replaceAll("'", "&#39;");
}

function formatBytes(bytes) {
  const value = Number(bytes || 0);
  if (!Number.isFinite(value) || value <= 0) return "0 B";
  const units = ["B", "KB", "MB", "GB", "TB"];
  let size = value;
  let index = 0;
  while (size >= 1024 && index < units.length - 1) {
    size /= 1024;
    index += 1;
  }
  const text = size >= 10 || index === 0 ? size.toFixed(0) : size.toFixed(1).replace(/\.0$/, "");
  return `${text} ${units[index]}`;
}

function formatDate(value) {
  if (!value) return "";
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) return String(value);
  const pad = (n) => String(n).padStart(2, "0");
  return `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())}`;
}

function formatDateTime(value) {
  if (!value) return "";
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) return String(value);
  const pad = (n) => String(n).padStart(2, "0");
  return `${formatDate(value)} ${pad(date.getHours())}:${pad(date.getMinutes())}`;
}

function daysUntil(value) {
  if (!value) return null;
  const time = new Date(value).getTime();
  if (!Number.isFinite(time)) return null;
  return Math.ceil((time - Date.now()) / 86400000);
}

async function withBusy(button, task) {
  if (!button || button.classList.contains("is-busy")) return;
  button.classList.add("is-busy");
  button.disabled = true;
  try {
    return await task();
  } finally {
    button.classList.remove("is-busy");
    button.disabled = false;
  }
}

// ---- 接口 ----

function getToken() {
  return (localStorage.getItem(STORAGE.token) || "").trim();
}

function setToken(token, email) {
  localStorage.setItem(STORAGE.token, token);
  if (email) localStorage.setItem(STORAGE.email, email);
}

function clearToken() {
  localStorage.removeItem(STORAGE.token);
  localStorage.removeItem(STORAGE.email);
}

async function readJson(response) {
  try {
    return await response.json();
  } catch {
    return {};
  }
}

class Unauthorized extends Error {}

const API_ERRORS = {
  "user not found": "找不到这个用户",
  "password must be at least 8 characters": "密码至少需要 8 位",
  "invalid tier": "套餐不对",
  "current password is incorrect": "当前密码不对",
  "invalid login": "账号不能为空，不能有空格，最长 100 个字符",
  "admin account changed, please sign in again": "账号刚被别处改过，请重新登录",
  "invalid storage limit": "容量要在 1 MB 到 1024 GB 之间",
  "invalid retention days": "保留天数要在 1 到 3650 之间"
};

async function api(path, body) {
  const headers = new Headers();
  const token = getToken();
  if (token) headers.set("Authorization", `Bearer ${token}`);
  const options = { headers };
  if (body !== undefined) {
    options.method = "POST";
    options.body = JSON.stringify(body);
    headers.set("Content-Type", "application/json");
  }
  const response = await fetch(path, options);
  if (response.status === 401) {
    // 只有现在这个令牌被拒才退出登录。请求发出后令牌已经换过（比如刚改了账号密码），
    // 旧令牌被拒是预料之中的，不能因此清掉新令牌。
    if (getToken() === token) {
      clearToken();
      showLogin("登录已失效，请重新登录");
    }
    throw new Unauthorized();
  }
  const data = await readJson(response);
  if (!response.ok) {
    const message = response.status === 404 ? "找不到这个用户" : (API_ERRORS[data.error] || data.error || `请求失败（${response.status}）`);
    throw new Error(message);
  }
  return data;
}

function handleError(error) {
  if (error instanceof Unauthorized) return;
  toast(error instanceof Error ? error.message : String(error || "请求失败"), "error");
}

// ---- 数据 ----

async function loadAuth() {
  const token = getToken();
  const auth = await api("/admin/auth/me");
  // 请求期间改过账号密码（令牌换了），这份旧身份就不要了。
  if (getToken() !== token) return;
  state.auth = auth;
  renderAdmin();
}

async function loadUsers() {
  const ticket = beginLoad("users");
  const data = await api("/admin/users/list");
  if (!isCurrentLoad("users", ticket)) return;
  state.users = Array.isArray(data.users) ? data.users : [];
  state.loaded.users = true;
  renderUsers();
  renderTierUsers();
}

async function loadCards() {
  const ticket = beginLoad("cards");
  const data = await api("/admin/cards/list");
  if (!isCurrentLoad("cards", ticket)) return;
  state.cards = Array.isArray(data.cards) ? data.cards : [];
  state.loaded.cards = true;
  renderCards();
}

async function loadTiers() {
  const ticket = beginLoad("tiers");
  const data = await api("/admin/tiers");
  if (!isCurrentLoad("tiers", ticket)) return;
  setTiers(data.tiers);
  if (data.limits) state.tierLimits = data.limits;
  state.loaded.tiers = true;
  renderTiers();
}

async function loadAll() {
  await Promise.all([loadAuth(), loadUsers(), loadCards(), loadTiers()]);
}

/** 改完之后在后台对一次服务端的数据，不挡住界面。 */
function syncInBackground(loader) {
  loader().catch(handleError);
}

// ---- 用户 ----

function usageRatio(user) {
  const limit = Number(user.storage_limit_bytes || 0);
  if (limit <= 0) return 0;
  return Number(user.storage_bytes || 0) / limit;
}

function userStatus(user) {
  if (!user.tier) return { text: "未分配套餐", cls: "warn", attention: true };
  const left = daysUntil(user.expires_at);
  if (left === null) return { text: "未开通", cls: "warn", attention: true };
  if (left <= 0) return { text: "已过期", cls: "danger", attention: true };
  if (user.over_limit) return { text: "已超额", cls: "danger", attention: true };
  if (usageRatio(user) >= 0.85) return { text: "接近上限", cls: "warn", attention: true };
  if (left <= 7) return { text: "即将到期", cls: "warn", attention: true };
  return { text: "正常", cls: "ok", attention: false };
}

/** 订阅有效：有套餐且没过期。和“需处理”可以同时成立（比如快到期、快满了）。 */
function userValid(user) {
  const left = daysUntil(user.expires_at);
  return Boolean(user.tier) && left !== null && left > 0;
}

function usageBarClass(ratio) {
  if (ratio >= 1) return "usage-bar full";
  if (ratio >= 0.85) return "usage-bar high";
  return "usage-bar";
}

function usageText(user) {
  const used = formatBytes(user.storage_bytes);
  return user.storage_limit_bytes ? `${used} / ${formatBytes(user.storage_limit_bytes)}` : used;
}

function expiryCell(user) {
  if (!user.expires_at) return `<span class="cell-faint">—</span>`;
  const left = daysUntil(user.expires_at);
  // 只在快到期或已过期时多写一行，平时只有日期。
  const sub = left <= 0 ? `过期 ${Math.abs(left)} 天` : left <= 30 ? `剩 ${left} 天` : "";
  return `<span class="cell-muted">${formatDate(user.expires_at)}${sub ? `<span class="cell-sub">${sub}</span>` : ""}</span>`;
}

function statusCell(status) {
  return status.attention ? `<span class="chip ${status.cls}">${status.text}</span>` : `<span class="status-plain">${status.text}</span>`;
}

function filteredUsers() {
  const query = state.search.trim().toLowerCase();
  return state.users
    .filter((user) => !query || String(user.email || "").toLowerCase().includes(query))
    .filter((user) => {
      if (state.filter === "attention") return userStatus(user).attention;
      if (state.filter === "active") return userValid(user);
      return true;
    })
    .sort((a, b) => {
      const aa = userStatus(a).attention ? 0 : 1;
      const bb = userStatus(b).attention ? 0 : 1;
      if (aa !== bb) return aa - bb;
      return Number(b.storage_bytes || 0) - Number(a.storage_bytes || 0);
    });
}

function skeletonRows(count) {
  return Array.from({ length: count }, (_, i) => `<div class="skeleton-row"><i style="width:${40 + ((i * 17) % 40)}%"></i></div>`).join("");
}

function emptyState(text) {
  return `<div class="empty"><svg viewBox="0 0 24 24" aria-hidden="true"><circle cx="11" cy="11" r="6.5"/><path d="m16 16 4 4"/></svg>${escapeHtml(text)}</div>`;
}

function renderUsers() {
  const all = state.users;
  const attention = all.filter((user) => userStatus(user).attention).length;
  $("countAll").textContent = all.length;
  $("countActive").textContent = all.filter(userValid).length;
  $("countAttention").textContent = attention;
  $("countAttention").classList.toggle("has", attention > 0);
  $("navUsersCount").textContent = all.length || "";
  $("storageTotal").textContent = formatBytes(all.reduce((sum, user) => sum + Number(user.storage_bytes || 0), 0));

  const rows = $("userRows");
  if (!state.loaded.users) {
    rows.innerHTML = skeletonRows(6);
    return;
  }
  const items = filteredUsers();
  if (!items.length) {
    rows.innerHTML = emptyState(state.search ? "没有匹配的用户" : state.filter === "attention" ? "没有需要处理的用户" : "还没有用户");
  } else {
    rows.innerHTML = items.map((user) => {
      const status = userStatus(user);
      const ratio = usageRatio(user);
      return `
        <div class="row${user.id === state.selectedId ? " selected" : ""}" role="row" data-id="${escapeHtml(user.id)}" tabindex="0">
          <span class="cell-email" title="${escapeHtml(user.email)}">${escapeHtml(user.email || "—")}</span>
          <span class="tier${user.tier ? "" : " none"}">${escapeHtml(user.tier || "—")}</span>
          <span class="usage">
            <span class="${usageBarClass(ratio)}"><i style="width:${Math.min(100, ratio * 100).toFixed(1)}%"></i></span>
            <span>${usageText(user)}</span>
          </span>
          ${expiryCell(user)}
          <span>${statusCell(status)}</span>
        </div>`;
    }).join("");
  }
  renderPanel();
}

function selectedUser() {
  return state.users.find((user) => user.id === state.selectedId) || null;
}

function selectUser(id) {
  state.selectedId = state.selectedId === id ? null : id;
  $("resetPassword").value = "";
  renderUsers();
}

function renderPanel() {
  const user = selectedUser();
  $("userPanel").hidden = !user;
  document.querySelector(".workspace").classList.toggle("with-panel", Boolean(user));
  if (!user) return;

  const status = userStatus(user);
  const ratio = usageRatio(user);
  $("panelEmail").textContent = user.email;
  $("panelStatus").className = `chip ${status.cls}`;
  $("panelStatus").textContent = status.text;
  const bar = $("panelUsageBar");
  bar.parentElement.className = `${usageBarClass(ratio)} large`;
  bar.style.width = `${Math.min(100, ratio * 100).toFixed(1)}%`;
  $("panelUsage").textContent = usageText(user);
  $("panelExpiry").textContent = user.expires_at ? `${formatDate(user.expires_at)} 到期` : "未开通";
  syncRenewLabel();
  document.querySelectorAll("#tierPicker button").forEach((button) => {
    button.classList.toggle("active", (button.dataset.tier || null) === (user.tier || null));
  });
}

/** 续期从到期日和今天里较晚的那天算起（和服务端一致），按钮直接写出续期后的日期。 */
function renewTarget(user, days) {
  const base = Math.max(Date.now(), new Date(user.expires_at || 0).getTime() || 0);
  return new Date(base + days * 86400000).toISOString();
}

function syncRenewLabel() {
  const user = selectedUser();
  const days = Math.round(Number($("renewDays").value));
  const button = $("renewButton");
  if (!user || !(days >= 1 && days <= 3650)) {
    button.textContent = "续期";
    return;
  }
  button.textContent = `续期到 ${formatDate(renewTarget(user, days))}`;
}

function patchUser(id, patch) {
  markMutated("users");
  state.users = state.users.map((user) => (user.id === id ? { ...user, ...patch } : user));
  renderUsers();
}

async function setTier(button) {
  const user = selectedUser();
  const tier = button.dataset.tier || null;
  const picker = $("tierPicker");
  if (!user || (user.tier || null) === tier || picker.classList.contains("pending")) return;
  // 一次只改一个：改完之前整排按钮都不能点，最后存下的一定是最后点的那个。
  picker.classList.add("pending");
  picker.querySelectorAll("button").forEach((b) => { b.disabled = true; });
  try {
    await withBusy(button, async () => {
      const data = await api("/admin/user/tier", { emailOrUserId: user.id, tier });
      const patch = { tier };
      for (const key of ["storage_bytes", "storage_limit_bytes", "retention_days", "over_limit"]) {
        if (key in data) patch[key] = data[key];
      }
      patchUser(user.id, patch);
      toast(tier ? `已改为 ${tier}` : "已取消套餐");
      syncInBackground(loadUsers);
    });
  } finally {
    picker.classList.remove("pending");
    picker.querySelectorAll("button").forEach((b) => { b.disabled = false; });
  }
}

async function renew() {
  const user = selectedUser();
  const days = Math.round(Number($("renewDays").value));
  if (!user) return;
  if (!Number.isFinite(days) || days < 1 || days > 3650) {
    toast("续期天数要在 1 到 3650 之间", "error");
    return;
  }
  await withBusy($("renewButton"), async () => {
    const data = await api("/admin/user/upgrade", { emailOrUserId: user.id, durationDays: days });
    patchUser(user.id, { expires_at: data.expiresAt || user.expires_at });
    toast(`已续期 ${days} 天，${formatDate(data.expiresAt)} 到期`);
    syncInBackground(loadUsers);
  });
}

async function resetPassword() {
  const user = selectedUser();
  const newPassword = $("resetPassword").value;
  if (!user) return;
  if (newPassword.length < 8) {
    toast("新密码至少需要 8 位", "error");
    $("resetPassword").focus();
    return;
  }
  await withBusy($("resetPasswordButton"), async () => {
    await api("/admin/user/reset-password", { emailOrUserId: user.id, newPassword });
    // 请求期间换了用户或改了输入，就别清掉别人正在填的密码。
    if (state.selectedId === user.id && $("resetPassword").value === newPassword) $("resetPassword").value = "";
    toast("密码已重置，这个用户的设备需要重新登录");
  });
}

async function resetStorage() {
  const user = selectedUser();
  if (!user) return;
  const typed = window.prompt(`清空 ${user.email} 的全部云端快照、备份和图片，不能恢复。\n\n输入这个邮箱确认：`);
  if (typed === null) return;
  if (typed.trim().toLowerCase() !== String(user.email).toLowerCase()) {
    toast("邮箱不一致，没有清空", "error");
    return;
  }
  await withBusy($("resetStorageButton"), async () => {
    const data = await api("/admin/user/reset-storage", { emailOrUserId: user.id });
    patchUser(user.id, { storage_bytes: 0, over_limit: false });
    toast(`已清空，删除 ${data.removedObjects ?? 0} 个文件`);
    syncInBackground(loadUsers);
  });
}

// ---- 卡密 ----

function filteredCards() {
  return state.cards.filter((card) => {
    if (state.cardFilter === "unused") return !card.used_by;
    if (state.cardFilter === "used") return Boolean(card.used_by);
    return true;
  });
}

const COPY_ICON = `<svg viewBox="0 0 24 24" aria-hidden="true"><rect x="8.5" y="8.5" width="11" height="11" rx="2.5"/><path d="M15.5 8.5V6.5a2 2 0 0 0-2-2h-7a2 2 0 0 0-2 2v7a2 2 0 0 0 2 2h2"/></svg>`;

function renderCards() {
  const unused = state.cards.filter((card) => !card.used_by).length;
  $("cardCountAll").textContent = state.cards.length;
  $("cardCountUnused").textContent = unused;
  $("cardCountUsed").textContent = state.cards.length - unused;
  $("navCardsCount").textContent = unused || "";
  $("copyNewButton").hidden = state.newCodes.length === 0;
  $("copyNewButton").textContent = `复制新生成的 ${state.newCodes.length} 张`;

  const rows = $("cardRows");
  if (!state.loaded.cards && !state.cards.length) {
    rows.innerHTML = skeletonRows(5);
    return;
  }
  const items = filteredCards();
  if (!items.length) {
    rows.innerHTML = emptyState(state.cardFilter === "all" ? "还没有卡密" : "没有符合的卡密");
    return;
  }
  rows.innerHTML = items.map((card) => {
    const fresh = state.newCodes.includes(card.code);
    return `
      <div class="row${fresh ? " fresh" : ""}${card.used_by ? " used" : ""}" role="row">
        <span class="code-cell">
          <span class="mono">${escapeHtml(card.code)}</span>
          <button class="copy-btn" type="button" data-code="${escapeHtml(card.code)}" title="复制" aria-label="复制 ${escapeHtml(card.code)}">${COPY_ICON}</button>
        </span>
        <span class="cell-muted">${escapeHtml(String(card.duration_days ?? "—"))}</span>
        <span class="status-plain">${card.used_by ? "已使用" : "未使用"}</span>
        <span class="cell-muted cell-email" title="${escapeHtml(card.used_by || "")}">${escapeHtml(card.used_by || "—")}</span>
        <span class="cell-muted">${escapeHtml(formatDateTime(card.created_at))}</span>
      </div>`;
  }).join("");
}

async function generateCards(event) {
  event.preventDefault();
  const count = Math.round(Number($("cardCount").value));
  const durationDays = Math.round(Number($("cardDays").value));
  if (!(count >= 1 && count <= 100)) {
    toast("一次可以生成 1 到 100 张", "error");
    return;
  }
  if (!(durationDays >= 1 && durationDays <= 3650)) {
    toast("有效天数要在 1 到 3650 之间", "error");
    return;
  }
  await withBusy($("generateButton"), async () => {
    const data = await api("/admin/card/generate", { count, durationDays });
    const codes = Array.isArray(data.codes) ? data.codes : [];
    const now = new Date().toISOString();
    markMutated("cards");
    // 在这一页连着生成几批，都留着高亮、一起复制；离开这一页才清掉。
    state.newCodes = [...codes, ...state.newCodes];
    state.cards = [...codes.map((code) => ({ code, duration_days: durationDays, created_at: now, used_by: null })), ...state.cards];
    state.cardFilter = "all";
    syncSegmented("[data-card-filter]", "cardFilter", "all");
    renderCards();
    toast(`已生成 ${codes.length} 张`);
    syncInBackground(loadCards);
  });
}

/** 复制到剪贴板，返回是否真的复制成功：失败时不能提示“已复制”，否则可能发错卡密。 */
async function copyText(text, button) {
  let ok = false;
  try {
    await navigator.clipboard.writeText(text);
    ok = true;
  } catch {
    const area = document.createElement("textarea");
    area.value = text;
    area.setAttribute("readonly", "");
    area.style.position = "fixed";
    area.style.opacity = "0";
    document.body.appendChild(area);
    area.select();
    try {
      ok = document.execCommand("copy");
    } catch {
      ok = false;
    }
    area.remove();
  }
  if (ok && button) {
    button.classList.add("done");
    setTimeout(() => button.classList.remove("done"), 1200);
  }
  if (!ok) toast("复制失败，浏览器不允许写入剪贴板，请手动选中复制", "error");
  return ok;
}

// ---- 套餐 ----

const MB = 1024 * 1024;
const GB = 1024 * MB;
const UNITS = { MB, GB };

function setTiers(tiers) {
  state.tiers = Array.isArray(tiers) ? tiers : [];
}

/** 容量拆成输入框里的数字和单位：整 GB 用 GB，其余用 MB。 */
function splitBytes(bytes) {
  const value = Number(bytes || 0);
  const unit = value >= GB && value % GB === 0 ? "GB" : "MB";
  return { amount: Number((value / UNITS[unit]).toFixed(2)), unit };
}

function formatCapacity(bytes) {
  const { amount, unit } = splitBytes(bytes);
  return `${amount} ${unit}`;
}

function tierUsers(tier) {
  return state.users.filter((user) => user.tier === tier);
}

function tierDraft(row, tier) {
  const amount = Number(row.querySelector("[data-field=amount]").value);
  const unit = row.querySelector(".unit-toggle .active")?.dataset.unit || "MB";
  const days = Number(row.querySelector("[data-field=days]").value);
  // 容量没动就用原来的字节数：输入框里显示的是取整后的数，不能拿它写回去。
  const shown = splitBytes(tier.storageLimitBytes);
  const bytes = amount === shown.amount && unit === shown.unit ? tier.storageLimitBytes : Math.round(amount * UNITS[unit]);
  return { bytes, days };
}

function renderTiers() {
  const rows = $("tierRows");
  if (!state.loaded.tiers) {
    rows.innerHTML = skeletonRows(4);
    return;
  }
  rows.innerHTML = state.tiers.map(tierRowHtml).join("");
}

function tierUsersHtml(tier) {
  const users = tierUsers(tier.tier);
  const over = users.filter((user) => user.over_limit).length;
  return `<span class="cell-muted">${users.length} 人</span>${over ? `<span class="chip danger">${over} 超额</span>` : ""}`;
}

/** 用户列表刷新后只更新“用户”这一列，不动正在改的输入框。 */
function renderTierUsers() {
  document.querySelectorAll("#tierRows .row[data-tier]").forEach((row) => {
    const tier = state.tiers.find((t) => t.tier === row.dataset.tier);
    if (tier) row.querySelector(".tier-users").innerHTML = tierUsersHtml(tier);
  });
}

/** 保存或恢复默认之后只重画这一行，别的行里没保存的改动留着。 */
function rerenderTierRow(row, name) {
  const tier = state.tiers.find((t) => t.tier === name);
  if (tier && row.isConnected) row.outerHTML = tierRowHtml(tier);
}

function tierRowHtml(tier) {
  const { amount, unit } = splitBytes(tier.storageLimitBytes);
  const defaults = `默认 ${formatCapacity(tier.defaultStorageLimitBytes)} · ${tier.defaultRetentionDays} 天`;
  return `
    <div class="row" role="row" data-tier="${escapeHtml(tier.tier)}">
      <span class="tier-name">
        <span class="tier">${escapeHtml(tier.tier)}</span>
        ${tier.overridden ? `<span class="cell-sub">${defaults}</span>` : ""}
      </span>
      <span class="tier-users">${tierUsersHtml(tier)}</span>
      <span class="capacity-field">
        <input data-field="amount" type="number" min="0" step="any" value="${amount}" aria-label="${escapeHtml(tier.tier)} 容量">
        <span class="unit-toggle" role="group" aria-label="单位">
          ${["MB", "GB"].map((u) => `<button type="button" data-unit="${u}" class="${u === unit ? "active" : ""}">${u}</button>`).join("")}
        </span>
      </span>
      <span class="input-suffix days">
        <input data-field="days" type="number" min="1" max="3650" value="${escapeHtml(tier.retentionDays)}" aria-label="${escapeHtml(tier.tier)} 备份保留天数">
        <span>天</span>
      </span>
      <span class="tier-actions">
        ${tier.overridden ? `<button class="btn small" type="button" data-action="reset"${state.tierPending ? " disabled" : ""}>恢复默认</button>` : ""}
        <button class="btn-accent small" type="button" data-action="save" disabled>保存</button>
      </span>
    </div>`;
}

/** 改了输入才能点保存。 */
function syncTierRow(row) {
  const tier = state.tiers.find((t) => t.tier === row.dataset.tier);
  if (!tier) return;
  const save = row.querySelector("[data-action=save]");
  if (!save.classList.contains("is-busy")) save.disabled = state.tierPending || !isTierRowDirty(row);
}

function isTierRowDirty(row) {
  const tier = state.tiers.find((t) => t.tier === row.dataset.tier);
  if (!tier) return false;
  const draft = tierDraft(row, tier);
  return draft.bytes !== tier.storageLimitBytes || draft.days !== tier.retentionDays;
}

/** 保存或恢复默认进行中，整页的保存和恢复默认都点不了；结束后按各行的输入重新算。 */
function lockTierButtons(locked) {
  $("tierRows").classList.toggle("pending", locked);
  document.querySelectorAll("#tierRows .row[data-tier]").forEach((row) => {
    row.querySelectorAll("[data-action=reset]").forEach((b) => {
      if (!b.classList.contains("is-busy")) b.disabled = locked;
    });
    syncTierRow(row);
  });
}

/**
 * 一次只改一个套餐，所以每个响应里的套餐列表都是最新的，不会有后到的旧响应盖掉更新的设置。
 * 响应回来后：这一行和没有未保存改动的行按服务端的值重画；有未保存改动的行留着输入，只重算保存按钮。
 */
async function mutateTier(row, button, body, message) {
  if (state.tierPending) return;
  state.tierPending = true;
  lockTierButtons(true);
  // 提交的这一行在请求期间不能再改：成功后它会按服务端的值重画，期间的输入会丢。
  const fields = [...row.querySelectorAll("input, .unit-toggle button")];
  fields.forEach((el) => { el.disabled = true; });
  try {
    await withBusy(button, async () => {
      const data = await api("/admin/tiers", body);
      const rows = [...document.querySelectorAll("#tierRows .row[data-tier]")];
      const keep = new Set(rows.filter((r) => r !== row && isTierRowDirty(r)).map((r) => r.dataset.tier));
      markMutated("tiers");
      setTiers(data.tiers);
      applyTierToUsers(state.tiers);
      rows.forEach((r) => {
        if (!keep.has(r.dataset.tier)) rerenderTierRow(r, r.dataset.tier);
      });
      toast(message);
      syncInBackground(loadUsers);
    });
  } finally {
    fields.forEach((el) => { el.disabled = false; }); // 失败时这一行还在，恢复可改
    state.tierPending = false;
    lockTierButtons(false);
  }
}

/** 保存或恢复默认之后，用户列表里这个套餐的上限和超额马上跟着变，再在后台对一次服务端。 */
function applyTierToUsers(tiers) {
  markMutated("users");
  const byName = new Map(tiers.map((t) => [t.tier, t]));
  state.users = state.users.map((user) => {
    const tier = byName.get(user.tier);
    if (!tier) return user;
    const bytes = Number(user.storage_bytes || 0);
    return { ...user, storage_limit_bytes: tier.storageLimitBytes, retention_days: tier.retentionDays, over_limit: bytes > tier.storageLimitBytes };
  });
  renderUsers();
  renderTierUsers();
}

/** 调小之后会删掉的东西要先确认：新超额的用户、或者保留期变短。 */
function confirmTierChange(tier, bytes, days) {
  const lines = [];
  const newlyOver = tierUsers(tier.tier).filter((user) => !user.over_limit && Number(user.storage_bytes || 0) > bytes).length;
  if (newlyOver) lines.push(`${newlyOver} 个用户会超额，他们下次同步时会从最旧的开始删备份。`);
  if (days < tier.retentionDays) lines.push(`超过 ${days} 天的备份会在用户下次同步时删除。`);
  if (!lines.length) return true;
  return window.confirm(`${tier.tier}：${lines.join("\n")}\n\n删掉的备份不能恢复。继续？`);
}

async function saveTier(row, button) {
  const tier = state.tiers.find((t) => t.tier === row.dataset.tier);
  if (!tier || state.tierPending) return;
  const limits = state.tierLimits || { minStorageLimitBytes: MB, maxStorageLimitBytes: 1024 * GB, minRetentionDays: 1, maxRetentionDays: 3650 };
  const { bytes, days } = tierDraft(row, tier);
  if (!(Number.isFinite(bytes) && bytes >= limits.minStorageLimitBytes && bytes <= limits.maxStorageLimitBytes)) {
    toast(API_ERRORS["invalid storage limit"], "error");
    row.querySelector("[data-field=amount]").focus();
    return;
  }
  if (!(Number.isInteger(days) && days >= limits.minRetentionDays && days <= limits.maxRetentionDays)) {
    toast(API_ERRORS["invalid retention days"], "error");
    row.querySelector("[data-field=days]").focus();
    return;
  }
  if (!confirmTierChange(tier, bytes, days)) return;
  await mutateTier(row, button, { tier: tier.tier, storageLimitBytes: bytes, retentionDays: days }, `${tier.tier} 已改为 ${formatCapacity(bytes)} · ${days} 天`);
}

async function resetTier(row, button) {
  const tier = state.tiers.find((t) => t.tier === row.dataset.tier);
  if (!tier || state.tierPending) return;
  if (!confirmTierChange(tier, tier.defaultStorageLimitBytes, tier.defaultRetentionDays)) return;
  await mutateTier(row, button, { tier: tier.tier, reset: true }, `${tier.tier} 已恢复默认`);
}

// ---- 视图 ----

function syncSegmented(selector, key, value) {
  document.querySelectorAll(selector).forEach((button) => {
    button.classList.toggle("active", button.dataset[key] === value);
  });
}

function setView(view) {
  const next = ["cards", "tiers"].includes(view) ? view : "users";
  // 离开卡密页之后，“新生成”的高亮就不再需要了。
  if (state.view === "cards" && next !== "cards" && state.newCodes.length) {
    state.newCodes = [];
    renderCards();
  }
  state.view = next;
  $("usersView").hidden = state.view !== "users";
  $("cardsView").hidden = state.view !== "cards";
  $("tiersView").hidden = state.view !== "tiers";
  document.querySelectorAll(".nav-item").forEach((button) => {
    button.classList.toggle("active", button.dataset.view === state.view);
  });
  const url = new URL(location.href);
  if (state.view === "users") url.searchParams.delete("view");
  else url.searchParams.set("view", state.view);
  history.replaceState(null, "", url);
}

function renderAdmin() {
  const auth = state.auth || {};
  $("adminName").textContent = auth.email || localStorage.getItem(STORAGE.email) || "admin";
  $("presetBadge").hidden = !auth.usingPreset;
  $("accountLink").hidden = Boolean(auth.usingPreset);
}

function setTheme(theme) {
  const next = theme === "light" ? "light" : "dark";
  document.body.setAttribute("data-theme", next);
  localStorage.setItem(STORAGE.theme, next);
  $("themeToggle").title = next === "dark" ? "切换到浅色" : "切换到深色";
}

// ---- 登录与账号 ----

function showLogin(message = "") {
  $("loginOverlay").classList.add("visible");
  $("loginHint").textContent = message;
  setTimeout(() => $($("adminEmail").value ? "adminPassword" : "adminEmail").focus(), 50);
}

async function login(event) {
  event.preventDefault();
  const email = $("adminEmail").value.trim();
  const password = $("adminPassword").value;
  if (!email || !password) {
    $("loginHint").textContent = "请输入账号和密码";
    return;
  }
  $("loginHint").textContent = "";
  await withBusy($("loginButton"), async () => {
    const response = await fetch("/admin/auth/login", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ email, password })
    });
    const data = await readJson(response);
    if (!response.ok) {
      $("loginHint").textContent = response.status === 401 ? "账号或密码不对" : (data.error || "登录失败");
      return;
    }
    setToken(data.accessToken, data.email || email);
    $("adminPassword").value = "";
    $("loginOverlay").classList.remove("visible");
    state.auth = { email: data.email || email, usingPreset: Boolean(data.usingPreset) };
    renderAdmin();
    if (data.usingPreset) openAccountDialog();
    loadAll().catch(handleError);
  });
}

function openAccountDialog() {
  $("accountForm").reset();
  $("accountHint").textContent = "";
  $("accountNewLogin").value = (state.auth && state.auth.email) || localStorage.getItem(STORAGE.email) || "";
  $("accountPresetBadge").hidden = !(state.auth && state.auth.usingPreset);
  $("accountOverlay").classList.add("visible");
  setTimeout(() => $("accountCurrentPassword").focus(), 50);
}

function closeAccountDialog() {
  $("accountOverlay").classList.remove("visible");
  $("accountForm").reset();
}

async function updateAccount(event) {
  event.preventDefault();
  const currentPassword = $("accountCurrentPassword").value;
  const newLogin = $("accountNewLogin").value.trim();
  const newPassword = $("accountNewPassword").value;
  const confirmPassword = $("accountConfirmPassword").value;
  const hint = $("accountHint");
  if (!currentPassword) return void (hint.textContent = "请输入当前密码");
  if (!newLogin || /\s/.test(newLogin)) return void (hint.textContent = "新账号不能为空，也不能有空格");
  if (newPassword.length < 8) return void (hint.textContent = "新密码至少需要 8 位");
  if (newPassword !== confirmPassword) return void (hint.textContent = "两次输入的新密码不一致");
  hint.textContent = "";

  await withBusy($("accountSaveButton"), async () => {
    try {
      const data = await api("/admin/account", { currentPassword, newLogin, newPassword });
      setToken(data.accessToken, data.email || newLogin);
      state.auth = { ...(state.auth || {}), email: data.email || newLogin, usingPreset: false };
      renderAdmin();
      closeAccountDialog();
      // 服务端换了凭证、这里的响应还没到时，别的请求可能先被拒、弹出了登录框：
      // 新令牌已经存好，收起登录框，并把那段时间被拒的数据重新拉一遍。
      $("loginOverlay").classList.remove("visible");
      $("loginHint").textContent = "";
      syncInBackground(() => Promise.all([loadUsers(), loadCards(), loadTiers()]));
      toast("账号和密码已更新");
    } catch (error) {
      if (error instanceof Unauthorized) return;
      hint.textContent = error.message;
    }
  });
}

// ---- 事件 ----

function on(id, type, handler) {
  $(id).addEventListener(type, (event) => {
    Promise.resolve(handler(event)).catch(handleError);
  });
}

function bindEvents() {
  document.querySelectorAll(".nav-item").forEach((button) => {
    button.addEventListener("click", () => setView(button.dataset.view));
  });

  on("themeToggle", "click", () => setTheme(document.body.getAttribute("data-theme") === "dark" ? "light" : "dark"));
  on("logoutButton", "click", () => {
    clearToken();
    state.auth = null;
    state.selectedId = null;
    renderUsers();
    showLogin();
  });
  on("accountButton", "click", openAccountDialog);
  on("accountCancelButton", "click", closeAccountDialog);
  on("accountForm", "submit", updateAccount);
  on("loginForm", "submit", login);

  // 两页各有一个刷新按钮，都刷新全部列表，转圈状态同步。
  const refreshButtons = () => [$("refreshButton"), $("refreshCardsButton")];
  const refresh = async () => {
    if (refreshButtons().some((b) => b.classList.contains("spinning"))) return;
    refreshButtons().forEach((b) => b.classList.add("spinning"));
    try {
      await Promise.all([loadUsers(), loadCards(), loadTiers()]);
    } finally {
      refreshButtons().forEach((b) => b.classList.remove("spinning"));
    }
  };
  on("refreshButton", "click", refresh);
  on("refreshCardsButton", "click", refresh);

  $("userSearch").addEventListener("input", (event) => {
    state.search = event.target.value;
    renderUsers();
  });

  document.querySelectorAll("[data-filter]").forEach((button) => {
    button.addEventListener("click", () => {
      state.filter = button.dataset.filter;
      syncSegmented("[data-filter]", "filter", state.filter);
      renderUsers();
    });
  });

  $("userRows").addEventListener("click", (event) => {
    const row = event.target.closest(".row[data-id]");
    if (row) selectUser(row.dataset.id);
  });
  $("userRows").addEventListener("keydown", (event) => {
    const row = event.target.closest(".row[data-id]");
    if (row && (event.key === "Enter" || event.key === " ")) {
      event.preventDefault();
      selectUser(row.dataset.id);
    }
  });

  on("panelClose", "click", () => selectUser(state.selectedId));
  $("tierPicker").addEventListener("click", (event) => {
    const button = event.target.closest("button[data-tier]");
    if (button) setTier(button).catch(handleError);
  });
  $("renewDays").addEventListener("input", syncRenewLabel);
  $("renewDays").addEventListener("keydown", (event) => {
    if (event.key === "Enter") renew().catch(handleError);
  });
  on("renewButton", "click", renew);
  on("resetPasswordButton", "click", resetPassword);
  $("resetPassword").addEventListener("keydown", (event) => {
    if (event.key === "Enter") resetPassword().catch(handleError);
  });
  on("resetStorageButton", "click", resetStorage);

  on("cardForm", "submit", generateCards);
  document.querySelectorAll("[data-card-filter]").forEach((button) => {
    button.addEventListener("click", () => {
      state.cardFilter = button.dataset.cardFilter;
      syncSegmented("[data-card-filter]", "cardFilter", state.cardFilter);
      renderCards();
    });
  });
  $("cardRows").addEventListener("click", (event) => {
    const button = event.target.closest(".copy-btn");
    if (button) copyText(button.dataset.code, button).then((ok) => { if (ok) toast("已复制"); });
  });
  on("copyNewButton", "click", async () => {
    if (await copyText(state.newCodes.join("\n"))) toast(`已复制 ${state.newCodes.length} 张`);
  });

  const tierRows = $("tierRows");
  tierRows.addEventListener("input", (event) => {
    const row = event.target.closest(".row[data-tier]");
    if (row) syncTierRow(row);
  });
  tierRows.addEventListener("click", (event) => {
    const row = event.target.closest(".row[data-tier]");
    if (!row) return;
    const unit = event.target.closest(".unit-toggle button");
    if (unit) {
      row.querySelectorAll(".unit-toggle button").forEach((b) => b.classList.toggle("active", b === unit));
      syncTierRow(row);
      return;
    }
    const action = event.target.closest("button[data-action]");
    if (action?.dataset.action === "save") saveTier(row, action).catch(handleError);
    if (action?.dataset.action === "reset") resetTier(row, action).catch(handleError);
  });
  tierRows.addEventListener("keydown", (event) => {
    const row = event.target.closest(".row[data-tier]");
    if (row && event.key === "Enter" && event.target.matches("input")) {
      const save = row.querySelector("[data-action=save]");
      if (!save.disabled) saveTier(row, save).catch(handleError);
    }
  });

  document.addEventListener("keydown", (event) => {
    if (event.key !== "Escape") return;
    if ($("accountOverlay").classList.contains("visible")) closeAccountDialog();
    else if (state.selectedId) selectUser(state.selectedId);
  });
}

function bootstrap() {
  setTheme(localStorage.getItem(STORAGE.theme) || "dark");
  bindEvents();
  setView(new URLSearchParams(location.search).get("view"));
  renderUsers();
  renderCards();
  renderTiers();

  if (!getToken()) {
    showLogin();
    return;
  }
  $("loginOverlay").classList.remove("visible");
  renderAdmin();
  loadAll().catch(handleError);
}

bootstrap();
