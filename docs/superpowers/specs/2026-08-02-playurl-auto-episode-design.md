# 播放链接按集数自动更新 — 设计规格

## 1. 背景与目标

用户为每部关注动漫手动配置播放链接（`play_url`），点击卡片跳转到对应网站观看。
当源站更新到新集数时，`current_remarks` 会自动刷新（"更新至第33集"→"更新至第88集"），
但 `play_url` 不会随之改变，用户点进去仍停在旧集。

**目标**：对于"集数内嵌于 URL 末尾"的播放链接，在检测到新集数时，
自动把链接里的集数替换为最新集数，使跳转直达当前集。

**非目标**：不抓取站点真实播放页/分集列表；不解析无法稳定识别集数的链接（如 B 番 ep3537934）。

## 2. 识别规则（关键决策）

只识别满足以下结构的 `play_url`，其余一律原样保留：

- 形如 `.../{非空段}-{非空段}-{集数}/` ，即路径**最后一段**以 `-` 分隔为多段，
  且**最末一段是纯数字**，该数字即视为链接中的"集数位"。
- 末尾可有可选 `/`；query 与 fragment 不参与识别（保留原样）。

匹配示例：

| play_url | 识别结果 | 说明 |
|---|---|---|
| `https://nmsp9.cc/play/256128-4-33/` | 命中，集数位=33 | 末段 `33` 纯数字 |
| `https://nmsp9.cc/play/256128-4-33` | 命中，集数位=33 | 末尾无斜杠同样命中 |
| `https://nmsp9.cc/play/256128-4-33#part=a` | 命中，集数位=33，保留 `#part=a` | fragment 不参与识别 |
| `https://www.bilibili.com/bangumi/play/ep3537934?spm_id_from=...` | **不命中** | 末段 `ep3537934` 非纯数字 |
| `https://example.com/play/abc-10-9` | 命中，集数位=9 | 末段 `9` 纯数字 |
| `https://example.com/v/12345` | 不命中 | 末段无 `-` 分隔的多段纯数字结构 |
| `""`（未配置） | 不处理 | 空串跳过 |

实现要点：用 `net/url` 解析出 path，对 path 末段（去尾斜杠后）按 `-` 切片，
仅当切片数 ≥ 3 且最末切片为纯数字时命中。

## 3. 集数来源

复用现有 `internal/episode.ParseEpisode(latestRemarks)`，从本轮抓到的
`vod_remarks` 解析出最新集数 `newEp`。

- 解析成功（`ok=true`）且 `newEp > 0`：用于替换链接集数位。
- 解析失败（如 "完结"/"HD"/空串）：**不改动** play_url（无可信集数，宁可不改）。

## 4. 触发时机与写入策略

**后台改库**：在 `scheduler.CheckUpdates` 的循环里，处理完 `current_remarks` 写库之后、
推送之前，对每部动漫尝试更新 `play_url`。

判定与写入逻辑：

1. `play_url` 命中识别规则（得 `oldEp`）；
2. `episode.ParseEpisode(latestRemarks)` 成功且 `newEp > 0`；
3. **仅当 `newEp != oldEp`** 才执行写入（避免无谓写库与无关 UPDATE 噪音）；
4. 写入用从 `current_remarks` 解析出的 `newEp` 替换链接集数位，保留其余 path 段与 query/fragment。

**与现有基线/推送解耦**：play_url 更新不依赖推送是否成功，也不影响 `last_notified_*` 基线。
即使本轮不触发推送（集数回退/相等/首次建基线），只要 `newEp` 可信且与 `oldEp` 不同，
仍会更新链接——因为链接指向"源站当前状态"是用户当下的诉求，与"是否推送过"无关。

边界：**首次关注建基线时不主动改链接**。因为用户刚填的链接按定义就是当前想要的集；
首次关注时 `baseRemarks==""`，且此时 `current_remarks` 多半与用户填链接时一致，
避免误动。具体实现：仅当库中 `LastNotifiedRemarks != ""`（非首次）时才尝试改链接。
> 备选：放宽为"任何时候 newEp>oldEp 就改"。首次关注后源站通常不会立即更新，二者差异极小；
> 选择"仅非首次"更保守、更符合"用户刚填的链接别动它"直觉。规格采用"仅非首次"。

