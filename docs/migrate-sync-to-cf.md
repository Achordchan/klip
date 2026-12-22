# 云同步从旧服务器迁到 Cloudflare 的方案

> **2026-12-07 决定：不迁移。** 旧服务器 `maccy.baymaxgroup.com` 连同上面的账号、订阅和云端数据一起放弃，下面的迁移方案不再执行（导入接口和迁移脚本留在仓库里，没有删）。
>
> 客户端从 1.0.15 起直接连 `https://klip.achord.cn`：
> - 设置里记的是别的服务器地址时（1.0.14 及更早写下的都是），启动时会清掉登录和同步记录（`model.Settings.LeaveOtherServer`），本机的剪贴板历史不动。
> - 用户在新服务器重新注册（或登录）、兑换卡密后再同步。账号在新服务器上还没有数据时，本机历史直接上传。账号已有数据时（同一账号的另一台设备先传过），因为同步记录已经清掉，会按“首次同步”合并，不会用云端的数据覆盖本机。
> - 没升级的设备仍连旧服务器，两边互不影响；旧服务器关掉以后，它们的同步会失败，升级即可。

目标：用户**不用重新登录、不丢数据、不重复下载、不升级客户端也能切过去**。

## 现状

- 所有已发布的客户端都连旧服务器 `maccy.baymaxgroup.com`：C# 1.0.10 及更早、Go 1.0.11–1.0.13（Windows 和 Mac）。地址写死在 `app/internal/model/settings.go` 的 `OfficialSyncBaseUrl`，设置里存的地址也会被 `MigrateLegacySyncBaseUrl` 改回这个常量。
- 旧服务器是 NAS 上的 `nas-agent-py`（宝塔 + nginx），数据在 `STORAGE_ROOT`（默认 `/www/wwwroot/maccy-agent/data`）：
  - `subscriptions.db`（SQLite）：`users`、`refresh_tokens`、`cards`、`subscriptions`、`password_verification_codes`
  - 每个用户一个文件夹 `<userId>/`：`manifest.json`、`snapshot.sqlite`、`blobs/xx/yy/<sha>.blob`、`backups/<版本>/`
- Cloudflare 后端 `klip.achord.cn` 已上线，接口路径、字段、错误码和旧服务器一致（PR #14），目前没有用户。

## 两边对照

| 项目 | 旧服务器 | Cloudflare | 结论 |
|---|---|---|---|
| 账号表 | SQLite，5 张表 | D1，同样 5 张表，`users` 多一列 `storage_bytes` | 原样导入 |
| 密码哈希 | ASP.NET 格式 PBKDF2（`0x01\|prf\|iter\|salt\|subkey`，base64） | 同一格式（`server/src/crypto.ts`） | 直接导入，用户不用改密码 |
| 访问令牌 | HS256 JWT，`iss=maccy-self-hosted`、`aud=maccy-client`，2 小时 | 相同的 iss/aud | **CF 的 `AUTH_SIGNING_KEY` 设成旧 `.env` 里的值**，已登录的人不掉线 |
| 刷新令牌 | 库里存 sha256 hex，30 天 | 同样存 sha256 hex，180 天，每次续期重新算起 | 导入未过期的，客户端照常续期 |
| 快照 | `<user>/snapshot.sqlite` + `manifest.json`，旧版本在 `backups/` | R2 `snapshots/<版本>.sqlite`，用户的 Durable Object 里登记当前版本和备份 | 不能直接拷文件，要通过导入接口登记 |
| blob | `<user>/blobs/xx/yy/<sha>.blob` | R2 `blobs/xx/<sha>.blob`，DO 里登记大小，用于计算用量 | 同上 |
| 快照版本号 | 服务端生成 | 服务端生成（毫秒时间） | 导入时要能**指定原版本号** |

## 为什么不能只改客户端地址

1. **数据分叉。** 用户升级有先有后，Mac 1.0.12 还不会自动更新。一个账号的两台设备会在几周甚至几个月里分别写两台服务器，各自的数据都不全。
2. **只迁账号、不迁快照会丢数据。** 云端为空时，客户端会把本地数据上传（`decide.go` 里的 `remote_missing`）。第一个同步的设备上传的就成了唯一版本；如果它恰好很久没同步，数据是旧的，其他设备（上次同步后没改动）会判定“云端有更新”，把这份旧数据下载下来覆盖本地，新内容就没了。

所以要做两件事：**快照按原版本号迁过去**，并且**切换的那一刻所有客户端一起切**。

导入后，每台设备看到的云端版本号和 sha256 都和自己记下的一样，判定为 `state_matched`，什么都不用传，就像没发生过迁移。

## 方案

### 1. 让所有版本的客户端同一时刻切过去

