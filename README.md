<p align="center">
  <img src="assets/icon.png" alt="agy-stats icon" width="96" height="96">
</p>

<h1 align="center">agy-stats</h1>

<p align="center">
  <strong>Antigravity CLI 本地用量统计桌面端 + 多机汇聚服务端 + 内嵌 Web 统计面板</strong>
</p>

<p align="center">
  纯 Go 零 CGO · 原生桌面 UI · SQLite 只读增量解析 · 多设备聚合 · 响应式 Web 端
</p>

## 功能特性

- **原生轻量桌面客户端 (`agy-stats`)**
  - 基于 [MyGo](https://github.com/egoist/mygo) 原生 GPU 渲染，冷启动秒开、低内存占用，Windows 版无命令行黑框并内嵌高清多尺寸图标。
  - 只读增量扫描本机 `~/.gemini/antigravity-cli` 会话库（`mode=ro`，绝不干扰运行中的 CLI），配合本地磁盘索引缓存与按页懒加载详情。
  - 支持多时间窗口（今日 / 昨日 / 近 24h / 近 7 天 / 近 30 天 / 全部 / 自定义区间）、按设备筛选、按模型筛选、子代理开关与浅色/深色主题。
  - 完整统计指标：请求次数、输入/输出/缓存 Token、缓存命中率、按官方 API 定价估算金额（USD）、TTFT（含 P50/P95）、总耗时、流式 TPS / 端到端 TPS（支持 Token 加权与算术平均双口径）。
  - 可视化 Token 时间分布堆叠图、模型横向对比图、按设备汇总表、按模型汇总表、支持搜索排序的分页请求明细、侧边详情抽屉与一键导出 CSV。

- **多机汇聚服务端 (`agy-stats-server`)**
  - 单文件纯 Go 零依赖部署（内置 `modernc.org/sqlite` WAL 模式），轻松运行在家庭服务器（Homeserver）或 VPS 上，配合 Tailscale / 内网使用免证书维护。
  - 按全局唯一请求 ID (`conversation_id:gen_idx`) 幂等写入，配合服务端单调递增 `server_seq` 游标实现多端毫秒级增量 Push/Pull；桌面端仅在运行时同步，断网时自动降级展示本机与远端镜像缓存。
  - **无图形界面本机直采**：在服务器本机也使用 Antigravity CLI 时，配置 `AGY_LOCAL_DATA_DIR` 即可定时只读直采并入库；另提供 `agy-stats-server push` 子命令供其他无头 Linux 机器单次上报。
  - **内嵌响应式 Web 统计面板**：通过 `//go:embed` 内嵌 HTML/CSS/JS（零外网 CDN 依赖），支持 Bearer Token 门禁、手机与电脑浏览器访问、与桌面端 100% 一致的统计口径。

## 快速开始

### 1. 直接下载预编译版本

前往 [Releases](https://github.com/liansishen/agy-stats/releases) 下载对应平台的压缩包：

- **Windows 桌面端**：`agy-stats_<version>_windows_amd64.zip`（解压后双击 `agy-stats.exe` 即可使用）
- **Linux / macOS 桌面端**：`agy-stats_<version>_<os>_<arch>.tar.gz`
- **多机汇聚服务端（含 Web 面板）**：`agy-stats-server_<version>_linux_amd64.tar.gz`（同时提供 `linux_arm64` / `windows_amd64` / `darwin_arm64`）

### 2. 多机汇聚部署（Ubuntu / Tailscale）

详见 [deploy/DEPLOY.md](deploy/DEPLOY.md) 与 systemd 模板 [deploy/agy-stats-server.service](deploy/agy-stats-server.service)。

简要步骤：

1. 将 `agy-stats-server` 放到服务器 `/usr/local/bin/agy-stats-server`，配置监听地址、SQLite 路径、`AGY_TOKEN` 与可选的 `AGY_LOCAL_DATA_DIR` 并以 systemd 启动。
2. 在各台电脑打开 `agy-stats`，进入右上角 **设置 -> 多机汇聚同步**，勾选启用并填入服务端地址与密钥，点 **测试连接** 并保存。
3. 在手机或电脑浏览器直接访问 `http://<server-ip>:8090` 即可查看多机汇总 Web 面板。

## 从源码构建

需要 Go `1.27+`（纯 Go，无需 CGO / C 编译器）：

```bash
# 运行全部测试
go test -count=1 ./...

# 编译 Windows 无黑框桌面端（自动链接 cmd/agy-stats/resource_windows_amd64.syso 图标）
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -ldflags="-H windowsgui -s -w" -o agy-stats.exe ./cmd/agy-stats

# 交叉编译 Linux x86_64 服务端（含内嵌 Web 端与本机直采）
GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -ldflags="-s -w" -o agy-stats-server ./cmd/agy-stats-server
```

## CI 与自动发布

- `.github/workflows/ci.yml`：每次推送到 `main` 或提交 Pull Request 时自动执行 `go vet`、`go test -race` 与全平台交叉编译校验。
- `.github/workflows/release.yml`：推送形如 `v1.0.0` 的 Git Tag 时，自动跑全量测试、构建各平台客户端与服务端归档包、生成 `SHA256SUMS.txt`，并从 `CHANGELOG.md` 提取对应版本说明（未匹配时自动回退为提交记录摘要）发布 GitHub Release。

## License

[MITNC-1.0](LICENSE) (`LicenseRef-MITNC-1.0`)
