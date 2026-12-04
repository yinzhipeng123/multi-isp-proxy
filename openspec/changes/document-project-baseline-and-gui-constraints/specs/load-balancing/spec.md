# Spec Delta

## Purpose

定义 Round-Robin 与 Failover 两种负载均衡策略的候选顺序、健康过滤、降级兜底与线程安全行为。

## ADDED Requirements

### Requirement: 策略接口
负载均衡 MUST 通过 `Strategy` 接口暴露两种方法：`Next()` 返回下一个候选接口，`Candidates()` 返回按策略顺序排列的完整候选列表。`Next()` 在无任何可用接口时 MUST 返回 `nil`。

#### Scenario: 全部离线
- **WHEN** 所有候选接口 `Alive=false`
- **THEN** `Next()` MUST 返回 `nil`
- **THEN** `Candidates()` MUST 仍返回完整列表（offline 接口排在末尾）

### Requirement: Round-Robin 轮转
Round-Robin 策略 MUST 在每次 `Candidates()` 调用时从上次"首个存活候选"的下一个位置开始返回存活接口，实现连接级轮转。存活接口 MUST 排在前，离线接口 MUST 排在末尾作为兜底。

#### Scenario: 两接口轮转
- **WHEN** 接口 A、B 均在线，连续调用 `Candidates()` 三次
- **THEN** 三次返回的首个候选 MUST 依次为 A、B、A

#### Scenario: 一接口离线
- **WHEN** 接口 A 在线、接口 B 离线，调用 `Candidates()`
- **THEN** 返回顺序 MUST 为 A 在前、B 在末尾

#### Scenario: 全部离线
- **WHEN** 所有接口离线
- **THEN** 返回顺序 MUST 保持原始顺序（无存活接口可优先）
- **THEN** `Next()` MUST 返回 `nil`

### Requirement: Failover 优先级
Failover 策略 MUST 始终优先使用第一个存活接口，仅当首个离线时才切换到后续存活接口。存活接口 MUST 排在前，离线接口 MUST 排在末尾作为兜底。主接口恢复后 MUST 自动切回。

#### Scenario: 主接口在线
- **WHEN** 接口 A（主）在线、接口 B 在线
- **THEN** `Next()` MUST 返回 A

#### Scenario: 主接口离线
- **WHEN** 接口 A 离线、接口 B 在线
- **THEN** `Next()` MUST 返回 B
- **THEN** `Candidates()` 顺序 MUST 为 B 在前、A 在末尾

#### Scenario: 主接口恢复
- **WHEN** 接口 A 从离线恢复为在线
- **THEN** 下一次 `Next()` MUST 返回 A

### Requirement: 线程安全
两种策略 MUST 支持并发调用。`Candidates()` 与 `Next()` MUST 线程安全，MUST NOT 发生数据竞争。Round-Robin 的内部索引 MUST 在并发下保持单调推进。

#### Scenario: 并发 Candidates
- **WHEN** 多个 goroutine 同时调用 `Candidates()`
- **THEN** 每次调用 MUST 返回合法候选列表
- **THEN** 内部索引推进 MUST 无竞态（`go test -race` 通过）

### Requirement: 工厂方法
`balancer.New(mode, interfaces)` MUST 根据模式返回对应策略：`ModeFailover` 返回 Failover，其余返回 Round-Robin。传入 nil 或空接口列表时 MUST 返回能正常处理空列表的策略实例。

#### Scenario: 模式选择
- **WHEN** 调用 `New(ModeFailover, ifaces)`
- **THEN** 返回 `*Failover`
- **WHEN** 调用 `New(ModeRoundRobin, ifaces)` 或 `New(99, ifaces)`
- **THEN** 返回 `*RoundRobin`
