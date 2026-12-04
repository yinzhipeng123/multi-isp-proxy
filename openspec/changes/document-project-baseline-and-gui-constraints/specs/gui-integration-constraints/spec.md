# Spec Delta

## Purpose

声明 Windows GUI 开发必须遵守的硬性约束，作为后续所有 GUI 相关变更的验收基线。任何 GUI 变更在 proposal/design/tasks 中 MUST 显式引用本能力并证明约束已被遵守。

## ADDED Requirements

### Requirement: 保留现有 CLI/TUI
GUI 开发 MUST NOT 移除或破坏 `cmd/multi-isp-proxy` 入口、Bubbletea TUI、命令行参数。CLI/TUI 与 GUI MUST 能独立构建与运行，二者共享相同的代理核心。

#### Scenario: CLI 仍可构建
- **WHEN** GUI 变更合并后
- **THEN** `go build ./cmd/multi-isp-proxy` MUST 成功
- **THEN** `multi-isp-proxy -version` MUST 正常输出

#### Scenario: TUI 功能不回归
- **WHEN** 通过 CLI 启动 TUI 并走完完整流程（选接口 → 选模式 → 确认 → 运行 → 退出）
- **THEN** 所有 TUI 行为 MUST 与本基线 `cli-tui` 能力一致

### Requirement: 复用代理核心
GUI MUST 通过 `internal/app.Session` 与 `internal/proxy.Server` 启动/停止代理，MUST NOT 直接创建 `proxy.Server` 或 `balancer.Strategy`。GUI 层 MUST 只做 UI 状态管理与后端 API 调用，MUST NOT 包含代理协议处理、拨号、隧道逻辑。

#### Scenario: GUI 启动代理
- **WHEN** 用户在 GUI 中点击"启动"
- **THEN** GUI 后端 MUST 调用 `app.NewSession` + `session.Start`
- **THEN** MUST NOT 直接调用 `proxy.NewServer` 或 `balancer.New`

#### Scenario: GUI 停止代理
- **WHEN** 用户在 GUI 中点击"停止"
- **THEN** GUI 后端 MUST 调用 `session.Stop`
- **THEN** MUST NOT 直接调用 `server.Stop`

### Requirement: 不重复实现核心模块
GUI MUST NOT 重新实现以下任何模块的功能：`internal/proxy`（HTTP/SOCKS5 代理）、`internal/balancer`（Round-Robin/Failover）、`internal/netif`（接口发现/健康/计数）、`internal/sysproxy`（系统代理事务）、`internal/instance`（单实例锁）。GUI 层 MAY 调用这些模块的公开 API，MAY 定义自己的 UI 状态结构，MAY 做数据格式转换（如 `netif.NetInterface` → JSON-safe struct）。

#### Scenario: GUI 不自己实现负载均衡
- **WHEN** 审查 GUI 代码
- **THEN** MUST NOT 出现自制的轮询/故障转移算法
- **THEN** MUST NOT 出现自制的 HTTP CONNECT 处理

#### Scenario: GUI 不自己实现接口发现
- **WHEN** 审查 GUI 代码
- **THEN** MUST NOT 出现自制的 `net.Interfaces()` 调用或健康探测
- **THEN** MUST 通过 `netif.Discover()` 获取接口列表

### Requirement: 不破坏系统代理恢复机制
GUI MUST 通过 `sysproxy.Manager` 进行系统代理设置，MUST 调用 `Manager.Recover()`（启动时）、`Manager.Begin(addr)`（启用时）、`Manager.Restore()`（停止/退出时）。GUI MUST NOT 直接操作 Windows 注册表 `Internet Settings`。GUI 退出（包括窗口关闭、崩溃）MUST 触发 `session.Stop` → `Manager.Restore` 链路。

#### Scenario: GUI 正常退出
- **WHEN** 用户关闭窗口
- **THEN** Wails `OnShutdown` MUST 调用 `session.Stop`
- **THEN** 系统代理 MUST 被恢复
- **THEN** journal MUST 被删除

#### Scenario: GUI 崩溃
- **WHEN** GUI 进程被强杀
- **THEN** journal MUST 保留
- **WHEN** 下次任何入口（CLI 或 GUI）启动
- **THEN** `Manager.Recover()` MUST 恢复系统代理

#### Scenario: GUI 不直接写注册表
- **WHEN** 审查 GUI 代码
- **THEN** MUST NOT 出现 `registry.OpenKey` 或 `SetDWordValue` 等直接注册表操作

