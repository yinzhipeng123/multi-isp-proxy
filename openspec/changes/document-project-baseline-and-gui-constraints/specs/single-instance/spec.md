# Spec Delta

## Purpose

定义 per-user 单实例文件锁的获取、探活、过期清理、令牌校验释放行为。

## ADDED Requirements

### Requirement: 锁获取
`Acquire(path)` MUST 通过 `O_EXCL` 独占创建锁文件，文件内容为 JSON `{pid, token}`，`token` 为 16 字节随机值的 hex 编码。创建成功后 MUST `Sync` 并保留文件。

#### Scenario: 首次获取
- **WHEN** 锁文件不存在
- **THEN** MUST 创建锁文件，写入 `{pid: 当前PID, token: 随机hex}`
- **THEN** 返回 `*Lock` 持有 path 与 token

#### Scenario: 文件已存在且进程存活
- **WHEN** 锁文件存在，其中 PID 对应进程仍存活
- **THEN** MUST 返回错误"already running with PID X"
- **THEN** 锁文件 MUST NOT 被修改

#### Scenario: 文件已存在但进程已死
- **WHEN** 锁文件存在，其中 PID 对应进程已不存在
- **THEN** MUST 删除过期锁文件
- **THEN** MUST 重试创建（最多 3 次）

#### Scenario: 3 次尝试均失败
- **WHEN** 连续 3 次都发现锁文件存在且进程"看似"存活
- **THEN** MUST 返回错误，说明无法获取锁

### Requirement: 进程探活
`processAlive(pid)` MUST 平台相关：Windows 上 MUST 通过 `OpenProcess(PROCESS_QUERY_LIMITED_INFORMATION)` + `GetExitCodeProcess` 判断，`ERROR_ACCESS_DENIED` MUST 视为存活（权限不足但进程存在），`ERROR_INVALID_PARAMETER` MUST 视为不存在。Linux 上 MUST 通过 `kill(pid, 0)` 判断，`EPERM` MUST 视为存活，`ESRCH` MUST 视为不存在。

#### Scenario: Windows 进程存活
- **WHEN** PID 对应进程正在运行
- **THEN** `GetExitCodeProcess` 返回 `STILL_ACTIVE(259)`
- **THEN** `processAlive` MUST 返回 `true`

#### Scenario: Windows 进程已死
- **WHEN** PID 对应进程已退出
- **THEN** `GetExitCodeProcess` 返回实际退出码
- **THEN** `processAlive` MUST 返回 `false`

#### Scenario: Linux 进程存活
- **WHEN** PID 对应进程正在运行
- **THEN** `kill(pid, 0)` 返回 nil 或 `EPERM`
- **THEN** `processAlive` MUST 返回 `true`

#### Scenario: Linux 进程已死
- **WHEN** PID 对应进程不存在
- **THEN** `kill(pid, 0)` 返回 `ESRCH`
- **THEN** `processAlive` MUST 返回 `false`

### Requirement: 令牌校验释放
`Lock.Release()` MUST 在删除锁文件前重新读取文件，校验 `token` 与自身持有的一致。不一致时 MUST 拒绝删除并返回错误。删除后 MUST 清空 `path` 字段。

#### Scenario: 正常释放
- **WHEN** 锁文件存在且 token 匹配
- **THEN** MUST 删除锁文件
- **THEN** 返回 nil

#### Scenario: 令牌不匹配
- **WHEN** 锁文件被其他进程替换，token 不一致
- **THEN** MUST 返回错误"ownership changed"
- **THEN** 锁文件 MUST NOT 被删除

#### Scenario: 文件已不存在
- **WHEN** 锁文件已被外部删除
- **THEN** MUST 返回 nil（幂等）

#### Scenario: 多次 Release
- **WHEN** 对同一 `Lock` 连续调用 `Release` 两次
- **THEN** 第二次 MUST 返回 nil（幂等，因 path 已清空）

### Requirement: 默认路径
`DefaultPath()` MUST 返回用户配置目录下 `multi-isp-proxy/instance.lock`（Windows: `%AppData%\multi-isp-proxy\instance.lock`，Linux: `~/.config/multi-isp-proxy/instance.lock`）。

#### Scenario: Windows 路径
- **WHEN** 在 Windows 上调用 `DefaultPath`
- **THEN** MUST 返回 `%AppData%\multi-isp-proxy\instance.lock`

### Requirement: 目录创建
`Acquire` MUST 在创建锁文件前 `MkdirAll` 父目录，权限 `0700`。

#### Scenario: 目录不存在
- **WHEN** 父目录不存在
- **THEN** MUST 递归创建
- **THEN** 创建成功后继续获取锁