切换时把旧域名 `maccy.baymaxgroup.com` 也指到 Cloudflare。不管装的是哪个版本的客户端，下一次请求就到了新后端。二选一：

- **首选：** `baymaxgroup.com` 托管在 Cloudflare 上的话，给 Worker 加一条自定义域名 `maccy.baymaxgroup.com`。之后 NAS 可以直接关掉。
- **备选：** NAS 上的 nginx 反向代理到 `https://klip.achord.cn`，需要配置 `proxy_set_header Host klip.achord.cn`、`proxy_ssl_server_name on`、`client_max_body_size 100m`，并对 `/sync/events` 关掉 `proxy_buffering`（推送用的是 SSE）。这样 NAS 得一直开着做转发。

下一个客户端版本（1.0.14）再把 `OfficialSyncBaseUrl` 改成 `https://klip.achord.cn`。已有的 `MigrateLegacySyncBaseUrl` 会把设置里存的旧地址改成新地址，不用另外写迁移。旧域名的转发至少保留 6 个月，后台看不到旧域名的流量了再停。

### 2. 开发（已完成：后端导入接口、迁移脚本、演练测试）

1. **后端导入接口**（只限管理员，`Authorization: Bearer <ADMIN_KEY>`）：
   - `POST /admin/import/accounts`：账号表原样写进 D1。内容包括用户（原 id、原密码哈希）、刷新令牌（原哈希）、卡密、订阅。一律 `INSERT OR IGNORE`，重复导入不改已有的行。时间统一转成 `toISOString()` 的格式，格式不对的行不写，计入 `invalid`。
   - `PUT /admin/import/users/{userId}/blobs/{sha256}`：写入 R2 并在用户的 DO 里登记，按 sha256 校验。已经有的直接返回 `existing`。
   - `PUT /admin/import/users/{userId}/snapshot`：请求头 `x-klip-import-version`、`-updated-at`、`-sha256`（必填），以及 `-device-id`、`-created-from`（可空）。按原版本号写入，manifest 保留原来的更新时间等字段。之后新分配的版本号一定比它大。同一份重复导入返回 `existing`。用户已经有更新的快照时返回 409，不会用旧数据覆盖新数据。导入的快照引用按“未知”处理；导入不受套餐容量限制。
   - 代码在 `server/src/index.ts`（路由）、`server/src/db.ts`（`importAccounts`）、`server/src/user_store.ts`（`importSnapshot`）。
2. **迁移脚本 `tools/migrate_nas_to_cf.py`**：
   - `--dry-run`：只读取和检查，不发送任何东西。会统计用户、刷新令牌、卡密、订阅、快照、blob 的数量、总大小，以及大约要用掉多少次请求。还会核对：每个 blob 的内容是不是它文件名的 sha256；快照里引用的图片和文件（`item_images`、`item_files` 里只有 `blobSha256`、没有内嵌内容的）在导出里是不是都有，缺了的话设备下载快照后打不开它们（如果旧服务器上本来就缺，确认后加 `--allow-missing-blobs` 照样迁）；manifest 的版本号、时间、sha256 是不是导入接口认的格式；`manifest.json` 和 `snapshot.sqlite` 是不是成对存在（只有其中一个说明导出不完整，不能当作“没有快照”迁过去，否则切换后会有旧设备把旧数据传成第一份）；`snapshot.sqlite` 是不是 manifest 写的 sha256；实际发出去的快照和 blob 有没有超过 100MB（快照用 gzip 发，压缩后反而更大时发原文件；blob 超过时用 gzip 发；都超就算问题）；每个用户的密码哈希新服务器能不能验证（旧服务器的两种格式 v2、v3 都能验证，只有迭代次数超过 10 万次的不行）。有任何问题就不发送。验证不了密码的用户，确认后加 `--allow-password-reset` 照样迁过去，脚本会列出他们，切换后要让他们找回密码，或由管理员在后台重置。
   - 正式运行：先导账号，再逐个用户导 blob 和快照。快照用 gzip 上传。进度写在数据目录旁边的 `migrate-state-<目标服务器>.json` 里，可以中断后接着跑；重跑不会改变已经导入的数据。进度文件记着目标服务器和这份导出的指纹：演练用的进度不会让正式迁移跳过任何东西；导出变了（旧服务器又写过东西）就拒绝接着跑；没有进度文件时，目标上已经有这批用户也拒绝。原因是账号一律 `INSERT OR IGNORE`，旧服务器后来改的密码、续的订阅、用掉的卡密、作废的令牌都不会再导过去。
   - 管理员密钥只从环境变量 `KLIP_ADMIN_KEY` 读取，不放在命令行里。
