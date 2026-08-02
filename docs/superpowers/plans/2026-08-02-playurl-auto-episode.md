# 播放链接按集数自动更新 实现计划

> **面向 AI 代理的工作者：** 必需子技能：使用 superpowers:subagent-driven-development（推荐）或 superpowers:executing-plans 逐任务实现此计划。步骤使用复选框（`- [ ]`）语法来跟踪进度。

**目标：** 当源站 `current_remarks` 刷新出新集数时，自动把动漫 `play_url` 末段集数位替换为最新集数，使跳转直达当前集。

**架构：** 在 `internal/episode` 包新增两个纯函数（识别 + 替换集数位），不引入新包、不加配置、不动 DB schema。`scheduler.CheckUpdates` 在写完 `current_remarks` 之后、推送之前，对"非首次关注"的动漫尝试更新 `play_url`，复用已有的 `store.UpdateAnimePlayURL`。

**技术栈：** Go 1.25（module `github.com/user/anime-tip`），标准库 `net/url` + `strconv` + `strings`。表格驱动测试（与 `episode_test.go` / `update_test.go` 风格一致）。

---

## 文件结构

| 文件 | 动作 | 职责 |
|---|---|---|
| `internal/episode/playurl.go` | 新建 | `HasEpisodeInURL` / `ReplaceEpisodeInURL` 两个导出函数 + 包内私有 helper `episodeSegment`。仅依赖标准库，不 import 本项目其他包。 |
| `internal/episode/playurl_test.go` | 新建 | 两个函数的表格驱动测试，覆盖规格第 2 节全部识别用例与第 6 节全部替换用例。 |
| `internal/scheduler/scheduler.go` | 修改 | ① import 块加入 `"github.com/user/anime-tip/internal/episode"`；② `CheckUpdates` 循环内、写完 `current_remarks` 之后追加 ~10 行 play_url 更新逻辑。 |

**设计要点：**

- `episodeSegment` 一次解析出替换所需的全部信息（`*url.URL`、path 段切片、末段 `-` 切片、是否尾斜杠、是否命中），供两个导出函数复用，避免重复解析逻辑（DRY）。其返回值在任务 1 定义时即定型，任务 2 直接复用，无需回头改签名。
- 集数识别规则严格：path 末段按 `-` 切片**必须 ≥3 段**且**最末段为纯数字**才命中。B 番 `ep3537934`、纯数字单段 `12345` 均不命中，零影响。
- `ReplaceEpisodeInURL` 通过 `url.Parse` + 重设 `u.Path` + `u.String()` 实现替换，`RawQuery` / `Fragment` / `Host` 由 `url.URL` 结构自动原样保留；尾斜杠在重组 path 时显式补回。
- scheduler 复用 `episode.ParseEpisode(latestRemarks)` 解析本轮集数（**不**复用 `DecideUpdate` 返回的 `newEpisode`——后者在"相等/回退/无法解析"分支里会回退为基线值，不代表本轮最新集数）。
- 守卫 `a.LastNotifiedRemarks != ""` 排除首次关注，避免误动用户刚填的链接。

---

## 任务 1：`HasEpisodeInURL` —— 识别播放链接中的集数位

**文件：**
- 创建：`internal/episode/playurl_test.go`
- 创建：`internal/episode/playurl.go`

- [ ] **步骤 1：编写失败的测试**

创建 `internal/episode/playurl_test.go`，写入 `TestHasEpisodeInURL`。用例覆盖规格第 2 节识别规则表的全部 7 行：

```go
package episode

import "testing"

func TestHasEpisodeInURL(t *testing.T) {
	cases := []struct {
		name    string
		playURL string
		wantEp  int
		wantOk  bool
	}{
		// 命中：末段纯数字（带尾斜杠）
		{"末段纯数字带斜杠", "https://nmsp9.cc/play/256128-4-33/", 33, true},
		// 命中：末段纯数字（无尾斜杠）
		{"末段纯数字无斜杠", "https://nmsp9.cc/play/256128-4-33", 33, true},
		// 命中：fragment 不参与识别，但保留（这里只验识别）
		{"带fragment仍命中", "https://nmsp9.cc/play/256128-4-33#part=a", 33, true},
		// 不命中：B 番末段 ep3537934 非纯数字
		{"B番不命中", "https://www.bilibili.com/bangumi/play/ep3537934?spm_id_from=foo", 0, false},
		// 命中：末段 9 纯数字（前两段非数字也行）
		{"字母段后数字段", "https://example.com/play/abc-10-9", 9, true},
		// 不命中：末段无 "-" 多段结构（单段纯数字）
		{"单段数字不命中", "https://example.com/v/12345", 0, false},
		// 不处理：空串
		{"空串不处理", "", 0, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			gotEp, gotOk := HasEpisodeInURL(c.playURL)
			if gotEp != c.wantEp || gotOk != c.wantOk {
				t.Errorf("HasEpisodeInURL(%q) = (%d, %v), want (%d, %v)",
					c.playURL, gotEp, gotOk, c.wantEp, c.wantOk)
			}
		})
	}
}
```

