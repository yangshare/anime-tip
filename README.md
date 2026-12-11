# 🍥 anime-tip

动漫更新提醒器——自动追踪关注动漫的更新进度，通过 Server 酱推送微信通知。
<img width="801" height="932" alt="image" src="https://github.com/user-attachments/assets/1ca02f9a-bcb4-4c33-bd78-cc42b2287b5e" />
<img width="799" height="942" alt="image" src="https://github.com/user-attachments/assets/9f87961f-e6d2-425f-a74f-a99d702989fc" />
<img width="811" height="428" alt="image" src="https://github.com/user-attachments/assets/f6ab6a73-677b-4d75-ad88-0e916efc6ffe" />





## 特性

- 🔍 **动漫搜索**：从苹果 CMS（provide/vod 协议）数据源搜索动漫
- 📌 **关注管理**：添加/移除关注，实时查看更新进度
- ⏰ **定时检查**：Cron 定时轮询，检测到更新自动推送
- 📬 **微信通知**：通过 Server 酱将更新推送到微信
- 🌐 **Web 管理界面**：基于 Alpine.js 的轻量单页应用

## 项目结构

```
anime-tip/
├── cmd/server/           # 程序入口
│   └── main.go
├── internal/
│   ├── config/            # 配置加载（.env 文件 + 环境变量）
│   ├── crawler/           # 数据源爬虫客户端（苹果 CMS provide/vod）
│   ├── model/             # 数据模型（Anime、Vod API 响应）
│   ├── notify/            # Server 酱推送
│   ├── scheduler/         # Cron 定时调度器
│   ├── store/             # SQLite 数据库操作
│   └── web/               # Gin HTTP 路由 + Handler
├── web/                   # 前端静态文件（Alpine.js 单页应用）
│   ├── index.html
│   └── static/
│       └── style.css
├── Dockerfile             # 多阶段构建
├── docker-compose.yml
├── Makefile               # 本地构建入口（make build / run / clean）
├── .env.example           # 配置示例（复制为 .env，本地与 Docker 共用）
├── go.mod
└── go.sum
```

## 技术栈

| 层级 | 技术 |
|------|------|
| 后端 | Go 1.25 + Gin |
| 数据库 | SQLite（modernc.org/sqlite，纯 Go 实现，无需 CGO） |
| 定时任务 | robfig/cron/v3 |
| 前端 | Alpine.js 3（CDN 引入，无需构建） |
| 推送 | Server 酱（sctapi.ftqq.com） |
| 容器化 | Docker 多阶段构建 + docker-compose |

## 快速开始

### 环境要求

- Go >= 1.25
- 或者 Docker + Docker Compose

### 方式一：本地运行

```bash
# 克隆项目
git clone https://github.com/user/anime-tip.git
cd anime-tip

# 安装依赖
go mod download

# 配置：复制示例并填入 Server 酱 SendKey 等
cp .env.example .env
# 编辑 .env

# 运行
go run ./cmd/server/
```

启动后访问 `http://localhost:8484`（端口由 `.env` 的 `PORT` 决定）即可打开 Web 管理界面。

> 想要编译后的可执行文件而不是 `go run`？使用 Makefile 统一构建，产物会输出到 `build/` 目录，不会污染项目根目录：
>
> ```bash
> make build      # 编译到 build/anime-tip（Windows 为 build/anime-tip.exe）
> make run        # 直接 go run，不产出二进制
> make clean      # 清理 build/ 与运行时日志
> ```
>
> 程序日志同时输出到标准错误与文件：文件默认 `logs/anime-tip.log`，按大小轮转（10 MB × 7 份），路径由 `.env` 的 `LOG_FILE` 决定，`logs/` 已被 `.gitignore` 忽略。

### 方式二：Docker Compose 部署

```bash
# 克隆项目
git clone https://github.com/user/anime-tip.git
cd anime-tip

# 配置：与本地运行共用同一份 .env
cp .env.example .env
# 编辑 .env，填入 Server 酱 SendKey 等

# 一键启动
docker compose up -d
```

访问 `http://localhost:8484` 打开管理界面。

> compose 通过 `env_file` 读取同目录 `.env`，端口映射与 `PORT` 联动；改动 `.env` 后需重新 `docker compose up -d` 才会同步到容器。
> `HTTPS_PROXY` / `NO_PROXY` 属于部署专属配置，仍写在 `docker-compose.yml` 的 `environment` 中，不放进 `.env`。

