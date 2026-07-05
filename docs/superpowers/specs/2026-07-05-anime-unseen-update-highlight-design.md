# 设计：动漫更新高亮（未查看标记）

日期：2026-07-05

## 背景

anime-tip 目前在定时检查（cron）发现动漫更新后，唯一的提醒渠道是 Server 酱微信推送。用户即使打开网页也「看不出」哪些动漫有了新进度 —— 因为 `CheckUpdates` 推送成功后会立即把通知基线 `last_notified_*` 推进到最新值（`internal/scheduler/scheduler.go:125-129`），数据库里不留任何「刚更新过」的痕迹，前端列表展示的 `current_remarks` 永远等于已通知过的值。

用户希望：**检测到更新时，前端列表里对应动漫名称变红，一眼可见哪些更新了；点击名称/播放链接后红色消失。** 这本质是给「更新」增加一个独立的「未查看」视觉状态。

关键约束：cron 定时检查跑在后端（用户可能没开网页），所以「未查看」状态必须持久化在服务端数据库，不能只靠前端 localStorage。

## 目标

- 检测到更新（集数前进 / remarks 变化）时，关注列表对应动漫名称变红。
- 用户点击动漫名称或播放链接后，红色立即消失（标记为已查看）。
- 「未查看」状态服务端持久化，多设备/多浏览器同步。
- 红色与微信推送**解耦**：Server 酱失败时红色仍亮，作为兜底提醒。

## 非目标（YAGNI）

- **不做"红色何时亮"的可配置**：亮/灭规则固定（见判定算法），不提供"仅工作时段亮红"等开关。
- **不做未查看更新的 diff 展示**：不显示"从第 X 集更新到第 Y 集"，鼠标悬停只看 `current_remarks`（列表已展示）。仅名称变红，不加角标/数字徽章。
- **不引入前端构建/测试框架**：前端仍是 AlpineJS + 原生 JS 单文件，手动验证。
- **不做"全部已看"批量按钮**：当前数据量小，逐条点击即可。
- **不做老数据自动回填**：升级后老动漫会先红着，用户挨个点击处理（已确认数据量仅几条）。
- **不做轮询/SSE 实时推送**：定时检查产生的更新靠用户下次打开/刷新页面自然看到；"立即检查"按钮靠延迟刷新覆盖。

## 数据模型

### `model.Anime` 新增字段（`internal/model/anime.go`）

与现有 `LastNotified*` 镜像，新增一组「已查看基线」：

```go
SeenRemarks string `json:"seen_remarks"`   // 用户已查看到的 remarks
SeenEpisode int    `json:"seen_episode"`   // 用户已查看到的集数（ParseEpisode 预解析缓存）
```

另新增一个**非持久化**计算字段，仅用于 `ListAnimes` 响应序列化，DB 不存：

```go
HasUnseenUpdate bool `json:"has_unseen_update"` // handler 层填充，DB 无此列
```

三组基线的语义对照：

| 字段组 | 含义 | 何时推进 |
|---|---|---|
| `current_remarks` | 源站当前状态（展示用 + 红色判定左操作数） | 抓到新值即写（选择①，与推送解耦） |
| `last_notified_remarks / episode` | 通知基线（决定下次推不推送） | 仅推送成功后写（现有语义不变） |
| `seen_remarks / episode` | 查看基线（决定红不红） | 仅用户点击标记已看时写 |

### 数据库迁移（`internal/store/db.go`）

照搬现有 `ALTER TABLE ADD COLUMN` + 捕获 `duplicate column` 错误忽略的模式（与 `last_notified_episode` / `play_url` 补列完全一致）：

```sql
ALTER TABLE animes ADD COLUMN seen_remarks TEXT NOT NULL DEFAULT ''
ALTER TABLE animes ADD COLUMN seen_episode INTEGER NOT NULL DEFAULT 0
```

**不回填老数据**（用户确认）：老动漫这两列默认空/0，升级后凡 `current_remarks` 非空者均亮红，用户逐条点击灭除。

## 判定算法

新增 `scheduler/seen.go`，函数 `HasUnseenUpdate`，与 `DecideUpdate` 形式对称，复用 `episode.ParseEpisode`：

```go
// HasUnseenUpdate 依据当前 remarks 与用户已查看基线，判定是否应在前端高亮。
//   latest       = 本轮 current_remarks（源站当前状态）
//   seenRemarks  = 用户已查看的 remarks
//   seenEpisode  = 用户已查看的集数（预解析缓存）
// 规则（与 DecideUpdate 对称，仅比较对象不同）：
//   - 能解析集数：seenEpisode < latestEp（严格前进）才算未查看的新进度。
//   - 不能解析：退化为字符串比较，latest != seenRemarks 即未查看。
func HasUnseenUpdate(latest, seenRemarks string, seenEpisode int) bool
```