### Requirement: 不破坏单实例机制
GUI MUST 通过 `instance.Acquire` 获取单实例锁，MUST 在退出时调用 `Release`。GUI 与 CLI MUST 共享同一个锁路径（`DefaultPath()`），同一时刻 MUST 只能有一个实例（无论 CLI 还是 GUI）运行。

#### Scenario: GUI 与 CLI 互斥
- **WHEN** CLI 正在运行
- **THEN** 启动 GUI MUST 失败（"already running"）
- **WHEN** GUI 正在运行
- **THEN** 启动 CLI MUST 失败（"already running"）

### Requirement: 禁止 Mock 与假数据
GUI MUST NOT 使用 Mock 接口列表、假流量计数、假运行状态。所有展示给用户的状态 MUST 来自真实后端：接口列表来自 `netif.Discover()`，运行状态来自 `session.Stats()` / `session.HTTPAddr()` / `session.Socks5Addr()`，字节计数来自 `iface.Stats()`。错误 MUST 如实传递给前端，MUST NOT 被吞掉或替换为"成功"。

#### Scenario: 接口列表真实
- **WHEN** GUI 显示接口列表
- **THEN** 每个接口 MUST 对应 `netif.Discover()` 的真实返回
- **THEN** MUST NOT 出现硬编码的接口名或 IP

#### Scenario: 状态真实
- **WHEN** GUI 显示"运行中"
- **THEN** `session` MUST 确实已 `Start` 成功
- **THEN** MUST NOT 在 `Start` 失败时显示"运行中"

#### Scenario: 错误传递
- **WHEN** `session.Start` 失败
- **THEN** GUI MUST 把错误信息展示给用户
- **THEN** MUST NOT 静默失败或显示假的成功状态

### Requirement: 保证原有功能不回归
GUI 变更 MUST NOT 修改 `internal/` 下任何模块的公开 API 签名或行为。若确需修改，MUST 在 proposal 中显式声明为 **BREAKING** 并提供迁移方案。GUI 变更合并前 MUST 跑通现有测试套件：`go test -race ./...`。

#### Scenario: 现有测试通过
- **WHEN** GUI 变更合并前
- **THEN** `go test -race ./...` MUST 全部通过
- **THEN** MUST NOT 跳过或修改现有测试

#### Scenario: 不破坏公开 API
- **WHEN** 审查 GUI 变更 diff
- **THEN** `internal/` 下公开函数签名 MUST 保持不变
- **THEN** 若签名变化，proposal MUST 标记 **BREAKING**

### Requirement: GUI 构建独立
GUI MUST 能独立构建为可执行文件（如 `MultiISPProxy.exe`），MUST NOT 要求先构建 CLI。CLI 与 GUI 的构建产物 MUST 放在 `dist/` 下。GUI 的构建 MUST NOT 影响 CLI 的构建时间与产物。

#### Scenario: 独立构建 GUI
- **WHEN** 只构建 GUI
- **THEN** MUST 成功生成 GUI 可执行文件
- **THEN** MUST NOT 要求先构建 CLI

#### Scenario: 独立构建 CLI
- **WHEN** 只构建 CLI
- **THEN** MUST 成功生成 CLI 可执行文件
- **THEN** MUST NOT 引入 GUI 依赖（Wails 等）

### Requirement: GUI 平台范围
GUI 当前 MUST 仅支持 Windows。Linux/macOS GUI 不在本约束范围内。若未来扩展平台，MUST 新增 OpenSpec Change 并重新评估约束。

#### Scenario: Windows 构建
- **WHEN** 在 Windows 上构建 GUI
- **THEN** MUST 成功

#### Scenario: 非 Windows 构建
- **WHEN** 在 Linux 上构建 GUI
- **THEN** 行为未定义，MUST NOT 作为验收标准

### Requirement: 现有 gui/ 目录状态
当前仓库中 `gui/` 目录（Wails v2 实验代码）MUST 被视为**未经验证的实验代码**，不是正式交付物。后续 GUI 变更 MUST 重新审视 `gui/` 是否符合本能力的全部约束，不符合的部分 MUST 在相应 Change 中修复或重写。本基线 Change MUST NOT 修改 `gui/` 目录。

#### Scenario: gui/ 不作为验收对象
- **WHEN** 本基线 Change 归档
- **THEN** `gui/` 目录 MUST 保持原样
- **THEN** 后续 GUI 变更 MUST 在 proposal 中说明如何处理 `gui/`
