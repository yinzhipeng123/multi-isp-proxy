# Spec Delta

## Purpose

定义 Windows 系统代理的事务式管理：注册表备份/恢复、恢复日志（journal）、外部冲突拒绝、Linux 平台 no-op 行为。

## ADDED Requirements

### Requirement: 事务式 Begin
`Manager.Begin(address)` MUST 在修改任何系统设置之前先把当前注册表值持久化到恢复日志（journal），MUST 按 `ProxyServer` → `ProxyOverride` → `ProxyEnable=1` 的顺序写入（`ProxyEnable` 最后，避免部分写入导致流量指向未完成配置）。写入完成后 MUST 调用 `InternetSetOptionW` 通知系统刷新。

#### Scenario: 正常 Begin
- **WHEN** 调用 `Begin("127.0.0.1:1080")`
- **THEN** 注册表 `ProxyServer` MUST 为 `127.0.0.1:1080`
- **THEN** 注册表 `ProxyOverride` MUST 为 `localhost;127.0.0.1;10.*;192.168.*;<local>`
- **THEN** 注册表 `ProxyEnable` MUST 为 `1`
- **THEN** journal 文件 MUST 存在且包含备份值
- **THEN** `Active()` MUST 返回 `true`

#### Scenario: Begin 后 Enable 失败
- **WHEN** journal 写入成功但 `Enable` 注册表写入失败
- **THEN** MUST 立即尝试 `Restore(backup)` 回滚
- **THEN** 若回滚成功，journal MUST 被删除，`Active()` MUST 返回 `false`
- **THEN** 返回聚合错误（含 Enable 与 rollback 失败原因）

#### Scenario: Begin 重复调用
- **WHEN** 已 `Begin` 且 `Active=true` 时再次 `Begin`
- **THEN** MUST 返回"already active"错误

### Requirement: 事务式 Restore
`Manager.Restore()` MUST 把注册表值恢复到 `Begin` 之前备份的状态，MUST 按"先禁用 `ProxyEnable=0`" → "恢复/删除 `ProxyServer`" → "恢复/删除 `ProxyOverride`" → "恢复 `ProxyEnable` 原值"的顺序执行，最后调用 `InternetSetOptionW` 通知刷新。恢复成功后 MUST 删除 journal。

#### Scenario: 正常 Restore
- **WHEN** 调用 `Restore` 且 `Begin` 时备份的 `ProxyEnable=0`、无 `ProxyServer`
- **THEN** 注册表 `ProxyEnable` MUST 恢复为 `0`
- **THEN** `ProxyServer` 与 `ProxyOverride` MUST 被删除（备份中不存在）
- **THEN** journal MUST 被删除
- **THEN** `Active()` MUST 返回 `false`

#### Scenario: Restore 备份中原有值
- **WHEN** 备份中 `ProxyEnable=1`、`ProxyServer=proxy.example.com:8080`
- **THEN** 恢复后 `ProxyEnable` MUST 为 `1`、`ProxyServer` MUST 为 `proxy.example.com:8080`

#### Scenario: Restore 未 Begin
- **WHEN** 未 `Begin` 就调用 `Restore`
- **THEN** MUST 返回 nil，不产生副作用

#### Scenario: Restore 失败
- **WHEN** 注册表恢复失败
- **THEN** MUST 返回错误
- **THEN** `Active()` MUST 保持 `true`，journal MUST NOT 被删除
- **THEN** 调用方 MUST 可重试 `Restore`

### Requirement: 崩溃恢复
进程启动时 MUST 调用 `Manager.Recover()`。`Recover` MUST 检查 journal 文件：不存在时 MUST 返回 `(false, nil)`；存在时 MUST 比对当前注册表值与 journal 中的备份/管理值，匹配时 MUST 执行 `Restore(backup)` 并删除 journal；不匹配时 MUST 拒绝覆盖并保留 journal 供人工检查。

#### Scenario: journal 不存在
- **WHEN** 调用 `Recover` 且 journal 文件不存在
- **THEN** MUST 返回 `(false, nil)`

#### Scenario: journal 存在且当前值匹配备份
- **WHEN** journal 存在，当前注册表值与备份相同
- **THEN** MUST 返回 `(false, nil)` 并删除 journal（说明上次已正常恢复）

#### Scenario: journal 存在且当前值匹配管理值
- **WHEN** journal 存在，当前 `ProxyEnable=1`、`ProxyServer` 等于 journal 中的管理地址
- **THEN** MUST 执行 `Restore(backup)`
- **THEN** MUST 删除 journal
- **THEN** MUST 返回 `(true, nil)`

#### Scenario: 外部改动冲突
- **WHEN** journal 存在，但当前注册表值既不是备份值也不是管理值
- **THEN** MUST 返回错误，说明"被外部修改，拒绝覆盖"
- **THEN** journal MUST 保留

### Requirement: journal 原子写入
journal 写入 MUST 使用临时文件 + `rename` 的原子模式，MUST 在 `rename` 之前调用 `Sync`，MUST 在 `rename` 失败时删除临时文件。journal 文件 MUST 以 `0600` 权限创建。

#### Scenario: 正常写入
- **WHEN** 写入 journal
- **THEN** 临时文件 MUST 先被创建、写入、同步
- **THEN** 临时文件 MUST 被 rename 到目标路径
- **THEN** 目标文件权限 MUST 为 `0600`

#### Scenario: 写入失败
- **WHEN** 临时文件创建或写入失败
- **THEN** MUST 返回错误
- **THEN** 临时文件 MUST 被删除
- **THEN** 目标 journal 文件 MUST NOT 被修改

### Requirement: 平台支持
`Supported()` MUST 在 Windows 上返回 `true`，在 Linux 上返回 `false`。Linux 上所有 `Backup`/`Current`/`Enable`/`Restore` MUST 为 no-op（仅记录日志），MUST NOT 修改任何系统设置。

#### Scenario: Linux no-op
- **WHEN** 在 Linux 上调用 `Enable(addr)`
- **THEN** MUST 仅记录日志，返回 nil
- **THEN** 注册表或任何系统代理设置 MUST 不被修改

#### Scenario: Linux Backup
- **WHEN** 在 Linux 上调用 `Backup`
- **THEN** MUST 返回空的 `ProxySettings{}`，不读取任何系统设置

### Requirement: 默认路径
`DefaultJournalPath()` MUST 返回用户配置目录下 `multi-isp-proxy/proxy-recovery.json`（Windows: `%AppData%\multi-isp-proxy\proxy-recovery.json`，Linux: `~/.config/multi-isp-proxy/proxy-recovery.json`）。

#### Scenario: Windows 路径
- **WHEN** 在 Windows 上调用 `DefaultJournalPath`
- **THEN** MUST 返回 `%AppData%\multi-isp-proxy\proxy-recovery.json`