- [ ] **步骤 2：运行测试验证失败**

运行：`go test ./internal/episode/... -run TestHasEpisodeInURL -v`
预期：编译失败，报错 `undefined: HasEpisodeInURL`（函数尚未实现）。

- [ ] **步骤 3：编写最少实现代码**

创建 `internal/episode/playurl.go`。包含私有 helper `episodeSegment`（为任务 2 的 `ReplaceEpisodeInURL` 预留全部所需返回值）与导出函数 `HasEpisodeInURL`：

```go
package episode

import (
	"net/url"
	"strconv"
	"strings"
)

// episodeSegment 解析 playURL 的 path 末段，返回识别/替换集数位所需的全部信息。
//
// 规则（规格第 2 节）：path 末段（去尾斜杠后）按 "-" 切片，
// 仅当切片数 ≥ 3 且最末切片为纯数字时视为命中集数位。
//
// 返回：
//
//	u           = 解析后的 *url.URL（解析失败时为 nil）
//	segments    = path（去尾斜杠后）按 "/" 的切片；trimmed 为空时为 nil
//	parts       = 末段按 "-" 的切片；末段为空时为 nil
//	hasTrailing = 原 path 是否以 "/" 结尾（替换时需补回）
//	matched     = 是否命中集数识别规则
func episodeSegment(playURL string) (u *url.URL, segments []string, parts []string, hasTrailing bool, matched bool) {
	u, err := url.Parse(playURL)
	if err != nil || u == nil {
		return nil, nil, nil, false, false
	}
	path := u.Path
	hasTrailing = strings.HasSuffix(path, "/")
	trimmed := strings.TrimSuffix(path, "/")
	if trimmed == "" {
		return u, nil, nil, hasTrailing, false
	}
	segments = strings.Split(trimmed, "/")
	last := segments[len(segments)-1]
	parts = strings.Split(last, "-")
	if len(parts) < 3 {
		return u, segments, parts, hasTrailing, false
	}
	if _, err := strconv.Atoi(parts[len(parts)-1]); err != nil {
		return u, segments, parts, hasTrailing, false
	}
	return u, segments, parts, hasTrailing, true
}

// HasEpisodeInURL 返回链接中识别到的集数位。
// ok=false 表示 play_url 不符合集数识别规则（见规格第 2 节）或为空串。
func HasEpisodeInURL(playURL string) (ep int, ok bool) {
	_, _, parts, _, matched := episodeSegment(playURL)
	if !matched {
		return 0, false
	}
	// matched=true 时 parts 最末段必为纯数字（episodeSegment 已校验）
	n, _ := strconv.Atoi(parts[len(parts)-1])
	return n, true
}
```

- [ ] **步骤 4：运行测试验证通过**

运行：`go test ./internal/episode/... -run TestHasEpisodeInURL -v`
预期：PASS，全部 7 个子用例通过。

- [ ] **步骤 5：Commit**

```bash
git add internal/episode/playurl.go internal/episode/playurl_test.go
git commit -m "feat(episode): 新增 HasEpisodeInURL 识别播放链接集数位"
```

---

## 任务 2：`ReplaceEpisodeInURL` —— 替换集数位为新集数

**文件：**
- 修改：`internal/episode/playurl_test.go`（追加 `TestReplaceEpisodeInURL`）
- 修改：`internal/episode/playurl.go`（追加 `ReplaceEpisodeInURL`，复用任务 1 的 `episodeSegment`）

- [ ] **步骤 1：编写失败的测试**

在 `internal/episode/playurl_test.go` 末尾追加 `TestReplaceEpisodeInURL`。用例覆盖规格第 6 节全部替换场景：

