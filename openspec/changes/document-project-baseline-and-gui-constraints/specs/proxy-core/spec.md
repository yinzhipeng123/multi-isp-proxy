# Spec Delta

## Purpose

定义本地多 ISP 代理核心的对外可观察行为：HTTP CONNECT 隧道、HTTP 明文转发、SOCKS5、认证、监听安全策略、连接与字节计数、Server 生命周期。

## ADDED Requirements

### Requirement: HTTP CONNECT 隧道
代理 MUST 对 `CONNECT host:port` 请求建立到目标的双向 TCP 隧道，隧道关闭前 MUST 向客户端回写 `HTTP/1.1 200 Connection Established` 响应头。目标地址 MUST 通过负载均衡策略选择出接口后拨号。

#### Scenario: 成功建立 CONNECT 隧道
- **WHEN** 客户端发送 `CONNECT example.com:443` 且目标可达
- **THEN** 代理回写 `200 Connection Established` 并在双方之间双向拷贝数据
- **THEN** 任一侧关闭时代理 MUST 关闭另一侧并释放该连接占用的统计

#### Scenario: 目标不可达
- **WHEN** 所有候选接口拨号均失败
- **THEN** 代理 MUST 回写 `502 Bad Gateway` 并记录失败日志
- **THEN** 该次尝试 MUST 计入 `TotalConnections` 之前的候选重试，但 MUST NOT 计入 `ActiveConnections`

### Requirement: HTTP 明文转发
代理 MUST 支持 `http://` 明文请求转发，MUST 剥离 hop-by-hop 头与 `Proxy-Authorization`，MUST 在 `req.URL.Scheme` 为空时默认补 `http`，MUST 在 `req.URL.Host` 为空时用 `req.Host` 补全。

#### Scenario: 正常 HTTP 转发
- **WHEN** 客户端发送 `GET http://example.com/` 且目标返回 200
- **THEN** 代理 MUST 把目标响应体与状态码原样写回客户端
- **THEN** hop-by-hop 头（`Connection`、`Keep-Alive`、`Proxy-*` 等）MUST 被剥离

#### Scenario: 非 HTTP 目标
- **WHEN** 客户端发送 `GET https://example.com/`
- **THEN** 代理 MUST 回写 `400`，提示客户端应改用 CONNECT

### Requirement: SOCKS5 TCP
当 HTTP 监听地址形如 `host:port` 且 `port+1` 可用时，代理 MUST 在 `host:port+1` 启动 SOCKS5 监听，支持 TCP 请求。SOCKS5 UDP 视为实验特性，本规格不约束其可观察行为。

#### Scenario: SOCKS5 TCP 请求
- **WHEN** 客户端向 SOCKS5 端口发起 TCP 连接请求且目标可达
- **THEN** 代理 MUST 通过负载均衡选择接口拨号并双向拷贝数据
- **THEN** 该连接的字节 MUST 计入所选接口的 `BytesSent` / `BytesRecv`

#### Scenario: SOCKS5 端口被占用
- **WHEN** `port+1` 已被其他进程占用
- **THEN** 代理 MUST 仅启动 HTTP 监听，SOCKS5 监听地址 MUST 为空字符串
- **THEN** HTTP 代理 MUST 正常工作，不受影响

### Requirement: 代理认证
当配置了用户名与密码时，HTTP 请求 MUST 通过 `Proxy-Authorization: Basic` 校验；SOCKS5 请求 MUST 通过用户名/密码认证。比较 MUST 使用恒定时间比较，避免时序侧信道。

#### Scenario: 正确凭据
- **WHEN** 客户端提供正确的用户名与密码
- **THEN** 代理 MUST 正常处理请求

#### Scenario: 错误凭据
- **WHEN** 客户端提供错误的用户名或密码
- **THEN** HTTP 代理 MUST 回写 `407 Proxy Authentication Required`
- **THEN** SOCKS5 代理 MUST 拒绝连接

#### Scenario: 未配置凭据
- **WHEN** 用户名与密码均为空
- **THEN** 代理 MUST 接受所有请求（本地回环默认场景）

### Requirement: 监听地址安全策略
代理 MUST 在启动前校验监听地址：回环地址（`127.0.0.1`、`localhost`、`::1`）允许直接启动；非回环地址 MUST 同时满足"显式 `AllowRemote=true`"与"配置了非空用户名与密码"两个条件，否则 MUST 拒绝启动。

#### Scenario: 默认回环地址
- **WHEN** `HTTPAddr=127.0.0.1:1080` 且未配置 `AllowRemote`
- **THEN** 代理 MUST 成功启动

#### Scenario: 非回环但缺凭据
- **WHEN** `HTTPAddr=0.0.0.0:1080` 且 `AllowRemote=true` 但用户名或密码为空
- **THEN** 代理 MUST 拒绝启动并返回错误，说明需要凭据

