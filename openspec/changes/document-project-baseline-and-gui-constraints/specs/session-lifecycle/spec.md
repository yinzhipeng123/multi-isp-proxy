# Spec Delta

## Purpose

定义 `app.Session` 的启动顺序不变量、停止幂等性、失败回滚可重试性、崩溃恢复流程，以及与 `SystemProxy` 接口的契约。

## ADDED Requirements

### Requirement: 启动顺序不变量
`Session.Start` MUST 严格按以下顺序执行：(1) 校验配置与所选接口；(2) 同步绑定 HTTP 监听（SOCKS5 尽力而为）；(3) 若启用系统代理，先持久化恢复日志再启用；(4) 启动可取消的健康监控。任何后续步骤失败时，已成功的步骤 MUST 被回滚。

#### Scenario: 监听绑定成功、系统代理启用失败
- **WHEN** HTTP 监听绑定成功，`SystemProxy.Begin` 失败
- **THEN** `Start` MUST 返回错误
- **THEN** HTTP 监听 MUST 被关闭
- **THEN** `SystemProxy.Restore` MUST 被调用以回滚已做的部分修改

#### Scenario: 监听绑定失败
- **WHEN** HTTP 监听绑定失败
- **THEN** `Start` MUST 返回错误
- **THEN** `SystemProxy.Begin` MUST NOT 被调用
- **THEN** 健康监控 MUST NOT 启动

#### Scenario: 无接口
- **WHEN** `Config.Interfaces` 为空
- **THEN** `Start` MUST 返回"需要至少一个接口"错误

### Requirement: 启动幂等
`Session.Start` 对同一 Session 的重复调用 MUST 返回"already started"错误，MUST NOT 重复创建监听或 goroutine。

#### Scenario: 二次 Start
- **WHEN** 对已 `Start` 的 Session 再次调用 `Start`
- **THEN** MUST 返回"already started"错误
- **THEN** 现有代理 MUST 不受影响

### Requirement: 停止幂等
`Session.Stop` MUST 是幂等的：多次调用 MUST 均成功，后续调用 MUST 不产生副作用。`Stop` MUST 停止健康监控、关闭监听与活动隧道、恢复系统代理（若启用且 Active）。

#### Scenario: 多次 Stop
- **WHEN** 连续调用 `Stop` 三次
- **THEN** 三次 MUST 均返回 nil
- **THEN** 系统代理 `Restore` MUST 只被执行一次

#### Scenario: 未 Start 就 Stop
- **WHEN** 对未 `Start` 的 Session 调用 `Stop`
- **THEN** MUST 返回 nil，不产生副作用

### Requirement: 失败回滚可重试
当 `SystemProxy.Begin` 成功但后续步骤失败时，`Start` MUST 尝试 `Restore` 回滚。若回滚也失败，`Session` MUST 保留"回滚未完成"状态，`Stop` MUST 再次尝试回滚。

#### Scenario: 回滚成功
- **WHEN** `Begin` 成功、后续步骤失败、`Restore` 回滚成功
- **THEN** `Start` MUST 返回错误
- **THEN** 后续 `Stop` MUST 不再触发 `Restore`

#### Scenario: 回滚失败、Stop 重试
- **WHEN** `Begin` 成功、后续步骤失败、`Restore` 也失败
- **THEN** `Start` MUST 返回错误
- **WHEN** 之后调用 `Stop`
- **THEN** `Stop` MUST 再次尝试 `Restore`
- **THEN** 若重试成功，`Stop` MUST 返回 nil；若重试失败，`Stop` MUST 返回该错误

### Requirement: 健康监控生命周期
`Session.Start` MUST 在监听就绪后启动 `netif.Monitor`，间隔 MUST 取 `Config.HealthInterval`（未设置时默认 5s）。`Session.Stop` MUST 取消该监控的 context，使其退出。

#### Scenario: 监控随 Start 启动
- **WHEN** `Start` 成功返回
- **THEN** 健康监控 goroutine MUST 已在运行
- **THEN** 接口 `Alive` 状态 MUST 开始周期性更新

#### Scenario: 监控随 Stop 取消
- **WHEN** `Stop` 被调用
- **THEN** 健康监控 MUST 在下一轮检查前退出
- **THEN** MUST NOT 泄漏 goroutine

### Requirement: 状态查询
`Session` MUST 提供 `Stats()`、`HTTPAddr()`、`Socks5Addr()`、`Wait()` 四个查询方法。`Stats()` 在 `Start` 之前 MUST 返回零值。`HTTPAddr()` 在 `Start` 之前 MUST 返回配置的 `Config.Proxy.HTTPAddr`，`Start` 之后 MUST 返回实际绑定地址。`Wait()` 在 `Start` 之前 MUST 返回错误。

#### Scenario: 未 Start 时 Stats
- **WHEN** 未 `Start` 就调用 `Stats()`
- **THEN** MUST 返回 `Stats{0, 0}`

#### Scenario: 未 Start 时 Wait
- **WHEN** 未 `Start` 就调用 `Wait()`
- **THEN** MUST 返回"has not started"错误

#### Scenario: Start 后 HTTPAddr
- **WHEN** `Start` 成功且 `Config.Proxy.HTTPAddr=127.0.0.1:0`
- **THEN** `HTTPAddr()` MUST 返回实际绑定的端口（如 `127.0.0.1:54321`）

### Requirement: SystemProxy 接口契约
`Session` 通过 `SystemProxy` 接口与系统代理交互，该接口 MUST 包含三个方法：`Begin(address) error`、`Restore() error`、`Active() bool`。`Begin` MUST 在持久化备份后才修改系统设置；`Restore` MUST 把系统设置恢复到 `Begin` 之前的状态并清除恢复日志；`Active` MUST 报告当前是否持有需要恢复的设置。

#### Scenario: Begin 后 Active
- **WHEN** `Begin` 成功返回
- **THEN** `Active()` MUST 返回 `true`

#### Scenario: Restore 后 Active
- **WHEN** `Restore` 成功返回
- **THEN** `Active()` MUST 返回 `false`
