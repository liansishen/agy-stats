# 更新日志

本文件记录 `agy-stats` 各正式版本的主要变更，发布流水线会自动提取对应版本章节作为 GitHub Release 正文。

## [v1.0.1] - 2026-11-23

### 模型归并优化
- 将 Antigravity CLI 的 Orchestrator 规划阶段模型别名自动归并至对应的底层 Gemini 4 基础模型（与现有 `gemini-flash-worker-agy` → `Gemini 4 Hydrogen` 保持一致）：
  - `gemini-pro-orchestrator` / `gemini-pro-orchestrator-carbon` / `Orchestrator (Carbon)` → **Gemini 4 Carbon** (`gemini-4-carbon`)
  - `gemini-pro-orchestrator-neon` / `Orchestrator (Neon)` → **Gemini 4 Neon** (`gemini-4-neon`)
  - `gemini-pro-orchestrator-argon` / `Orchestrator (Argon)` → **Gemini 4 Argon** (`gemini-4-argon`)
- 归并后的 Orchestrator 规划请求自动纳入对应基础模型的分组统计与官方 API 成本估算。

### 存量数据自动迁移
- **多机汇聚服务端 (`agy-stats-server`)**：启动打开 SQLite 数据库时自动检测并重归一化历史 `Orchestrator` 记录，同步刷新 `content_hash` 与增量游标 `server_seq`，已连接的桌面客户端可自动拉取更新，重复上报保持幂等。
- **桌面客户端 (`agy-stats`)**：加载本地磁盘缓存、远端镜像缓存以及拉取服务端变更时均自动执行模型归一化。

### 测试覆盖
- 新增 `NormalizeBaseModel` 全量 Orchestrator 变体单测、服务端存量数据库启动迁移与幂等写入测试、客户端镜像缓存加载归一化测试。

### 升级说明
- 服务端替换 `agy-stats-server` 并重启服务即可自动完成历史数据库迁移；桌面端替换 `agy-stats.exe` 重新启动即可生效。

**完整变更对比**：https://github.com/liansishen/agy-stats/compare/v1.0.0...v1.0.1

## [v1.0.0] - 2026-11-20

### 原生轻量桌面客户端 (`agy-stats`)
- 采用纯 Go 零 CGO 与 MyGo GPU 渲染构建，支持 Windows（无命令行黑框并内嵌多尺寸图标）、Linux 与 macOS。
- 以只读模式增量扫描本机 `~/.gemini/antigravity-cli` SQLite 会话库，搭配本地磁盘缓存与按页懒加载请求详情。
- 支持多时间窗口（今日 / 昨日 / 近 24h / 近 7 天 / 近 30 天 / 全部 / 自定义区间）、按设备与模型筛选、子代理开关、浅色/深色主题切换与一键导出 CSV。
- 提供完整统计指标与可视化视图：请求数、输入/输出/缓存 Token、缓存命中率、官方 API 定价估算金额（USD）、TTFT（含 P50/P95）、总耗时、流式 TPS / 端到端 TPS（支持 Token 加权与算术平均双口径），以及 Token 时间堆叠图、模型对比图、汇总表和详情抽屉。

### 多机汇聚服务端 (`agy-stats-server`)
- 单文件零依赖部署，内置纯 Go SQLite WAL 持久化，按 `conversation_id:gen_idx` 幂等入库并通过单调递增 `server_seq` 实现多设备增量 Push/Pull；客户端断网时自动降级展示本地与远端镜像缓存。
- 支持服务器本机无界面只读直采（`AGY_LOCAL_DATA_DIR`）与 `agy-stats-server push` 单次上报子命令。
- 内嵌零外网 CDN 依赖的响应式 Web 统计面板，支持 Bearer Token 认证与桌面/移动端浏览器访问，与桌面端保持一致的统计口径。

### CI/CD 与多平台发布
- 配置 GitHub Actions 持续集成与 `v*` 标签自动多平台打包、`SHA256SUMS.txt` 校验生成及 GitHub Release 发布流水线。

### 下载说明
- Windows 桌面端：`agy-stats_v1.0.0_windows_amd64.zip`
- Linux / macOS 桌面端：`agy-stats_v1.0.0_<os>_<arch>.tar.gz`
- 多机汇聚服务端（含 Web 面板）：`agy-stats-server_v1.0.0_<os>_<arch>.tar.gz` / `.zip`

**完整提交记录**：https://github.com/liansishen/agy-stats/commits/v1.0.0
