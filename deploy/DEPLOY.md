# Homeserver (Ubuntu x86_64) 部署指南

`agy-stats-server` 为零依赖单文件二进制，集成了：

- 多设备用量增量汇聚 HTTP API（SQLite WAL 持久化）
- Homeserver 本机无界面直采（只读扫描 `~/.gemini/antigravity-cli`）
- 内嵌响应式 Web 统计面板（免 CDN，桌面浏览器与手机均可通过 Tailscale 访问）

## 1. 上传二进制并创建数据目录

将项目编译产物 `dist/agy-stats-server-linux-amd64` 拷贝到 Homeserver：

```bash
scp dist/agy-stats-server-linux-amd64 <user>@<homeserver>:/tmp/agy-stats-server
scp deploy/agy-stats-server.service <user>@<homeserver>:/tmp/agy-stats-server.service
```

登录 Homeserver 执行：

```bash
sudo install -m 0755 /tmp/agy-stats-server /usr/local/bin/agy-stats-server
sudo mkdir -p /var/lib/agy-stats
sudo chown "$USER:$USER" /var/lib/agy-stats
```

## 2. 配置并启动 systemd 服务

先获取 Homeserver 的 Tailscale IPv4 地址和随机密钥：

```bash
tailscale ip -4
openssl rand -hex 24
```

编辑 `/tmp/agy-stats-server.service`：

1. 将 `YOUR_LINUX_USER` 替换为你的实际 Linux 用户名（共 3 处：`User`、`Group`、`AGY_LOCAL_DATA_DIR`）。
2. 将 `AGY_LISTEN` 改为 `<你的TailscaleIP>:8090`（推荐，仅暴露给 Tailnet）或保持 `0.0.0.0:8090`。
3. 将 `AGY_TOKEN` 替换为上面生成的随机密钥（如仅限个人 Tailnet 且不想输密码，可留空 `""`）。

安装并启动服务：

```bash
sudo mv /tmp/agy-stats-server.service /etc/systemd/system/agy-stats-server.service
sudo systemctl daemon-reload
sudo systemctl enable --now agy-stats-server
sudo systemctl status agy-stats-server
```

查看运行日志：

```bash
journalctl -u agy-stats-server -f
```

## 3. 配置桌面端 `agy-stats.exe`

在各台 Windows 电脑上打开 `agy-stats.exe`：

1. 点击右上角 **设置**。
2. 勾选 **启用多机汇聚同步**。
3. 填写：
   - **服务端地址**：`http://<Homeserver-Tailscale-IP>:8090`（或 MagicDNS `http://homeserver:8090`）
   - **访问密钥**：与 `AGY_TOKEN` 一致
   - **本机设备名称**：自定义该电脑名称（如 `公司台式机`、`家里笔记本`）
4. 点击 **测试连接** 确认连通后，点击 **应用并关闭**。

之后每次打开 `agy-stats.exe` 时会自动把本机增量推送到 Homeserver，并拉取 Homeserver 及其他电脑的用量汇总展示；若某台电脑未连 Tailscale，会自动静默降级为纯本地+缓存镜像模式，不影响使用。

## 4. 访问 Web 统计面板

在接入同一个 Tailnet 的任意电脑或手机浏览器中打开：

```text
http://<Homeserver-Tailscale-IP>:8090
```

若配置了 `AGY_TOKEN`，首次访问输入密钥验证一次即可（保存在浏览器本地）。

## 5. 可选：其他无图形界面 Linux 机器单次上报

如果后续还有其他无 GUI 的 Linux 机器也运行了 Antigravity CLI，可直接拷贝同一个 `agy-stats-server` 二进制，按需执行（或加入 cron）：

```bash
/usr/local/bin/agy-stats-server push \
  -server http://<Homeserver-Tailscale-IP>:8090 \
  -token <你的AGY_TOKEN> \
  -device-name DevBox-Linux
```

## 6. 备份

所有多机汇聚数据都保存在单个 SQLite 文件 `/var/lib/agy-stats/stats.db` 中，定期拷贝备份即可。
