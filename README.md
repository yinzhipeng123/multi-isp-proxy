# Multi ISP Proxy（多网络运营商代理）

[![CI](https://github.com/YudaKusumaID/multi-isp-proxy/actions/workflows/ci.yml/badge.svg)](https://github.com/YudaKusumaID/multi-isp-proxy/actions/workflows/ci.yml)
[![License](https://img.shields.io/github/license/YudaKusumaID/multi-isp-proxy)](LICENSE)

Multi ISP Proxy 是一个运行在本地的 **HTTP / SOCKS5 代理**，能把新的出站连接在多个网络接口之间进行负载均衡。适用于同时拥有多条互联网连接的电脑，例如 Wi-Fi + 网线、Wi-Fi + 手机热点等。

**主要支持 Windows**（带图形界面）。Linux 为实验性支持（命令行），系统代理需手动配置。

---

## 功能特性

- 在 `127.0.0.1:1080` 运行 HTTP 代理（端口可配置）
- 在 `127.0.0.1:1081` 运行 SOCKS5 代理
- 支持**轮询（round-robin）**和**故障转移（failover）**两种负载均衡模式
- 可自动设置/恢复当前用户的 Windows 系统代理
- **图形界面（GUI）**：可视化选择接口、启停代理、查看流量统计
- **系统托盘**：最小化到托盘，右键菜单快速操作（显示主窗口 / 停止代理 / 退出）
- 接口健康检测、流量计数器、连接数统计
- 设置自动保存到 `config.json`（位于 exe 同目录），下次启动自动加载
- 单实例保护 + 崩溃恢复（断电/强制结束后自动恢复系统代理设置）

> **注意**：负载均衡是**按连接**（per-connection）而非按数据包的。一个 TCP 连接始终走同一接口，即使该接口离线也不会无缝迁移到另一个接口。多连接应用（如浏览器）可以同时使用多个接口，但这不等于网络层的链路绑定（bonding）。

---

## 平台支持

| 平台 | 状态 | 系统代理 |
| --- | --- | --- |
| Windows 10/11 | 主要支持（GUI + CLI） | 可选自动设置和恢复 |
| Ubuntu/Linux | 实验性（CLI） | 需手动配置应用 |

SOCKS5 TCP 已支持。SOCKS5 UDP 为实验性，请根据目标应用自行验证。

---

## 使用方法（GUI）

### 1. 启动程序

运行 `MultiISPProxy.exe`，主窗口会显示所有可用的网络接口。

### 2. 选择接口

勾选需要参与负载均衡的接口（至少选 1 个）。可以点"全选"或"取消全选"。

### 3. 配置参数

- **代理地址**：默认 `127.0.0.1:1080`
- **负载均衡模式**：
  - **轮询（Round-Robin）**：新连接依次分配到各接口
  - **故障转移（Failover）**：优先使用第一个接口，不可用时切换
- **自动设置系统代理**（可选）：勾选后自动将 Windows 当前用户的 HTTP 代理指向本工具，取消时自动恢复

### 4. 启动代理

点击 **"启动代理"** 按钮。启动后界面切换到运行视图，显示：

- 各接口的名称、IP、在线状态
- 发送/接收流量统计
- 活跃连接数

### 5. 停止代理

点击 **"停止代理"** 按钮（或右键托盘图标 → 停止代理）。停止后自动恢复系统代理设置（如果之前设置了）。

### 6. 最小化到托盘

点击窗口右上角的 **×** 按钮，程序不会退出，而是**最小化到系统托盘**（右下角紫色闪电图标）。

**托盘操作**（右键点击托盘图标）：

| 菜单项 | 功能 |
| --- | --- |
| 显示主窗口 | 从托盘恢复主窗口 |
| 停止代理 | 停止正在运行的代理 |
| 退出 | 完全退出程序（自动恢复系统代理） |

**左键/双击托盘图标**：直接显示主窗口。

### 7. 设置保存

修改设置后，设置会自动保存到 exe 同目录的 `config.json`：

```json
{
  "addr": "127.0.0.1:1080",
  "mode": "failover",
  "autoSystemProxy": false,
  "selectedIfaces": ["WLAN", "以太网"]
}
```

下次启动时自动加载，并按名称重新匹配接口（即使接口顺序变化）。

---

## 使用方法（CLI / TUI）

```text
multi-isp-proxy [-addr 127.0.0.1:1080] [-allow-remote] [-auth-file PATH] [-version]
```

1. 选择 1 个或多个网络接口
2. 选择轮询或故障转移模式
3. （Windows）选择是否让程序自动设置当前用户 HTTP 代理
4. 按 `r` 重置流量计数器，按 `q` 停止并恢复设置

### 修改端口

```powershell
.\dist\multi-isp-proxy.exe -addr 127.0.0.1:8080
```

默认强制使用回环地址（127.0.0.1）。如需允许远程访问，必须加 `-allow-remote` 并提供认证：

```powershell
$env:MULTI_ISP_PROXY_AUTH = "proxy-user:你的密码"
.\dist\multi-isp-proxy.exe -addr 0.0.0.0:1080 -allow-remote
```

远程模式应配合操作系统防火墙限制访问来源，本工具不适合直接暴露在公网上。详见 [SECURITY.md](SECURITY.md)。

---

## 从源码构建

Go 版本以 [`go.mod`](go.mod) 声明为准。

```sh
git clone https://github.com/yinzhipeng123/multi-isp-proxy.git
cd multi-isp-proxy
go mod download
```

### 构建 GUI（Windows）

```powershell
New-Item -ItemType Directory -Force dist | Out-Null
go build -tags "desktop,production" -ldflags "-H windowsgui" -o dist\MultiISPProxy.exe ./gui
.\dist\MultiISPProxy.exe
```

### 构建 CLI / TUI

Windows PowerShell：

```powershell
go build -o dist\multi-isp-proxy.exe ./cmd/multi-isp-proxy
.\dist\multi-isp-proxy.exe
```

Linux：

```sh
mkdir -p dist
go build -o dist/multi-isp-proxy ./cmd/multi-isp-proxy
./dist/multi-isp-proxy
```

构建产物放在 `dist/` 目录，该目录已被 Git 忽略。

---

## 日志

程序日志写入用户缓存目录，超过 5 MiB 时自动轮转为 `.1`：

- **Windows**：`%LocalAppData%\multi-isp-proxy\multi-isp-proxy.log`
- **GUI 日志**：`%LocalAppData%\multi-isp-proxy\gui.log`
- **Linux**：`$XDG_CACHE_HOME/multi-isp-proxy/multi-isp-proxy.log`

---

## 崩溃恢复与单实例

- 每个用户只能运行一个实例（通过文件锁保护）
- 修改 Windows 代理设置前，程序会先写入恢复日志
- 断电或强制结束后，下次启动会先恢复之前的代理设置
- 如果崩溃后代理设置已被外部修改，恢复会放弃覆盖并保留日志供人工检查

典型 Windows 文件：

- `%AppData%\multi-isp-proxy\instance.lock` — 单实例锁
- `%AppData%\multi-isp-proxy\proxy-recovery.json` — 代理恢复日志

**不要**在 Multi ISP Proxy 正在控制系统代理时删除恢复日志。

---

## 架构

运行时所有权、依赖方向、生命周期不变量和协议边界见 [docs/architecture.md](docs/architecture.md)。

```
┌─────────────────────────────────────────────┐
│  GUI (Wails v2)  /  CLI (TUI)               │
├─────────────────────────────────────────────┤
│  internal/app.Session                        │
│  ├── proxy.Server (HTTP + SOCKS5)           │
│  ├── balancer (RoundRobin / Failover)        │
│  ├── netif (接口发现 + 健康检测)             │
│  ├── sysproxy (Windows 系统代理管理)         │
│  └── instance (单实例锁)                     │
└─────────────────────────────────────────────┘
```

---

## 开发

提交 PR 前请运行：

```sh
gofmt -w .
go mod tidy
go vet ./...
go test -race ./...
```

CI 在 Linux 上运行格式检查、模块一致性、vet、测试和竞态检测，在 Windows 上运行原生测试。

## 贡献

见 [CONTRIBUTING.md](CONTRIBUTING.md)。

## License

[MIT License](LICENSE)