与 `DecideUpdate` 的对照：

| 函数 | 比较对象 | 决定 |
|---|---|---|
| `DecideUpdate` | latest vs `last_notified_*` | 推不推送 |
| `HasUnseenUpdate` | latest vs `seen_*` | 红不红 |

两套基线、两个消费者，互不干扰。

## 后端接口

### `POST /api/animes/:id/seen`（新增）

标记某部动漫为「已查看当前进度」，把 `seen_*` 推进到 `current_*`，使红色消失。

- 无请求体；幂等（多次调用效果相同）。
- 流程：
  1. 解析 `id`（非法 → 400）。
  2. `store.GetAnimeByID(db, id)`：`nil` → 404「动漫不存在」。
  3. `episode.ParseEpisode(current_remarks)` 算集数。
  4. `store.MarkAnimeSeen(db, id, current_remarks, ep)` 写 seen 基线。
  5. 返回 `200 { data: <anime> }`，其中 `has_unseen_update = false`（刚标记完，必然已查看）。
- 注册路由：`internal/web/handler.go` 的 `RegisterRoutes`，与现有 `PATCH /api/animes/:id` 等并列。

### `GET /api/animes`（改造现有 `ListAnimes`）

每条记录多返回后端算好的 `has_unseen_update: bool`：

- handler 拿到 `store.ListAnimes` 结果后，遍历填充：
  ```go
  for i := range animes {
      animes[i].HasUnseenUpdate = HasUnseenUpdate(
          animes[i].CurrentRemarks, animes[i].SeenRemarks, animes[i].SeenEpisode)
  }
  ```
- 集数解析逻辑只活在 Go 一端，前端不重复实现。
- `seen_remarks` / `seen_episode` 一并返回（透明，前端不强依赖）。

## store 层改动（`internal/store/anime.go`）

1. **所有 SELECT 加两列**：`ListAnimes` / `GetAnimeByVodID` / `GetAnimeByID` 的字段列表与 `Scan` 同步增加 `seen_remarks, seen_episode`。
2. **`CreateAnime` 初始化 seen = current**：INSERT 增 `seen_remarks`，值取 `current_remarks`。语义为「首次关注即已知当前进度」，避免刚关注就亮红。
   ```sql
   INSERT INTO animes (vod_id, name, cover, current_remarks, last_notified_remarks, last_notified_episode, seen_remarks)
   VALUES (?, ?, ?, ?, '', 0, ?)
   ```
3. **`ImportAnimes` 不显式写 seen 列**：导入为「重新关注」语义，`current_remarks` 留空（现有逻辑），seen 默认空，两者相等不亮红；下轮检查抓到 remarks 后 current 推进、seen 仍空 → 亮红（合理）。
4. **拆分 `UpdateAnimeRemarks`**（选择①的关键）：现有函数一次写 `current + last_notified_*` 三字段，推送成功后才调。拆为两个职责单一的函数：
   - `UpdateCurrentRemarks(db, id int64, currentRemarks string) error` —— 抓到新值即写，独立于推送。
   - `UpdateNotifiedBaseline(db, id int64, lastNotifiedRemarks string, lastNotifiedEpisode int) error` —— 仅推送成功后写。
   - 保留旧 `UpdateAnimeRemarks` 还是删除？**删除**（仅一个调用点，无外部依赖），避免双写入口造成语义混淆。
5. **新增 `MarkAnimeSeen(db, id int64, seenRemarks string, seenEpisode int) error`**：纯写，由 handler 在已 `GetAnimeByID` 取到 current 后调用，避免 store 读-算-写混合职责。
   ```sql
   UPDATE animes SET seen_remarks = ?, seen_episode = ? WHERE id = ?
   ```

## scheduler 流程调整（`internal/scheduler/scheduler.go`）

`CheckUpdates` 主循环改为「红色与推送解耦」（选择①）。改动点（以现有代码为基准）：

1. 遍历每部动漫时，抓到 `latest` 后，**若 `latest != a.CurrentRemarks` 则在循环内立即调 `UpdateCurrentRemarks`**。这一步发生在推送阶段**之前**、逐条进行，确保即使后续某条动漫推送失败导致 `return err`，已处理条目的 `current_remarks` 也已落库 —— 这是选择①成立的关键。
2. `DecideUpdate` 判定 `shouldNotify` 逻辑不变；`shouldNotify=true` 则收集到 `updates`（推送列表）。
3. 推送阶段不变：`len(updates) > 0` 时读 SendKey、聚合发送；**推送失败 → `return err`**（与现有 `TestCheckUpdates_pushFailureKeepsBaseline` 锁死的行为一致 —— 通知基线不推进）。
4. 推送成功后，原来调 `UpdateAnimeRemarks`（三字段同写）改为调 `UpdateNotifiedBaseline`（仅推进通知基线）。

