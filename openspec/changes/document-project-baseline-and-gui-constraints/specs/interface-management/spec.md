# Spec Delta

## Purpose

定义网络接口的发现、健康探测、流量计数与平台相关细节（友好名/网关）的对外可观察行为。

## ADDED Requirements

### Requirement: 接口发现
系统 MUST 枚举所有处于 UP 状态、非回环、非 link-local、具有有效 IPv4 地址的网络接口。每个 IPv4 地址 MUST 产生一个独立的 `NetInterface` 条目（同一物理接口可能有多个 IP）。

#### Scenario: 多 IP 接口
- **WHEN** 物理接口 `eth0` 同时配置了 `192.168.1.10` 和 `10.0.0.5`
- **THEN** 发现结果 MUST 包含两条 `NetInterface`，分别对应两个 IP

#### Scenario: 无可用接口
- **WHEN** 机器上没有任何 UP 状态且带有效 IPv4 的接口
- **THEN** 发现 MUST 返回错误，说明未找到可用接口

#### Scenario: 排除回环
- **WHEN** 机器有 `127.0.0.1`
- **THEN** 发现结果 MUST NOT 包含回环接口

#### Scenario: 排除 link-local
- **WHEN** 机器有 `169.254.x.x` 地址
- **THEN** 发现结果 MUST NOT 包含 link-local 地址

### Requirement: 友好名与网关填充
发现后 MUST 在平台相关代码中填充 `FriendlyName` 与 `Gateway`。Windows 上 MUST 通过 `Get-NetIPConfiguration` 按 IP 匹配填充；Linux 上 `FriendlyName` MUST 直接取 `net.Interfaces()` 的名字，`Gateway` 为空。填充失败 MUST NOT 阻断发现流程。

#### Scenario: Windows 填充
- **WHEN** 在 Windows 上发现接口 `192.168.1.10`
- **THEN** `FriendlyName` MUST 为 `Get-NetIPConfiguration` 返回的 `InterfaceAlias`（如 "WLAN"）
- **THEN** `Gateway` MUST 为对应的默认网关

#### Scenario: Windows PowerShell 失败
- **WHEN** Windows 上 PowerShell 调用超时或失败
- **THEN** 发现 MUST 仍成功返回接口列表
- **THEN** `FriendlyName` MUST 回退为 `net.Interfaces()` 的名字，`Gateway` 为空

#### Scenario: Linux 填充
- **WHEN** 在 Linux 上发现接口
- **THEN** `FriendlyName` MUST 为内核名（如 `eth0`、`wlan0`）
- **THEN** `Gateway` MUST 为空字符串

### Requirement: 健康探测
每个接口 MUST 支持健康探测，MUST 通过绑定该接口 IP 拨号 `1.1.1.1:443`，失败时 MUST 回退到 `8.8.8.8:53`。单次探测 MUST 在 3 秒内完成。探测结果 MUST 更新接口的 `Alive` 状态。

#### Scenario: 主探测成功
- **WHEN** 接口能拨通 `1.1.1.1:443`
- **THEN** 接口 `Alive` MUST 置为 `true`

#### Scenario: 主探测失败、备探测成功
- **WHEN** 接口拨不通 `1.1.1.1:443` 但能拨通 `8.8.8.8:53`
- **THEN** 接口 `Alive` MUST 置为 `true`

#### Scenario: 双探测均失败
- **WHEN** 接口两个目标都拨不通
- **THEN** 接口 `Alive` MUST 置为 `false`

### Requirement: 并发健康监控
`Monitor` MUST 在启动时立即执行一轮健康检查，然后按给定间隔重复。每轮 MUST 并发检查所有接口，单个慢接口 MUST NOT 阻塞其他接口的检查。`Monitor` MUST 响应 context 取消。

#### Scenario: 慢接口不阻塞
- **WHEN** 接口 A 探测耗时 2.9s、接口 B 耗时 100ms
- **THEN** 一轮检查完成时间 MUST 接近 2.9s 而非 3s 之和

#### Scenario: context 取消
- **WHEN** `Monitor` 运行中 context 被取消
- **THEN** `Monitor` MUST 在下一轮检查前退出，MUST NOT 泄漏 goroutine

### Requirement: 流量计数
每个接口 MUST 维护线程安全的 `BytesSent` 与 `BytesRecv` 计数器，MUST 支持原子累加与读取。`ResetStats` MUST 把两个计数器清零。

#### Scenario: 并发累加
- **WHEN** 多个 goroutine 同时 `AddBytesSent`
- **THEN** 最终 `BytesSent` MUST 等于所有累加值之和，MUST NOT 丢失更新

#### Scenario: 重置
- **WHEN** 调用 `ResetStats`
- **THEN** `BytesSent` 与 `BytesRecv` MUST 均为 0

### Requirement: 状态字符串
`String()` MUST 返回形如 `FriendlyName (IP) [UP|DOWN]` 的可读表示，`FriendlyName` 为空时 MUST 回退到 `Name`。

#### Scenario: 在线接口
- **WHEN** 接口 `Alive=true`、`FriendlyName="WLAN"`、`IP=192.168.1.10`
- **THEN** `String()` MUST 返回 `WLAN (192.168.1.10) [UP]`

#### Scenario: 离线接口
- **WHEN** 接口 `Alive=false`
- **THEN** `String()` MUST 以 `[DOWN]` 结尾