#### Scenario: 非回环且未显式允许
- **WHEN** `HTTPAddr=192.168.1.10:1080` 且 `AllowRemote=false`
- **THEN** 代理 MUST 拒绝启动并返回错误，说明需要 `--allow-remote`

### Requirement: 连接与字节计数
代理 MUST 维护 `ActiveConnections` 与 `TotalConnections` 两个计数器，MUST 为每次成功建立的出站连接累计 `TotalConnections`，MUST 在连接打开时累计 `ActiveConnections`、在连接关闭时递减。每次通过某接口成功拨号 MUST 在该接口的 `BytesSent` / `BytesRecv` 上累计实际字节数。

#### Scenario: 连接计数生命周期
- **WHEN** 一次出站连接建立
- **THEN** `TotalConnections` 与 `ActiveConnections` 各 +1
- **WHEN** 该连接关闭
- **THEN** `ActiveConnections` -1，`TotalConnections` 保持不变

#### Scenario: 接口字节计数
- **WHEN** 通过接口 A 传输 1 KB 上行 + 2 KB 下行
- **THEN** 接口 A 的 `BytesSent` +1024，`BytesRecv` +2048

### Requirement: 拨号失败回退
代理 MUST 对每次逻辑拨号按策略返回的候选列表顺序依次尝试，单个候选失败 MUST NOT 终止整体拨号，MUST 在整体超时（`DialTimeout`）内继续尝试后续候选。所有候选失败时 MUST 返回聚合错误。

#### Scenario: 主接口超时，备接口成功
- **WHEN** 候选列表中接口 A 拨号超时、接口 B 拨号成功
- **THEN** 代理 MUST 使用接口 B 建立连接
- **THEN** 接口 A 的失败 MUST 被记录但不阻断整体流程

#### Scenario: 全部候选失败
- **WHEN** 候选列表中所有接口拨号均失败
- **THEN** 代理 MUST 返回包含每个候选失败原因的错误
- **THEN** 该次拨号 MUST NOT 计入任何接口的字节计数

### Requirement: 超时配置
代理 MUST 提供可调的 `DialTimeout`（总拨号超时）、`DialAttemptTimeout`（单次候选尝试超时）、`ReadHeaderTimeout`、`IdleTimeout`、`ResponseHeaderTimeout`，未显式设置时 MUST 使用安全默认值。`DialAttemptTimeout` 超过 `DialTimeout` 时 MUST 被截断为 `DialTimeout`。

#### Scenario: 默认值
- **WHEN** 配置未指定任何超时
- **THEN** `DialTimeout=15s`、`DialAttemptTimeout=5s`、`ReadHeaderTimeout=10s`、`IdleTimeout=90s`、`ResponseHeaderTimeout=30s`

#### Scenario: 尝试超时超过总超时
- **WHEN** `DialTimeout=3s` 且 `DialAttemptTimeout=5s`
- **THEN** 有效 `DialAttemptTimeout` MUST 为 `3s`

### Requirement: Server 单次使用
`Server` 实例 MUST 为单次使用：调用 `Stop` 之后 MUST NOT 再次 `Start`，需要新代理时 MUST 创建新的 `Server`。`Stop` MUST 是幂等的，多次调用 MUST 不产生副作用。

#### Scenario: Stop 后不再 Start
- **WHEN** 对同一 `Server` 调用 `Stop` 后再调用 `Start`
- **THEN** `Start` MUST 返回"already started"错误

#### Scenario: 多次 Stop
- **WHEN** 对同一 `Server` 连续调用 `Stop` 两次
- **THEN** 两次调用 MUST 均成功，第二次 MUST 不产生副作用

### Requirement: 监听就绪先于系统代理
代理核心的 `Start` MUST 在返回前完成 HTTP 监听绑定（SOCKS5 监听为尽力而为）。这保证调用方（`app.Session`）可以在 `Start` 返回后安全地切换系统代理指向该地址。

#### Scenario: HTTP 监听绑定失败
- **WHEN** `HTTPAddr` 端口被占用
- **THEN** `Start` MUST 返回错误，MUST NOT 启动任何 goroutine 或打开监听

#### Scenario: HTTP 绑定成功、SOCKS5 绑定失败
- **WHEN** HTTP 端口可用、SOCKS5 端口被占用
- **THEN** `Start` MUST 成功返回，HTTP 代理可用，SOCKS5 地址为空

### Requirement: 并发安全
代理 MUST 支持并发请求处理。`GetStats`、`HTTPAddr`、`Socks5Addr` 等查询方法 MUST 线程安全。`active` 连接集合 MUST 在并发 track/untrack 下保持一致。

#### Scenario: 并发 GetStats
- **WHEN** 多个 goroutine 同时调用 `GetStats`
- **THEN** 每次调用 MUST 返回一致的状态快照，MUST NOT 发生数据竞争