**结果**：推送成功/失败都不影响 `current_remarks`（抓到即写）；`last_notified_*` 仍只在推送成功后推进；`seen_*` 完全由用户点击驱动。三组基线彻底独立。

互斥保护 `mu.TryLock()` 不变。

## 前端交互（`web/index.html` + `web/static/style.css`）

1. **红色样式**（`style.css`）：
   ```css
   .card-info h3 .play-link.has-update,
   .card-info h3 span.has-update { color: #ef4444; font-weight: 600; }
   ```
   主题为深色（`#0f0f1a`），`#ef4444` 红字在深底上对比醒目，且与现有红色按钮 `.btn-remove`（`#dc2626`）协调。

2. **名称绑定红色类 + 点击灭红**（`index.html`）：
   - 现有 `<a class="play-link">`（有播放地址）和 `<span>`（无地址）都加：
     `:class="{ 'has-update': a.has_unseen_update }"` 和 `@click="markSeen(a)"`。
   - 新增方法（乐观更新，点击立即灭红）：
     ```js
     async markSeen(a) {
       if (!a.has_unseen_update) return;          // 已读不重复请求
       a.has_unseen_update = false;               // 乐观更新，立即灭红
       try {
         await fetch(`/api/animes/${a.id}/seen`, { method: 'POST' });
       } catch (e) {
         a.has_unseen_update = true;              // 回滚
         alert('标记失败: ' + e.message);
       }
     }
     ```

3. **"立即检查"后看到红**（`index.html` 的 `checkNow`）：
   - 现有 `checkNow` 点完只 `alert('检查已触发，请稍候查看微信通知')`，不刷新列表。
   - 改为：`await fetch('/api/check', { method:'POST' })` 后，将按钮恢复，并 `setTimeout(() => this.loadAnimes(), 4000)` 延迟刷新（后端 `POST /api/check` 是 fire-and-forget，几条动漫 CheckUpdates 通常数秒内完成）。
   - alert 文案改为「检查已触发，稍后自动刷新列表」，或改为非阻塞的轻提示。
   - **不改后端 `POST /api/check` 的异步语义**（保持 `TriggerCheck` 的 `go func()` fire-and-forget）。

## 错误处理与边界

| 情况 | 处理 |
|---|---|
| 首次关注（`CreateAnime`） | `seen = current`，不亮红（关注即已知当前进度） |
| 导入（`ImportAnimes`） | `current=''`、`seen` 默认空，不亮红；下轮抓到 remarks 才红 |
| 推送失败（Server 酱挂/限流） | `current` 已写 → 红亮（兜底）；`last_notified_*` 不变 → 下轮重试发微信 |
| 集数相等/回退（写法变） | 不亮红（`HasUnseenUpdate` 走严格前进；`current` 仍更新为最新写法，但集数不变不亮红） |
| remarks 解析不出集数（如"完结"） | 字符串变化即红 |
| 多轮累积（一周没看，5→8 集推送过多次） | 持续红；点击后 `seen` 直接跳到当前 |
| `POST /api/animes/:id/seen` 幂等 | 多次点无副作用（重复写相同 seen 值） |
| `POST /api/animes/:id/seen` 动漫已删 | `GetAnimeByID` 返回 nil → 404 |
| `POST /api/animes/:id/seen` 网络失败 | 前端乐观更新回滚，恢复红色并 alert |
| 老数据升级 | 全部先红着，挨个点击灭除（用户确认接受） |
| `POST /api/check` 并发触发 | `mu.TryLock()` 互斥保护，第二次返回「任务执行中」 |

## 测试（TDD）

沿用现有模式：scheduler 用 `stubVodServer` + `newTestScheduler`；web handler 用 `newTestHandlerDB` + `seedAnime` + `httptest`。

1. **判定算法**（新增 `internal/scheduler/seen_test.go`）：
   - 表驱动 `TestHasUnseenUpdate`，镜像 `TestDecideUpdate`（`update_test.go`）用例结构：集数前进→true；相等/回退→false；解析不出字符串变化→true/不变→false；首次（seen 空、latest 非空）→true（老数据场景）。

