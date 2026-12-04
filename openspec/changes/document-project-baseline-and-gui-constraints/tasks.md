# Tasks

## 1. OpenSpec 产物完整性验证

- [ ] 1.1 运行 `openspec validate --change document-project-baseline-and-gui-constraints --strict`，确认 proposal、8 个 spec 文件、design、tasks 全部通过严格校验（无 warning），产物路径与 `openspec status --json` 中 `artifactPaths` 一致
- [ ] 1.2 核对 8 个 spec 文件与 `internal/` 对应模块的代码行为一致：`proxy-core` ↔ `internal/proxy/server.go`、`interface-management` ↔ `internal/netif/interface.go` + `interface_windows.go` + `interface_linux.go`、`load-balancing` ↔ `internal/balancer/balancer.go` + `roundrobin.go` + `failover.go`、`session-lifecycle` ↔ `internal/app/session.go`、`system-proxy` ↔ `internal/sysproxy/manager.go` + `sysproxy_windows.go` + `sysproxy_linux.go`、`single-instance` ↔ `internal/instance/lock.go` + `process_windows.go` + `process_linux.go`、`cli-tui` ↔ `cmd/multi-isp-proxy/main.go` + `internal/tui/*.go`、`gui-integration-constraints` ↔ 约束集合（无对应代码，纯约束）。验证方式：人工逐条比对 spec 场景与代码实现，确认无遗漏、无虚构
- [ ] 1.3 运行 `go test -race ./...`，确认现有测试套件全部通过（基线不修改代码，测试应全绿），验证"保证原有功能不回归"约束在基线时点成立

## 2. 后续 GUI 变更拆分建议记录

- [ ] 2.1 在本 Change 归档前，把后续 GUI 开发建议拆分的 OpenSpec Change 清单记录到 `openspec/changes/document-project-baseline-and-gui-constraints/` 下的 `followup-gui-changes.md`（非 OpenSpec 标准产物，仅作备忘），清单应包含：(a) `gui-foundation`（Wails 项目骨架、构建、单实例锁接入、崩溃恢复接入）、(b) `gui-interface-picker`（接口发现 UI、选择交互、健康状态展示）、(c) `gui-mode-config`（Round-Robin/Failover 选择、代理地址配置、系统代理开关）、(d) `gui-running-monitor`（实时流量/连接数展示、统计重置、停止代理）、(e) `gui-error-handling`（错误传递、fatal 事件、清理重试）。验证方式：清单文件存在且每项都引用了 `gui-integration-constraints` 中对应的约束需求

## 3. 归档前检查

- [ ] 3.1 确认 `gui/` 目录未被本 Change 修改（`git status gui/` 无 diff），验证"本基线 Change 不修改 gui/"约束
- [ ] 3.2 确认 `internal/` 与 `cmd/` 目录未被本 Change 修改（`git status internal/ cmd/` 无 diff），验证"不修改业务代码"约束
- [ ] 3.3 运行 `openspec validate --change document-project-baseline-and-gui-constraints`（非 strict），确认变更可被归档

## Workflow follow-up

- 归档本 Change 后，`openspec/specs/` 下会出现 8 个新能力的主规格。
- 后续 GUI Change 在 proposal 中 MUST 引用 `gui-integration-constraints` 能力。
- 首个 GUI Change（`gui-foundation`）启动前，应重新审视 `gui/` 目录是否符合全部约束，不符合的部分在 proposal 中显式声明处理方式。
