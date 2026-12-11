# 统一配置来源为 .env 设计

日期：2026-12-11
状态：本地已实施并验证；Docker 部署待执行

## 背景

anime-tip 目前的配置来源有四条，是同名文件在两种部署方式下行为不一致的根源：

1. **内置默认值**（`internal/config/config.go`），总是兜底；
2. **`config.yaml`**，Go 程序读取，但仅本地运行时生效——Docker 运行阶段只复制二进制与 `web/`（`Dockerfile:17-18`），compose 也未挂载该文件，容器内 `./config.yaml` 不存在而静默跳过；
3. **进程环境变量**，Docker 部署实际生效的那条（compose `environment` + Dockerfile `ENV`）；
4. **`settings` 表（SQLite）**，运行时读 SendKey 的真实来源（`internal/scheduler/scheduler.go:76,193`、`internal/web/notify_handler.go:12`），由启动时的配置播种（`cmd/server/main.go:56-60`），网页端也可修改。

`config.yaml` 已加入 `.gitignore` 但本地仍存在一份，内含**过期 SendKey**，与 `.env` 中的新 key 不一致；本地运行会拿旧 key 推送。

`.env` 当前只被 Docker Compose 读取做变量替换，Go 程序本身不认识它——"配置都写在 .env" 仅对 Docker 成立。

## 目标

- `.env` 成为**唯一配置文件**，本地运行与 Docker 部署共用同一份。
- 移除 YAML 支持与历史兼容别名，删掉一整套心智模型与 `goccy/go-yaml` 依赖。
- 优先级明确且可测：**内置默认值 < `.env` < 进程环境变量**。
- 不改变既有对外行为：SendKey 的 DB 播种语义、通知链路、代理隔离（`HTTPS_PROXY`/`NO_PROXY`）保持不变。

## 非目标

- 不改 DB `settings` 表与网页设置面板（SendKey 运行时权威源仍是 DB）。
- 不引入 Dockerfile 的 `LOG_FILE`（本次明确不加，容器日志行为维持现状）。
- 不改代理相关环境变量的归属——它们留在 compose 的 `environment`，属于部署专属项，不进 `.env`。

## 配置模型

### 优先级与空值语义

| 层级 | 来源 | 说明 |
|---|---|---|
| 1（最低） | 代码内置默认值 | 见下表 |
| 2 | `.env` 文件 | 只填充**当前进程环境里不存在**的键 |
| 3（最高） | 进程环境变量 | 本地 `set`/导出，或容器运行时注入 |

- `.env` 中写成空值（`PORT=`）**不覆盖**默认值：环境变量注入层保留现有"非空才覆盖"守卫（`overrideFromEnv`），因此 `.env` 留空某项（如 SendKey）等于使用默认值/不启用。
- 同一份 `.env` 会被两个解析器读取：Compose（做 `${VAR}` 替换）与 godotenv（应用读取）。两者行为接近但不等同，故 `.env` 语法约束为：**每行 `KEY=value` 平铺，不使用引号、不使用 `$`**（Compose 会对 `$` 做插值，godotenv 不会；含 `$` 的值会被两者解析出不同结果）。

### 配置键清单

| 键 | 内置默认值 | 说明 |
|---|---|---|
| `PORT` | `8080` | HTTP 监听端口 |
| `CHECK_CRON` | `0 * * * *` | 定时检查 cron（每小时整点） |
| `SERVER_CHAN_KEY` | 空 | Server 酱 SendKey；空则跳过推送 |
| `VOD_BASE_URL` | `https://cj.lziapi.com` | 数据源根地址（苹果 CMS provide/vod） |
| `VOD_DETAIL_URL` | 空（用内置模板） | 详情页模板，占位符 `{base}` `{id}` |
| `DB_PATH` | `anime-tip.db` | SQLite 文件路径（容器内由 Dockerfile `ENV` 提供 `/data/anime-tip.db`） |
| `LOG_FILE` | `logs/anime-tip.log` | 日志文件路径（lumberjack 轮转） |