2. **存储**（`internal/store/anime_test.go`，追加）：
   - `TestUpdateCurrentRemarks`：写入后 `current_remarks` 更新、其它字段不变。
   - `TestUpdateNotifiedBaseline`：写入后 `last_notified_*` 更新、`current_remarks` 不变。
   - `TestMarkAnimeSeen`：传入 `(id, remarks, ep)` 后 `seen_*` 落库正确。
   - `TestCreateAnimeInitializesSeen`：`CreateAnime` 后 `seen_remarks == current_remarks`。
   - 迁移幂等：老库（无 seen 列）经 `migrate` 后列存在、默认值正确（`''`/`0`）。

3. **调度器**（`internal/scheduler/scheduler_test.go`，追加）：
   - **`TestCheckUpdates_pushFailureStillUpdatesCurrent`**（锁死选择①）：seed 基线 `last_notified_episode=5, current_remarks='更新至第5集'`，stub 返回 `更新至第6集`，未配置 SendKey → 推送失败返回 error；断言 `current_remarks` **已更新为「更新至第6集」**，`last_notified_episode` 保持 5。
   - **推送成功路径**（baseline 推进 + current 写入）：现有 `CheckUpdates` 内部直接 `notify.NewServerChan`（`scheduler.go:116`），无法注入 notifier 替身；本规格**不为此引入 scheduler 重构**，该路径改为**手动验证**。其底层 `UpdateCurrentRemarks` / `UpdateNotifiedBaseline` 已在 store 层单测覆盖、`HasUnseenUpdate` 已在算法层单测覆盖，未覆盖的仅是二者在 `CheckUpdates` 内的编排顺序，风险可控。

4. **Web handler**（`internal/web/anime_handler_test.go`，追加）：
   - `TestMarkSeen_ok`：seed 一条 `current_remarks='更新至第5集'`、`seen` 空 → POST → 200，落库 `seen_remarks='更新至第5集', seen_episode=5`，返回 `has_unseen_update=false`。
   - `TestMarkSeen_notFound`：不存在的 id → 404。
   - `TestMarkSeen_idempotent`：连续两次 POST → 均 200，第二次 seen 值不变。
   - `TestListAnimes_hasUnseenUpdateField`：seed 一条 `current='更新至第5集'`、`seen=''` → GET 列表 → `has_unseen_update=true`；再 `MarkAnimeSeen` 后 GET → `false`。

5. **前端**：无自动化测试，手动验证清单：
   - 有更新的动漫名称显示红色；点击名称/播放链接后红色立即消失（乐观更新）。
   - 网络断开时点击回滚红色并提示。
   - "立即检查"后约 4 秒列表自动刷新，新更新动漫变红。
   - 老数据升级后首次打开满屏红，逐个点击灭除。
   - 首次关注新动漫不亮红；导入的动漫首轮检查后才亮红。

## 影响面

- **新增/改动文件**：
  - `internal/model/anime.go`：加 `SeenRemarks` / `SeenEpisode` / `HasUnseenUpdate` 字段。
  - `internal/store/db.go`：`migrate` 加两列 `ALTER TABLE`。
  - `internal/store/anime.go`：所有 SELECT 加列；`CreateAnime` 初始化 seen；拆 `UpdateAnimeRemarks` → `UpdateCurrentRemarks` + `UpdateNotifiedBaseline`；新增 `MarkAnimeSeen`。
  - `internal/scheduler/seen.go`（**新文件**）：`HasUnseenUpdate`。
  - `internal/scheduler/scheduler.go`：`CheckUpdates` 改写库时机（current 抓到即写、推送成功才写 baseline）。
  - `internal/web/handler.go`：注册 `POST /api/animes/:id/seen` 路由。
  - `internal/web/anime_handler.go`：新增 `MarkSeen` handler；`ListAnimes` 填充 `has_unseen_update`。
  - `web/index.html`：红色类绑定 + `markSeen` 方法 + `checkNow` 延迟刷新。
  - `web/static/style.css`：`.has-update` 红色样式。
  - 对应 `_test.go` 追加/新增（见测试章节）。
- **不动**：`crawler`、`notify`、`episode`、`config`、`DecideUpdate` 判定逻辑、Server 酱推送逻辑、搜索/导入导出/设置流程、`TriggerCheck` 异步语义。
- **数据库 schema 变更**：新增两列（迁移幂等，老库自动补列）。
- **JSON 契约变更**：`/api/animes` 列表项增 `seen_remarks` / `seen_episode` / `has_unseen_update`；新增 `POST /api/animes/:id/seen`。均为**新增字段/端点**，前端旧字段保持兼容。