```go
func TestReplaceEpisodeInURL(t *testing.T) {
	cases := []struct {
		name    string
		playURL string
		newEp   int
		want    string
	}{
		// 带尾斜杠：替换并保留尾斜杠
		{"带斜杠替换", "https://nmsp9.cc/play/256128-4-33/", 88, "https://nmsp9.cc/play/256128-4-88/"},
		// 无尾斜杠：替换后仍无尾斜杠
		{"无斜杠替换", "https://nmsp9.cc/play/256128-4-33", 88, "https://nmsp9.cc/play/256128-4-88"},
		// query 与 fragment 保留
		{"保留query与fragment", "https://x.com/p/1-2-5?a=1#b", 9, "https://x.com/p/1-2-9?a=1#b"},
		// 不命中链接：原样返回
		{"不命中原样返回", "https://www.bilibili.com/bangumi/play/ep3537934?spm_id_from=foo", 88, "https://www.bilibili.com/bangumi/play/ep3537934?spm_id_from=foo"},
		// 单段数字不命中：原样返回
		{"单段数字原样返回", "https://example.com/v/12345", 88, "https://example.com/v/12345"},
		// newEp<=0：原样返回（即便链接命中）
		{"newEp非正原样返回", "https://nmsp9.cc/play/256128-4-33/", 0, "https://nmsp9.cc/play/256128-4-33/"},
		// newEp 负数同样原样返回
		{"newEp负数原样返回", "https://nmsp9.cc/play/256128-4-33/", -1, "https://nmsp9.cc/play/256128-4-33/"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := ReplaceEpisodeInURL(c.playURL, c.newEp)
			if got != c.want {
				t.Errorf("ReplaceEpisodeInURL(%q, %d) = %q, want %q",
					c.playURL, c.newEp, got, c.want)
			}
		})
	}
}
```

- [ ] **步骤 2：运行测试验证失败**

运行：`go test ./internal/episode/... -run TestReplaceEpisodeInURL -v`
预期：编译失败，报错 `undefined: ReplaceEpisodeInURL`。

- [ ] **步骤 3：编写最少实现代码**

在 `internal/episode/playurl.go` 末尾追加 `ReplaceEpisodeInURL`。复用任务 1 已定义的 `episodeSegment`（其返回的 `segments` / `parts` / `hasTrailing` 直接拿来重组 path，无需二次解析）：

```go
// ReplaceEpisodeInURL 把命中的集数位替换为 newEp，保留其余 path 段与 query/fragment/host。
// 不命中（含空串）或 newEp<=0 时原样返回 playURL，不做任何改动。
func ReplaceEpisodeInURL(playURL string, newEp int) string {
	if newEp <= 0 {
		return playURL
	}
	u, segments, parts, hasTrailing, matched := episodeSegment(playURL)
	if !matched || u == nil || len(segments) == 0 {
		return playURL
	}
	parts[len(parts)-1] = strconv.Itoa(newEp)
	segments[len(segments)-1] = strings.Join(parts, "-")
	newPath := strings.Join(segments, "/")
	if hasTrailing {
		newPath += "/"
	}
	u.Path = newPath
	return u.String()
}
```

- [ ] **步骤 4：运行测试验证通过**

运行：`go test ./internal/episode/... -v`
预期：PASS，`TestHasEpisodeInURL` 与 `TestReplaceEpisodeInURL` 全部子用例通过。

- [ ] **步骤 5：Commit**

```bash
git add internal/episode/playurl.go internal/episode/playurl_test.go
git commit -m "feat(episode): 新增 ReplaceEpisodeInURL 替换链接集数位"
```

---

## 任务 3：scheduler 在检测到新集数时自动更新 `play_url`

**文件：**
- 修改：`internal/scheduler/scheduler.go`（import 块第 12-15 行附近；循环体第 92 行 `}` 之后追加逻辑）

- [ ] **步骤 1：在 `scheduler.go` 的 import 块加入 `episode` 包**

`internal/scheduler/scheduler.go` 当前 import 块（第 3-15 行）不包含 `episode`（注意：同包的 `update.go` 单独 import 了 `episode`，但 Go 按文件维度要求 import）。把 `episode` 追加到内部包分组：

```go
import (
	"database/sql"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/robfig/cron/v3"
	"github.com/user/anime-tip/internal/crawler"
	"github.com/user/anime-tip/internal/episode"
	"github.com/user/anime-tip/internal/notify"
	"github.com/user/anime-tip/internal/store"
)
```

- [ ] **步骤 2：在 `CheckUpdates` 循环内追加 play_url 更新逻辑**

在写完 `current_remarks` 的 `if` 块（`scheduler.go:88-92`）结束之后、`shouldNotify` 判定（`scheduler.go:94`）之前，插入以下逻辑。它读取的是循环内已有的 `a`（当前动漫）、`latestRemarks`（本轮抓到的 `vod_remarks`）、`s.db`，不引入新变量：