**移除的键**：`CHECK_INTERVAL`（改用 `CHECK_CRON`）、`KEKE9_BASE_URL` 及其 YAML 形态 `keke9_base_url`。二者均为历史兼容别名，本次一并清理。

## .env 解析规则

- 依赖 `github.com/joho/godotenv`（MIT，零传递依赖）。选它的理由：`.env` 由 Windows 手写（CRLF 行尾），值含空格（`CHECK_CRON=0 * * * *`），godotenv 已正确处理 CRLF、引号、注释与 `export` 前缀，自写解析器正是在这些边界上埋雷。构建期需联网拉包，Dockerfile 已设 `GOPROXY=goproxy.cn`。
- 使用 `godotenv.Load`（**非覆盖**语义：已存在的环境变量键——包括值为空的键——一律不动）。
- 路径解析优先级：`-env` 参数 > `ENV_FILE` 环境变量 > 默认 `.env`（相对工作目录）。与旧 `-config`/`CONFIG_PATH` 一一对应，保留本机多套配置（如 `.env.local`）的能力。
- 文件不存在：**不报错、静默跳过**（本地无 `.env` 可跑，容器内无 `.env` 文件属正常）；但**显式指定**的路径不存在时打印一行提示到 stderr。
- 解析失败（格式错误）：**致命错误**，直接启动失败（fail-fast，避免半截配置进入系统，沿用原 YAML 的处理）。

## 变更内容

### `internal/config/config.go`

- `Config` 结构体：删除全部 yaml tag、删除 `Keke9BaseURL` 字段；保留七个字段。
- `Load(envPath string) (*Config, error)` 流程：默认值 → 解析 `.env` 路径并 `godotenv.Load` → `overrideFromEnv`（去掉两个别名分支）→ `VodBaseURL` 空值兜底。
- `resolveConfigPath` 改名 `resolveEnvPath`，读 `ENV_FILE`。

### `cmd/server/main.go`

- `-config` 参数改为 `-env`（说明文字同步：默认 `.env`，可用 `ENV_FILE` 覆盖）。

### `go.mod`

- 移除 `github.com/goccy/go-yaml` 的**直接**引用，加入 `github.com/joho/godotenv`。
- 实施后 `goccy/go-yaml` 仍在依赖图中，但已降为**间接**依赖：gin 的 `binding` 包自身需要它（`go mod why` 可证）。这是预期结果，不是遗漏。

### `docker-compose.yml`

```yaml
name: anime-tip
services:
  anime-tip:
    build: .
    env_file:
      - .env
    ports:
      - "${PORT:-8484}:${PORT:-8484}"
    volumes:
      - anime-tip-data:/data
    environment:
      # 部署专属项，不进 .env（本地运行不适用）
      - HTTPS_PROXY=http://192.168.6.3:7890
      - NO_PROXY=sctapi.ftqq.com
    restart: unless-stopped

volumes:
  anime-tip-data:
```

- `env_file` 由 Compose CLI 在**本地**读取并把变量随容器创建请求发往远端引擎，因此在 `docker --context remote-server` 部署下可靠（bind mount 由服务端解析路径，这正是"挂载 .env 进容器"方案被否的原因）。
- 端口映射与 `.env` 的 `PORT` 联动，改端口只需改 `.env` 一处；`${PORT:-8484}` 的默认值保证 `.env` 缺失时 compose 仍可启动。
- `environment` 优先级高于 `env_file`，代理变量不会被 `.env` 意外覆盖。

### `Dockerfile`

- `ENV CHECK_INTERVAL="0 * * * *"` 改为 `ENV CHECK_CRON="0 * * * *"`（别名移除后的必然跟随；镜像内默认值保留，实际由 `.env` 提供）。

### `.dockerignore`（新增）

- 构建上下文此前没有排除规则，`COPY . .` 会把 `.env`（含 SendKey）随上下文发给 builder。新增 `.dockerignore` 排除 `.env` / `.env.*`、`.git`、`.claude`、`.codegraph`、`*.db`、`*.exe`、`build/`、`logs/`、`docs/` 等。
- 构建所需路径（`go.mod`、`go.sum`、`cmd/`、`internal/`、`web/`）均不在排除之列；最终镜像本就不含 `.env`，此改动消除的是构建缓存中的密钥残留并缩小上下文体积。

