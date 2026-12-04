# Proposal

## Why

项目即将进入 Windows 图形界面（GUI）开发阶段。在动手实现之前，需要在 OpenSpec 中固化对项目现状的理解：技术栈、模块组成、生命周期、启动/停止顺序、系统代理事务与崩溃恢复、安全边界、测试方法。同时明确 GUI 开发的硬性约束，防止后续变更破坏现有 CLI/TUI 功能、重复实现代理核心或破坏 Windows 系统代理的恢复机制。

本变更是**基线记录 + 约束声明**，不修改任何业务代码。

## What Changes

- 在 OpenSpec 中新增 `proxy-core` 能力，完整记录现有代理核心（`internal/proxy`）的行为：HTTP CONNECT、HTTP 转发、SOCKS5、认证、监听安全策略、连接统计、生命周期不变量。
- 新增 `interface-management` 能力，记录网络接口发现、健康探测、流量计数与平台差异（Windows 友好名/网关来自 PowerShell，Linux 直接取 `net.Interfaces`）。
- 新增 `load-balancing` 能力，记录 Round-Robin 与 Failover 两种策略的候选顺序、健康过滤、降级兜底行为。
- 新增 `session-lifecycle` 能力，记录 `app.Session` 的启动顺序（监听就绪 → 系统代理事务 → 健康监控）、停止幂等性、失败回滚可重试性、崩溃恢复（journal）流程。
- 新增 `system-proxy` 能力，记录 Windows 注册表事务、恢复日志（recovery journal）、外部改动冲突拒绝、Linux 不支持自动配置。
- 新增 `single-instance` 能力，记录 per-user 文件锁、PID 探活、过期锁清理。
- 新增 `cli-tui` 能力，记录现有命令行参数、Bubbletea TUI 阶段流转、按键处理、清理顺序。
- 新增 `gui-integration-constraints` 能力，声明 GUI 开发必须遵守的约束：复用代理核心、保留 CLI/TUI、不重复实现、不破坏恢复机制、禁止 Mock/假数据、保证原功能不回归。
- 记录现有 `gui/` 目录（Wails v2 实验代码）的状态：它**不是**正式交付物，后续 GUI 变更需重新审视其是否符合上述约束。

## Capabilities

### New Capabilities

- `proxy-core`: HTTP CONNECT / HTTP 转发 / SOCKS5 代理、认证、监听地址安全策略、连接与字节计数、Server 生命周期。
- `interface-management`: 网络接口发现、IPv4 过滤、友好名与网关填充（平台相关）、健康探测（1.1.1.1:443 → 8.8.8.8:53）、并发 Monitor、流量计数器。
- `load-balancing`: `balancer.Strategy` 接口、Round-Robin 轮转、Failover 优先级、候选列表（live 在前 down 兜底）、每次逻辑拨号推进策略。
- `session-lifecycle`: `app.Session` 的 Start/Stop/Wait/Stats、启动顺序不变量、Stop 幂等、失败回滚可重试、与 `SystemProxy` 接口的契约。
- `system-proxy`: Windows 注册表读写（`Internet Settings`）、`ProxyEnable/ProxyServer/ProxyOverride` 写入顺序、`InternetSetOptionW` 通知、恢复日志 journal、外部冲突拒绝、Linux no-op。
- `single-instance`: per-user 文件锁、PID 探活（Windows `OpenProcess`/`GetExitCodeProcess`，Linux `kill(pid,0)`）、过期锁一次清理、令牌校验释放。
- `cli-tui`: 命令行参数（`-addr`/`-allow-remote`/`-auth-file`/`-version`）、日志轮转、TUI 阶段（接口选择 → 模式选择 → 系统代理确认 → 运行 → 停止）、按键与清理。
- `gui-integration-constraints`: GUI 开发的强制约束集合，作为后续所有 GUI 相关变更的验收基线。

### Modified Capabilities

（无 —— 项目此前没有 OpenSpec 主规格，本次全部为新增能力。）

## Impact

- **代码**：本变更不修改任何 `.go`、前端或构建脚本。`gui/` 目录现状仅作记录，不在本变更中调整。
- **文档**：新增 `openspec/changes/document-project-baseline-and-gui-constraints/` 下的规划产物。
- **后续 GUI 变更**：每个 GUI 相关 Change 必须在 proposal 中引用本 Change 的 `gui-integration-constraints` 能力，并在 design/tasks 中证明约束已被遵守。
- **CI**：不变更 CI 流程；后续 GUI 变更若新增构建步骤需另行声明。
- **依赖**：不变更 `go.mod`；Wails 依赖已在 `go.mod` 中（由先前实验引入），本变更仅记录其存在，不做取舍。