```go
		// 自动更新 play_url 集数位（与推送/基线解耦）：
		// 仅非首次关注（LastNotifiedRemarks != ""）才尝试，避免误动用户刚填的链接。
		if a.LastNotifiedRemarks != "" {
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

> 说明：此处重新调用 `episode.ParseEpisode(latestRemarks)` 取本轮最新集数，**不**复用上面 `DecideUpdate` 返回的 `newEpisode`——后者在"集数相等/回退/无法解析"分支里会回退为基线值（见 `update.go:37,44`），不代表源站当前集数。

- [ ] **步骤 3：编译验证**

运行：`go build ./cmd/server/`
预期：成功，无输出。

- [ ] **步骤 4：全量测试验证**

运行：`go test ./...`
预期：全量 PASS（含 `internal/episode`、`internal/scheduler` 等所有包）。

- [ ] **步骤 5：Commit**

```bash
git add internal/scheduler/scheduler.go
git commit -m "feat(scheduler): 检测到新集数时自动更新 play_url"
```

---

## 验证（对应规格第 7 节）

完成全部任务后，逐条确认：

- [ ] `go test ./internal/episode/...` 通过
- [ ] `go test ./...` 全量通过
- [ ] `go build ./cmd/server/` 成功
- [ ] 手动验证（可选，需源站配合）：构造一条 `play_url=https://nmsp9.cc/play/256128-4-33/` 的记录，触发一次 `CheckUpdates`，确认库中 `play_url` 集数位随 `current_remarks` 变化而更新

---

## 自检

**1. 规格覆盖度：**

| 规格章节 | 对应任务 | 说明 |
|---|---|---|
| §2 识别规则（7 行用例） | 任务 1 步骤 1 | `TestHasEpisodeInURL` 全覆盖，含命中与不命中 |
| §3 集数来源（复用 `ParseEpisode`） | 任务 3 步骤 2 | `episode.ParseEpisode(latestRemarks)`，失败/`newEp<=0` 不改 |
| §4 触发时机与写入策略 | 任务 3 步骤 2 | 写完 `current_remarks` 后、推送前；`newEp != oldEp` 才写；`LastNotifiedRemarks != ""` 排除首次 |
| §5.1 识别/替换函数 | 任务 1 + 任务 2 | `playurl.go` 两个导出函数 + 私有 helper |
| §5.2 scheduler 追加 | 任务 3 | import + 循环内逻辑 |
| §5.3 store 层 | — | `UpdateAnimePlayURL` 已存在（`store/anime.go:75`），无需新增，已在任务 3 直接调用 |
| §5.4 前端/配置/迁移 | — | 无需改动（规格明确） |
| §6 测试 | 任务 1、2 | episode 单测全覆盖；scheduler 不新增集成测试（规格第 6 节末段明确：调用链简单，核心逻辑在 episode 包已覆盖） |
| §7 验证 | 收尾验证清单 | 四条逐项列出 |

无遗漏。

**2. 占位符扫描：** 全部步骤均含可执行代码 / 精确命令 / 明确预期输出，无 "TODO / 适当处理 / 类似任务 N"。

**3. 类型一致性：**

- `episodeSegment` 签名 `(u *url.URL, segments []string, parts []string, hasTrailing bool, matched bool)` 在任务 1 定义，任务 2 的 `ReplaceEpisodeInURL` 原样复用（解构为 `u, segments, parts, hasTrailing, matched`），名称、顺序、类型完全一致。
- 导出函数名 `HasEpisodeInURL` / `ReplaceEpisodeInURL` 在测试（任务 1/2 步骤 1）与实现（步骤 3）、scheduler 调用（任务 3 步骤 2）中拼写一致。
- scheduler 复用的 `episode.ParseEpisode`、`store.UpdateAnimePlayURL`、字段 `a.PlayURL` / `a.LastNotifiedRemarks` / `a.ID` / `s.db` 均与现有代码（`episode.go:21`、`store/anime.go:75`、`model/anime.go:16,20`、`scheduler.go:48`）签名一致。

---

## 影响范围与风险（对应规格第 8 节）

- 影响文件：`internal/episode/playurl.go`（新）、`internal/episode/playurl_test.go`（新）、`internal/scheduler/scheduler.go`（追加 import + ~10 行）。
- 主要风险：误判集数位。缓解：识别规则严格（末段纯数字 + ≥3 段），且要求 `ParseEpisode` 解析出可信 `newEp>0`。无法识别的链接（B 番等）零影响。
- 不影响现有推送 / 通知基线 / 已看判定逻辑（play_url 更新独立于三者）。