### `.env.example`（重写）

```dotenv
# anime-tip 配置：本地运行与 Docker Compose 共用同一份本文件。
# 复制为 .env 后按需修改（.env 已被 .gitignore 忽略，切勿提交）。
#
# 优先级：内置默认值 < .env < 进程环境变量
# 语法：每行 KEY=value 平铺，不要使用引号或 $ 符号。

# HTTP 监听端口
PORT=8484

# 定时检查 cron 表达式（默认每小时整点）
CHECK_CRON=0 * * * *

# Server 酱 SendKey（https://sct.ftqq.com 获取）；留空则不推送
SERVER_CHAN_KEY=

# 动漫数据源根地址（苹果 CMS provide/vod 采集协议）
VOD_BASE_URL=https://api.maoyanapi.top

# 以下一般无需修改，按需取消注释
# VOD_DETAIL_URL={base}/index.php/vod/detail/id/{id}.html
# DB_PATH=anime-tip.db
# LOG_FILE=logs/anime-tip.log
```

### `README.md`

- 「快速开始」的两种方式改为：复制 `.env.example` 为 `.env` 后 `go run ./cmd/server/`（本地）或 `docker compose up -d`（Docker）。
- 「配置」章节只讲 `.env`：优先级说明、路径解析（`-env` > `ENV_FILE` > `.env`）、完整键表（补上此前漏掉的 `LOG_FILE`）。
- 删除 YAML 配置文件、`CONFIG_PATH`、`-config` 相关段落。
- 修正过时描述：日志已由 lumberjack 落盘（原文档称"仅标准输出，需重定向"）。
- 补一句 SendKey 的 DB 播种说明（见下节）。

### `.gitignore`

- 删除 `config.yaml` 一行（不再支持该文件；`.env` 的忽略规则保留）。

### 删除的文件

- `config.example.yaml`（仓库内）。
- 本地 `config.yaml`（未被 git 跟踪，含过期 SendKey；实施时删除）。

### 内置默认数据源：保持不动

`VOD_BASE_URL` 的代码内置默认值现为 `https://cj.lziapi.com`（该源对 Go 客户端不可用），**本次不修改**：改默认值属于改变对外默认行为，超出"统一配置来源"的范围（见非目标）。可用源由 `.env.example` 显式给出（`https://api.maoyanapi.top`），用户复制 `.env` 即生效。此项如需一并调整，属于独立的小改动，可另行提交。

## SendKey：.env 与 DB 的关系

运行时读 SendKey 的真实来源是 DB（`scheduler` 与 `notify_handler`），`.env` 只在启动时播种。统一后的语义明确为：

- **`.env` 是启动播种值，DB 是运行时权威值**：网页改 Key 依然即时生效，但**重启后会被 `.env` 覆盖回去**（配置即代码，刻意行为，README 中说明）。
- `.env` 中 SendKey 留空 → 不写 DB（维持现状）。即"从 `.env` 删掉 key"不会禁用通知（DB 里旧值仍在）；禁用请到网页设置里清空。
- 不引入第三条规则，不改 DB 播种代码。

## 测试设计

重写 `internal/config/config_test.go`（现有 15 个用例中 YAML 与别名相关的全部替换）。用例清单：

1. 无 `.env`、无环境变量 → 全部默认值（含 `VodBaseURL` 兜底）。
2. `.env` 提供各键 → 生效。
3. 进程环境变量优先于 `.env`。
4. `.env` 中空值不覆盖默认值。
5. `-env` 显式路径生效；路径不存在 → 降级到默认值 + 环境变量且不报错。
6. `ENV_FILE` 指定路径生效。
7. `.env` 解析失败 → 返回错误（fail-fast）。
8. **CRLF 行尾的 `.env`** 能正确解析（Windows 场景）。
9. `CHECK_INTERVAL`、`KEKE9_BASE_URL` 不再被读取（回归保护：设了也不生效）。

