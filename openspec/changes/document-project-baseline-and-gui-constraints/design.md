# Design

## Context

本变更是纯文档型基线记录，不修改业务代码。设计决策集中在 OpenSpec 产物的组织方式上：如何划分能力、如何记录现有行为、如何为后续 GUI 变更设定可执行的约束。

项目当前技术栈：Go 1.25+、Bubbletea v2（TUI）、go-socks5（SOCKS5）、Wails v2（实验性 GUI，见 `gui/` 目录）。平台：Windows 为主，Linux 实验。

## Goals / Non-Goals

**Goals:**
- 在 OpenSpec 中固化对现有代理核心 8 个能力域的完整行为描述，作为后续变更的回归基线。
- 声明 GUI 开发的 9 条硬性约束，使每个后续 GUI Change 都能被客观验收。
- 保持 OpenSpec 产物与现有代码一致，不引入与代码不符的"理想化"行为。

**Non-Goals:**
- 不修改 `internal/` 或 `cmd/` 或 `gui/` 下任何代码。
- 不实现 GUI 功能。
- 不评估 Wails 是否适合作为最终 GUI 框架（留给后续 GUI Change 决定）。
- 不定义 GUI 的 UI/UX 细节（界面布局、交互流程等）。

## Decisions

### D1: 能力划分粒度

**决策**：按现有代码模块边界划分 8 个能力，而非按功能特性（如"启动代理"、"停止代理"）划分。

**理由**：
- 模块边界清晰（`internal/proxy`、`internal/balancer`、`internal/netif`、`internal/app`、`internal/sysproxy`、`internal/instance`、`cmd/multi-isp-proxy`+`internal/tui`），与代码组织一一对应。
- 后续 GUI 约束能力（`gui-integration-constraints`）按"对现有模块的引用关系"来声明，避免重复描述模块行为。
- 按功能特性划分会导致同一模块的行为被分散到多个能力中，归档时难以维护。

**备选方案**：
- 按功能特性划分（如 `proxy-startup`、`proxy-shutdown`、`interface-discovery` 等）：粒度更细但导致 8 个模块的行为被拆分到 15+ 个能力中，维护成本高。
- 单一 `proxy-core` 能力：过于粗粒度，无法单独引用"系统代理恢复"约束。

### D2: 现有 `gui/` 目录的定位

**决策**：在 `gui-integration-constraints` 能力中明确 `gui/` 为"未经验证的实验代码"，本基线 Change 不修改它，后续 GUI Change 必须重新审视。

**理由**：
- `gui/` 是在本基线之前引入的实验代码，未经约束校验。
- 直接把它纳入基线会固化其潜在违规（如直接操作 `netif` 而非通过 `app.Session`）。
- 标记为"实验代码"给后续 Change 留出修复/重写的空间，同时不阻塞基线归档。

**备选方案**：
- 把 `gui/` 纳入基线：会固化未验证行为，违背"禁止假数据"约束。
- 删除 `gui/`：超出本变更范围（"不修改业务代码"）。

### D3: 约束的表述方式

**决策**：`gui-integration-constraints` 的每条需求都用"WHEN 审查 GUI 代码 / WHEN GUI 启动 / WHEN GUI 退出"等可验证场景表述，而非"GUI 应该复用核心"这类模糊描述。

**理由**：
- 约束必须可被后续 Change 的 tasks 验收。
- 模糊约束无法被 `go test` 或代码审查客观判定。
- 可验证场景直接对应到"代码审查检查项"或"集成测试用例"。

### D4: 不创建 `openspec/config.yaml` 的 context/rules

**决策**：保持 `config.yaml` 的 context 与 rules 为空（仅 schema 声明）。

**理由**：
- 项目约束已通过 `gui-integration-constraints` 能力显式记录，无需在 config 中重复。
- config 的 context 适合放"跨所有 Change 的通用背景"（如语言、平台），当前这些都已能从 `go.mod` 与代码中推断。
- 避免 config 与 spec 漂移。

### D5: 本 Change 的 tasks 范围

**决策**：tasks.md 仅包含"验证 OpenSpec 产物完整性"与"记录后续 GUI 变更建议"两项，不包含任何代码修改任务。

**理由**：
- 本变更是纯文档型，apply 阶段不应产生代码 diff。
- 后续 GUI 变更会各自有自己的 tasks，本 Change 的 tasks 不应预支后续工作。

## Risks / Trade-offs

- **[基线漂移]** 后续代码变更若未同步更新 OpenSpec 主规格，基线会与代码不一致。→ 缓解：在 `gui-integration-constraints` 中声明"保证原有功能不回归"，要求每个 Change 跑 `go test -race ./...`；后续可考虑 CI 中加 `openspec validate`。
- **[能力粒度争议]** 8 个能力的划分可能在后续被质疑（如 `cli-tui` 是否应拆分为 `cli` 与 `tui`）。→ 缓解：当前 `cli-tui` 已包含 CLI 参数与 TUI 阶段两部分，若后续变更需要独立演进可再拆分，本基线不预支。
- **[gui/ 实验代码的误导]** 开发者可能误以为 `gui/` 是正式交付物。→ 缓解：`gui-integration-constraints` 最后一条需求显式声明其实验状态，proposal 的 Impact 部分也提到。
- **[约束过严]** "禁止 Mock"约束可能在 GUI 单元测试中被误解为"不能写任何 mock"。→ 缓解：约束针对"展示给用户的状态"，单元测试中 mock `SystemProxy` 接口（如现有 `session_test.go` 的 `fakeSystemProxy`）不在禁止范围内。

## Migration Plan

本变更为纯文档型，无部署与回滚需求。归档后：
1. `openspec/specs/` 下会出现 8 个新能力的主规格。
2. 后续 GUI Change 在 proposal 中 MUST 引用 `gui-integration-constraints`。
3. 现有 `gui/` 目录保持原样，待后续 Change 处理。

## Open Questions

- 后续 GUI 是否继续使用 Wails v2，还是换用其他框架（如 Fyne、walk）？→ 不影响本基线，留给首个 GUI Change 决定。
- GUI 是否需要支持"运行中热切换模式"（Round-Robin ↔ Failover）？→ 当前 `app.Session` 不支持热切换，若需要属于对 `session-lifecycle` 的 MODIFIED，需在 GUI Change 中显式声明。
- GUI 是否需要托盘图标/后台运行？→ 属于 `cli-tui` 之外的新能力，需在 GUI Change 中新增。