## 5. 代码改动点

### 5.1 新增识别/替换函数

新建 `internal/episode/playurl.go`（与 `episode.go` 同包，集数解析与 URL 集数是相关概念）：

- `func HasEpisodeInURL(playURL string) (ep int, ok bool)`：返回链接中识别到的集数位。
  `ok=false` 表示不匹配或解析失败。
- `func ReplaceEpisodeInURL(playURL string, newEp int) string`：把命中的集数位替换为 `newEp`。
  不命中或 `newEp<=0` 时原样返回。
  - 内部用 `url.Parse`，仅改 path 末段；query/fragment/host 不动。
  - 替换后若末尾原本有 `/`，保留 `/`。

> 放在 `episode` 包而非新建 `playurl` 包：识别逻辑只依赖标准库 + 复用本包常量；
> 集数语义与 `ParseEpisode` 同域，避免过细拆分。包内测试 `playurl_test.go`。

### 5.2 scheduler.CheckUpdates 循环内追加

在 `if latestRemarks != a.CurrentRemarks { UpdateCurrentRemarks(...) }` 之后追加一段：

```
if a.LastNotifiedRemarks != "" {  // 仅非首次关注
    if oldEp, ok := episode.HasEpisodeInURL(a.PlayURL); ok {
        if newEp, pOk := episode.ParseEpisode(latestRemarks); pOk && newEp > 0 && newEp != oldEp {
            newURL := episode.ReplaceEpisodeInURL(a.PlayURL, newEp)
            if err := store.UpdateAnimePlayURL(s.db, a.ID, newURL); err != nil {
                log.Printf("[scheduler] 更新动漫 play_url 失败 (id=%d): %v", a.ID, err)
            }
        }
    }
}
```

### 5.3 store 层

`UpdateAnimePlayURL` 已存在（`internal/store/anime.go`），无需新增/迁移。

### 5.4 前端、配置、迁移

- 前端无需改动：列表直接读 `a.play_url`，更新后下次刷新即生效。
- 不加配置开关（默认开），与 `current_remarks` 自动刷新保持一致风格。
- 无需 DB schema 迁移：复用现有 `play_url` 列。

## 6. 测试

`internal/episode/playurl_test.go`（TDD 先写）：

- `HasEpisodeInURL` 用例覆盖上表全部 7 行（含不命中返回 ok=false）。
- `ReplaceEpisodeInURL` 用例：
  - `https://nmsp9.cc/play/256128-4-33/` + 88 → `https://nmsp9.cc/play/256128-4-88/`
  - `https://nmsp9.cc/play/256128-4-33`（无尾斜杠） + 88 → `...256128-4-88`
  - 带 fragment/query 替换后保留：`https://x.com/p/1-2-5?a=1#b` + 9 → `https://x.com/p/1-2-9?a=1#b`
  - 不命中链接 + 任意 → 原样返回
  - `newEp<=0` → 原样返回

`scheduler` 层（可选，已有 update_test.go 框架）：不新增集成测试——
play_url 更新依赖 `HasEpisodeInURL`/`ReplaceEpisodeInURL` 与已有 `DecideUpdate`，
核心逻辑在 episode 包单测已覆盖；scheduler 调用链简单且无新分支判定值得专门测。
若实现中发现分支变复杂再补。

## 7. 验证

- `go test ./internal/episode/...` 通过。
- `go test ./...` 全量通过。
- `go build ./cmd/server/` 成功。
- 手动验证：构造一条 `play_url=https://nmsp9.cc/play/256128-4-33/`，
  在源站 remarks 变化触发一次 `CheckUpdates`，确认库中 play_url 集数位被更新。

## 8. 影响范围与风险

- 影响文件：`internal/episode/playurl.go`（新）、`playurl_test.go`（新）、
  `internal/scheduler/scheduler.go`（追加 ~10 行）。
- 风险：误判集数位。缓解：识别规则严格（末段纯数字 + ≥3 段），并要求解析出可信 newEp。
  无法识别的链接（如 B 番）零影响。
- 不影响现有推送/基线/已看判定逻辑。