测试实现注意：`godotenv.Load` 内部调用 `os.Setenv`，**不受 `t.Setenv` 追踪**，会跨用例污染（前一个用例写入的 `PORT` 会泄漏到后一个用例的环境）。对策：测试 helper 在每个用例开头用 `t.Setenv` 把全部配置键显式置为 `""`——键存在但为空时 godotenv 不会覆盖，而"非空才覆盖"守卫保证默认值生效，从而用例间确定且互不干扰。用例内再用 `t.Setenv` 设置目标值。

## 验证方式

本地：

1. `go test ./...` 全绿。
2. `make run`，确认：监听端口来自 `.env`（`PORT=8484`）；日志显示 cron 表达式与 `.env` 一致；`GET /api/settings` 显示 `server_chan_key` 已被播种为新 key。
3. （可选，会真实发消息）网页点"测试通知"，确认收到微信。

Docker（192.168.6.3）：

1. `docker --context remote-server compose up -d --build`。
2. `docker --context remote-server exec anime-tip env`确认 `PORT`/`CHECK_CRON`/`SERVER_CHAN_KEY` 来自 `env_file`，且 `HTTPS_PROXY`/`NO_PROXY` 未被 `.env` 覆盖。
3. 触发一次 `POST /api/check`，确认数据源经代理访问正常（HTTP 200，日志无"详情失败"）。
4. 改 `.env` 的 `CHECK_CRON` 后重新 `up -d`，确认容器内生效（验证"改一处、两处生效"）。

## 验证结果

本地（2026-12-11）：

- `go build ./...` 通过；`go test ./...` 七个包全绿，其中 `internal/config` 12 个用例覆盖上述测试清单。
- 实机冒烟：项目根目录运行构建产物，日志输出 `anime-tip starting on :8484`、`[scheduler] 定时任务已启动: 0 * * * *`——端口与 cron 均来自 `.env`。
- `GET /api/settings` 返回 `{"key":"server_chan_key","value":"SCT68495TA-…"}`，确认 `.env` 的 SendKey 已播种进 DB。
- 实施中发现并修正一处测试隔离缺陷：`godotenv` 对"已存在的键（即使值为空）"不覆盖，因此测试 helper 必须真正 `os.Unsetenv`（并在用例后恢复原值），而不能用 `t.Setenv(k, "")` 清空——后者会把被测 `.env` 的值一并挡在门外。

Docker（192.168.6.3）：待执行，步骤见上。

## 风险与回退

- **`.env` 双解析器语法约束**：Compose 与 godotenv 对引号、`$`、行内注释的处理存在细微差异；本设计以"平铺 `KEY=value`、不用引号与 `$`"约束规避，`.env.example` 中已注明。
- **本地端口由 8080 变为 8484**：与 Docker 部署一致（访问地址两种模式统一），属刻意变化；如需保留 8080，改 `.env` 的 `PORT` 即可。
- **`env_file` 与 remote context**：依赖 Compose CLI 本地读取 `env_file` 的行为（compose v2 常态）。若实测异常，回退做法是恢复 compose `environment` 显式列变量 + 本地继续用 `.env`。
- **破坏性**：不再支持 `config.yaml`、`-config`、`CONFIG_PATH`、`CHECK_INTERVAL`、`KEKE9_BASE_URL`。仓库外如有旧部署，需同步改用它名。
- **回退**：整体 `git revert` 即可恢复 YAML 支持；本地 `config.yaml` 实施时删除，如需回退可从 git 历史之外自行重建（该文件从未入库）。

## 涉及文件

- `internal/config/config.go`、`internal/config/config_test.go`
- `cmd/server/main.go`
- `go.mod`、`go.sum`
- `docker-compose.yml`、`Dockerfile`
- `.dockerignore`（新增）
- `.env.example`、`.gitignore`、`README.md`
- 删除：`config.example.yaml`
- `docs/superpowers/specs/2026-12-11-unify-config-via-dotenv-design.md`：本设计记录。
