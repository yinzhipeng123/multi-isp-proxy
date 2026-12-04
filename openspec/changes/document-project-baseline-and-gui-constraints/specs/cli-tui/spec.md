# Spec Delta

## Purpose

定义命令行参数、日志轮转、Bubbletea TUI 的阶段流转、按键处理与清理顺序的对外可观察行为。

## ADDED Requirements

### Requirement: 命令行参数
CLI MUST 支持以下参数：`-addr`（默认 `127.0.0.1:1080`）、`-allow-remote`（bool，默认 false）、`-auth-file`（凭据文件路径）、`-version`（打印版本并退出）。`-auth-file` 与环境变量 `MULTI_ISP_PROXY_AUTH` 互斥，同时使用 MUST 报错。

#### Scenario: 默认启动
- **WHEN** 不带任何参数运行
- **THEN** 代理 MUST 监听 `127.0.0.1:1080`

#### Scenario: 指定端口
- **WHEN** `-addr 127.0.0.1:8080`
- **THEN** 代理 MUST 监听 `127.0.0.1:8080`

#### Scenario: 仅版本
- **WHEN** `-version`
- **THEN** MUST 打印 `multi-isp-proxy <version>` 并退出，退出码 0

#### Scenario: 凭据来源冲突
- **WHEN** 同时提供 `-auth-file` 与环境变量 `MULTI_ISP_PROXY_AUTH`
- **THEN** MUST 报错"不要同时使用两种凭据方式"

#### Scenario: 凭据格式
- **WHEN** 凭据值不含 `:` 或用户名为空或密码为空
- **THEN** MUST 报错"authentication must use non-empty username:password"

### Requirement: 日志轮转
CLI MUST 把日志写入用户缓存目录下 `multi-isp-proxy/multi-isp-proxy.log`，单文件达到 5 MiB 时 MUST 轮转为 `multi-isp-proxy.log.1`（旧 `.1` 被覆盖）。日志文件权限 MUST 为 `0600`，目录权限 MUST 为 `0700`。

#### Scenario: 首次写入
- **WHEN** 日志文件不存在
- **THEN** MUST 创建并写入

#### Scenario: 达到 5 MiB
- **WHEN** 日志文件大小达到 5 MiB
- **THEN** MUST 把当前文件重命名为 `.log.1`
- **THEN** MUST 创建新的空日志文件继续写入

### Requirement: TUI 阶段流转
TUI MUST 按以下阶段顺序流转：`PhaseSelectInterfaces` → `PhaseSelectMode`（仅当选择 ≥2 接口时）→ `PhaseConfirmWinProxy` → `PhaseRunning` → `PhaseStopping`。选择 1 个接口时 MUST 跳过 `PhaseSelectMode` 并强制 `ModeFailover`。

#### Scenario: 多接口流程
- **WHEN** 用户选择 2 个接口并按 Enter
- **THEN** MUST 进入 `PhaseSelectMode`
- **WHEN** 用户在 Mode 阶段按 Enter
- **THEN** MUST 进入 `PhaseConfirmWinProxy`

#### Scenario: 单接口流程
- **WHEN** 用户只选择 1 个接口并按 Enter
- **THEN** MUST 直接进入 `PhaseConfirmWinProxy`
- **THEN** 模式 MUST 被强制为 `Failover`

#### Scenario: 未选接口
- **WHEN** 用户未选择任何接口就按 Enter
- **THEN** MUST 显示"Select at least 1 interface"提示
- **THEN** MUST 停留在 `PhaseSelectInterfaces`

### Requirement: 按键处理
TUI MUST 响应以下按键：`ctrl+c` 全局退出；接口选择阶段 `↑/k`、`↓/j`、`Space`、`a`（全选切换）、`Enter`、`q`；模式阶段 `↑↓/Tab`、`Enter`、`Esc`（返回）、`q`；确认阶段 `y`（启用系统代理）、`n`（不启用）、`Esc`（返回）、`q`；运行阶段 `r`（重置统计）、`q`（退出并恢复）。

#### Scenario: 全选切换
- **WHEN** 所有接口已选中时按 `a`
- **THEN** MUST 全部取消选中
- **WHEN** 部分选中时按 `a`
- **THEN** MUST 全部选中

#### Scenario: 重置统计
- **WHEN** 运行阶段按 `r`
- **THEN** 所有已选接口的 `BytesSent` 与 `BytesRecv` MUST 清零
- **THEN** MUST 显示"Stats reset"提示

#### Scenario: 退出并恢复
- **WHEN** 运行阶段按 `q`
- **THEN** MUST 调用 `Cleanup`（停止代理、恢复系统代理、释放实例锁）
- **THEN** MUST 退出 TUI

### Requirement: 清理顺序
TUI 退出时 MUST 按以下顺序清理：(1) `Session.Stop`（停代理、恢复系统代理）；(2) 释放 `instance.Lock`。`Cleanup` MUST 幂等，多次调用 MUST 不重复执行。

#### Scenario: 正常退出
- **WHEN** 用户按 `q` 退出
- **THEN** `Session.Stop` MUST 先被调用
- **THEN** `instance.Lock.Release` MUST 后被调用

#### Scenario: 启动失败后的清理
- **WHEN** `Start` 失败且 `Cleanup` 也失败
- **THEN** MUST 显示错误并标记 `cleanupPending`
- **WHEN** 用户再次按 `q`
- **THEN** MUST 重试 `Cleanup`

### Requirement: 崩溃恢复前置
CLI 启动时（在 TUI 之前）MUST 调用 `sysproxy.Manager.Recover()`，若恢复成功 MUST 在 stderr 打印提示。`Recover` 失败 MUST 导致 CLI 退出（退出码 1）。

#### Scenario: 干净启动
- **WHEN** 上次正常退出，无 journal
- **THEN** `Recover` MUST 返回 `(false, nil)`
- **THEN** TUI MUST 正常打开

#### Scenario: 上次异常退出
- **WHEN** 上次进程崩溃，journal 存在且当前值匹配
- **THEN** `Recover` MUST 恢复系统代理并删除 journal
- **THEN** MUST 在 stderr 打印"Recovered Windows proxy settings"
- **THEN** TUI MUST 正常打开

#### Scenario: 恢复冲突
- **WHEN** journal 存在但当前值被外部修改
- **THEN** `Recover` MUST 返回错误
- **THEN** CLI MUST 退出（退出码 1）并打印错误

### Requirement: 单实例前置
CLI 启动时（在 TUI 之前）MUST 获取 `instance.Lock`。获取失败 MUST 导致 CLI 退出（退出码 1）。

#### Scenario: 首次启动
- **WHEN** 锁文件不存在
- **THEN** MUST 获取锁
- **THEN** TUI MUST 正常打开

#### Scenario: 重复启动
- **WHEN** 已有实例运行
- **THEN** MUST 报错"already running with PID X"
- **THEN** CLI MUST 退出（退出码 1）