## 配置

配置来源只有两个：**`.env` 文件**与**进程环境变量**，本地运行与 Docker 部署共用同一份 `.env`。优先级为：

**内置默认值 < `.env` < 环境变量**（环境变量优先级最高）

### .env 文件

复制示例文件后按需修改：

```bash
cp .env.example .env
```

也可通过命令行参数或环境变量指定其他路径：

```bash
# 命令行参数
go run ./cmd/server/ -env /path/to/.env

# 环境变量
export ENV_FILE=/path/to/.env
```

> 路径解析优先级：`-env` 参数 > `ENV_FILE` 环境变量 > 默认 `.env`。
> 传空字符串（如 `-env ""`）等同未指定，会回退到下一优先级；显式指定的路径若不存在，会回退到默认值 + 环境变量（仅打印提示，不报错）。

> 未在 `.env` 中出现的键使用内置默认值；写成空值（如 `SERVER_CHAN_KEY=`）等于该键不生效，同样不覆盖默认值。
> `.env` 已被 `.gitignore` 忽略，不会意外提交敏感信息（如 SendKey）。

### 配置项

| 键 | 默认值 | 说明 |
|----|--------|------|
| `PORT` | `8080` | HTTP 服务监听端口 |
| `CHECK_CRON` | `0 * * * *` | Cron 表达式，控制定时检查频率（默认每小时整点） |
| `SERVER_CHAN_KEY` | （空） | Server 酱 SendKey，用于推送微信通知 |
| `VOD_BASE_URL` | `https://cj.lziapi.com` | 动漫数据源 API 地址（苹果 CMS provide/vod 协议） |
| `VOD_DETAIL_URL` | （空，使用内置模板） | 详情页地址模板，占位符 `{base}`、`{id}` |
| `DB_PATH` | `anime-tip.db` | SQLite 数据库文件路径（Docker 容器内为镜像默认的 `/data/anime-tip.db`） |
| `LOG_FILE` | `logs/anime-tip.log` | 日志文件路径（按大小轮转） |

> **SendKey 的生效时机**：启动时 `.env` 的 SendKey 会写入数据库，运行时以数据库为准。网页「设置」中修改立即生效，但**重启后会被 `.env` 覆盖回去**；若要禁用推送，请在网页设置里清空，而不是只删 `.env` 中的值。

### Cron 表达式示例

| 表达式 | 含义 |
|--------|------|
| `0 * * * *` | 每小时整点检查 |
| `*/30 * * * *` | 每 30 分钟检查一次 |
| `0 9,21 * * *` | 每天 9:00 和 21:00 检查 |

## API 接口

| 方法 | 路径 | 说明 |
|------|------|------|
| GET | `/api/animes` | 获取关注列表 |
| POST | `/api/animes` | 添加关注 |
| DELETE | `/api/animes/:id` | 取消关注 |
| GET | `/api/search?q=关键词` | 搜索动漫 |
| GET | `/api/settings` | 获取设置 |
| PUT | `/api/settings` | 更新设置 |
| POST | `/api/check` | 手动触发更新检查 |

### 添加关注示例

```bash
curl -X POST http://localhost:8484/api/animes \
  -H "Content-Type: application/json" \
  -d '{"vod_id": 12345, "name": "咒术回战", "cover": "https://...", "current_remarks": "更新至第24集"}'
```

## 工作原理

1. **搜索与关注**：在 Web 界面搜索动漫，点击「关注」添加到监控列表
2. **定时检查**：调度器按 Cron 表达式定时运行，逐个获取关注动漫的最新信息
3. **变化检测**：对比当前 `remarks` 与上次推送时的 `remarks`，不同则判定为有更新
4. **推送通知**：将所有更新汇总为一条消息，通过 Server 酱推送到微信
5. **状态同步**：推送成功后更新数据库中的 `current_remarks` 和 `last_notified_remarks`

> 调度器内置互斥锁，防止手动触发和定时触发并发执行导致重复推送。

## 数据存储

使用 SQLite（WAL 模式），数据文件默认为 `anime-tip.db`，包含两张表：

- **`animes`**：关注的动漫列表（vod_id、名称、封面、当前进度、上次推送进度）
- **`settings`**：键值对配置（如 server_chan_key）

Docker 部署时数据库文件持久化在命名卷 `anime-tip-data` 中。

## 许可证

[MIT](./LICENSE)
