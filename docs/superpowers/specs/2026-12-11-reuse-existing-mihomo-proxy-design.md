# 复用宿主机已有 mihomo 代理设计

日期：2026-12-11
状态：已实施并验证

## 背景

anime-tip 部署在局域网 Linux 主机 192.168.6.3 的 Docker 容器中。数据源 `api.maoyanapi.top` 直连时 TLS SNI 会被重置，必须经代理访问。临时方案指向 Windows 主机 `192.168.6.2:7897`，但该主机有时关机，导致每小时检查全部失败。

排查中发现 Linux 主机上已经有一套独立运行的 mihomo，无需新建代理容器：

- 容器名 `mihomo`，镜像 `metacubex/mihomo:v1.19.21`，由 Portainer 独立栈 `mihomo`（栈 29）管理。
- 使用 host 网络，监听 `7890`（HTTP）、`7891`（SOCKS）、`9090`（external-controller）。
- `allow-lan: true`，未配置 `authentication`。
- 配置绑定挂载于 `/home/docker/Mihomo/config.yaml`（约 494 KB 完整配置，无 `proxy-providers`，mtime 2026-03-29）。

## 目标

- anime-tip 复用宿主机已有 mihomo，不再依赖 Windows 代理。
- 不新建重复代理容器，不修改 mihomo 现有配置，避免影响其他客户端。
- 代理故障时，anime-tip 的检查失败提醒仍能经 Server 酱送达。
- 其他同机或局域网应用可直接使用 `http://192.168.6.3:7890`。

## 架构

```
Linux 主机 192.168.6.3
  mihomo 容器（host 网络）
    - 0.0.0.0:7890  HTTP 代理
    - 0.0.0.0:7891  SOCKS 代理
    - 0.0.0.0:9090  控制 API（yacd 面板）

  anime-tip 容器（bridge 192.168.80.0/20）
    - HTTPS_PROXY=http://192.168.6.3:7890
    - NO_PROXY=sctapi.ftqq.com
```

mihomo 是 host 网络，不参与自定义 Docker 网络，因此不走服务名解析；anime-tip 从 bridge 容器直接访问宿主机局域网 IP 即可。

## 变更内容

`docker-compose.yml` 的 anime-tip 环境变量：

```yaml
environment:
  - PORT=8484
  - CHECK_INTERVAL=0 * * * *
  - SERVER_CHAN_KEY=...
  - VOD_BASE_URL=https://api.maoyanapi.top
  - HTTPS_PROXY=http://192.168.6.3:7890
  - NO_PROXY=sctapi.ftqq.com
```

部署方式：运行中的 anime-tip 容器由本机 Docker context `remote-server`（`ssh://root@192.168.6.3`）直接部署，容器标签中的 compose 路径为 Windows 本地路径，并非 Portainer 栈。因此更新方式为：

```powershell
docker --context remote-server compose up -d
```

mihomo 仍由 Portainer 栈独立管理，本方案不改动它。

## 失败处理

- mihomo 不可用：anime-tip 检查失败，经 Server 酱直连推送首轮提醒（`NO_PROXY` 保证提醒不走代理）。
- 连续失败去重与恢复复位沿用现有 scheduler 逻辑。
- 订阅节点过期：现有 mihomo 配置无自动更新机制，需要手工更新 `/home/docker/Mihomo/config.yaml` 并重启 mihomo。

## 验证结果（2026-12-11）

- 用项目 `crawler.Client` 在 anime-tip 容器内、经 `HTTPS_PROXY=http://192.168.6.3:7890` 请求 `vod_id=144965`，成功返回 `炼气十万年 / 更新至第401集`。
- 更新栈后触发 `POST /api/check`，HTTP 200，响应 `{"message":"检查完成"}`。
- 容器日志显示：`开始检查动漫更新，共 10 部` → `检查结束，耗时 1.704727441s`，无任何 `详情失败` 记录。
- BusyBox `wget` 经代理曾返回 502，属于该客户端自身的代理行为差异；Go 客户端实测正常。

## 风险与后续

- **开放代理**：mihomo 未配置 `authentication` 且 `allow-lan: true`，局域网内任何设备都可通过 7890 使用该代理；9090 控制 API 同样暴露在局域网。若需要收紧，应添加认证并同步更新所有客户端。
- **配置无自动更新**：当前配置不含 `proxy-providers`，节点失效后需手工替换配置。后续可改为订阅提供者模式。
- **依赖宿主机 IP**：若 192.168.6.3 地址变化，需要同步修改 anime-tip 的 `HTTPS_PROXY`。
- 回退：移除 `HTTPS_PROXY` / `NO_PROXY` 后重新部署，或临时指回 `192.168.6.2:7897`。

## 涉及文件

- `docker-compose.yml`：anime-tip 代理环境变量。
- `docs/superpowers/specs/2026-12-11-standalone-mihomo-proxy-design.md`：本设计记录。