3. **演练测试**：
   - `tools/test_migrate_nas_to_cf.py`：按旧服务器的写法造一份数据（表结构、Python 的时间格式、旧的密码哈希、manifest 和文件夹），迁进本地 `wrangler dev`。然后检查：原密码能登录、原刷新令牌能续期、订阅在、manifest 的版本号和 sha256 不变、快照和 blob 的内容一致、没有订阅的用户照样被拒绝同步、重跑不改变任何东西。
   - `app/internal/syncer/import_test.go`（`KLIP_TEST_SERVER=1`）：确认客户端拿到导入后的 manifest 判定为 `state_matched`，下一次上传的版本号比导入的大。
4. **客户端 1.0.14（还没做，切换完成后再做）**：把 `OfficialSyncBaseUrl` 改成 `https://klip.achord.cn`。**必须等切换完成以后再发**：如果提前发，更新了的客户端会连到还没有数据的新服务器，把本地数据当作第一份上传，造成数据分叉。
5. **切换前还要做**：用一份真实导出（`--dry-run` 先看问题）在临时环境演练一次。另外用一台 C# 1.0.10 实测连新后端。

### 3. 切换当天的步骤

0. **提前准备**：在 CF 上设好 `AUTH_SIGNING_KEY`（和旧 `.env` 一样）、SMTP、管理员密码。确认 D1 的迁移都已执行。演练通过。
1. **旧服务器停写**：nginx 对所有写操作返回 503，包括上传快照和 blob、注册、改密码、兑换卡密。客户端遇到 503 会稍后重试，本地数据不受影响。只读也可以，最简单的是全部返回 503，进入维护状态。
2. **导出**：停掉 `nas-agent-py`，把整个数据目录打包下载、解开。
3. **导入并核对**：
   ```bash
   python3 tools/migrate_nas_to_cf.py --data ./maccy-agent-data --dry-run
   KLIP_ADMIN_KEY=... python3 tools/migrate_nas_to_cf.py --data ./maccy-agent-data --server https://klip.achord.cn
   ```
   最后一行显示 `done` 才算完成；有用户失败就再跑一次，会接着上次的进度。
4. **切流量**：旧域名指到 CF（按第 1 节的做法）。
5. **观察**：`wrangler tail`、后台用户列表，再用几台真实设备（Mac、Windows、C#）各同步一次。
6. **回滚**：切流量之前随时可以撤回，恢复旧服务器写入即可。但恢复写入以后，CF 上已经导入的账号就过时了，下次迁移前**必须先清空目标**：对导入过的每个用户在后台清空云端数据（`POST /admin/user/reset-storage`），再删掉 D1 里这些用户的 `users`、`refresh_tokens`、`subscriptions` 行和导入的 `cards` 行，最后删掉进度文件，用新的导出重新迁。脚本会拦住没清空就重迁的情况（见上面的进度文件）。切流量之后，只要还没有用户在 CF 上写过东西，就可以把域名指回去。一旦有人写过，回滚就得把新数据反向导回去，所以定一个原则：**切流量之后不回滚，出了问题就地修**。

停写的时长主要取决于数据量（打包、下载、上传 blob）。建议选在用户最少的时间段。

## 额度和成本

- **请求数**：Worker 和 DO 各 10 万次/天。导入时每个 blob 大约用掉 1 次 Worker 请求和 1 次 DO 请求。blob 总数到了几万个，就要分几天导，或者改成直接写 R2、DO 只做登记。
- **存储**：R2 免费 10GB 是整个账号共用的。只迁当前快照，不迁备份，可以省下大部分空间。
- **单个文件上限 100MB**：超过 100MB 的快照导不进去，切换前要先查一下有没有。

导出前在 NAS 上先统计一下：

```bash
cd /www/wwwroot/maccy-agent/data
du -sh .
sqlite3 subscriptions.db 'select count(*) from users;'
find . -name '*.blob' | wc -l
find . -name snapshot.sqlite -size +100M
```

## 风险

- **签名密钥不一致**：所有人都会被登出，需要重新登录。数据不会丢，但不是无感。
- **旧的备份版本**：方案里只迁当前快照，备份留在 NAS 的导出包里归档。迁不迁见下面的问题 3。
- **大陆访问**：Cloudflare 免费版在大陆没有节点，延迟会比 NAS 高（`server/README.md` 里已经写了）。
- **防刷**：切换后所有登录请求都会打到 CF，要在 Cloudflare 后台给 `/auth/*` 加限速规则。

## 需要你确认

1. `baymaxgroup.com` 是否托管在 Cloudflare 上？这决定旧域名用哪种方式指过去。
2. 旧服务器上的用户数、数据总量、blob 数量（用上面的命令查）。
3. 旧的备份版本要不要也迁过去？
4. 旧服务器 `.env` 里的 `AUTH_SIGNING_KEY`：你自己用 `npx wrangler secret put AUTH_SIGNING_KEY` 设到 CF 上就行，不用发给我。
