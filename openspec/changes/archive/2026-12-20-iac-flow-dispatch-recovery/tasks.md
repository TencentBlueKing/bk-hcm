## 1. 契约扩展与公共支撑

- [x] 1.1 更新 `cmd/iac-server/logics/orchestrator/orchestrator.go`：`ExecuteReq` 补充必填 `SpecID string`（`json:"spec_id" validate:"required,lte=64"`），在 `ExecuteReq.Validate()` 中增加 `Mode.Validate()` 校验，并同步更新 `cmd/iac-server/logics/orchestrator/orchestrator_test.go`
- [x] 1.2 扩展 `cmd/iac-server/logics/orchestrator/common/errors.go`：提供脱敏错误/原因构造器（白名单字段：`stage`、`run_id`、`flow_id`、`block_id`、`action_id`、`op`、`action`、错误类型，过滤原始载荷与敏感文本）以及确定性业务错误与瞬时依赖错误的判定辅助函数，并补充单测
- [x] 1.3 在 `cmd/iac-server/logics/orchestrator/plan/` 新增 `TranslateTaskResults`（将 `[]coreasync.AsyncFlowTask` 翻译为 `map[string]PlanTaskResult`，保留 `HasDiff` 三态与脱敏解码错误）与 `RestorePlanNodesFromTasks`（从 `PlanNodeTaskParam` + `ActionID` 按数值序无损还原 `[]PlanNode`），清理 `plan/synthesize.go` 中的转换层 `TODO` 并补充单测

## 2. 配置体系与公共 Flow 状态推进复用

- [x] 2.1 ~~定义 `BlockLoader` 接口并实现默认 `SpecBlockLoader`~~（已取消并移除：编排层不反向依赖 `iac_spec_node` / `iacparser`，`plan_building && plan_graph IS NULL` 改为在恢复阶段直接收敛为 `failed` 交由上层处理）
- [x] 2.2 新增 `pkg/cc` 编排器配置 `IacOrchestratorConfig`（`watchIntervalSec` / `maxConcurrency`）并接入 `IacServerSetting` 与 `cmd/iac-server/etc/iac_server.yaml`；在 `common/flow_submit.go` 导出公共 `UpdateFlowInitToPending` 消除重复

## 3. Orchestrator 双模式调度与统一非阻塞状态机

- [x] 3.1 在 `cmd/iac-server/logics/orchestrator/` 实现具体 `Orchestrator` 结构与构造器（接收 `ClientSet` 与 `cc.IacOrchestratorConfig`），实现进程内 `inFlight` 去重锁（`tryAcquire`/`release`）与单拍有界并发池
- [x] 3.2 实现 `Orchestrator.Execute(kt, req)` 同步入口：入参校验 → `StateManager.GetRepositoryStates` → `plan.BuildPlanGraph`（失败时写入 `phase=failed` + 脱敏 `reason` 的 `iac_run` 留痕并附 TODO：后续 `iac_run` 创建收口至上层、此处仅更新状态）→ 带 `PlanGraph` 创建 `iac_run`（`plan_building`，同附 TODO）→ `PlanDispatcher.SubmitPlanFlow` → 直接返回 `ExecuteResp`
- [x] 3.3 实现统一非阻塞幂等状态机（按需就地实现 `ListTask` 分页、`task_management` 终态同步等私有辅助），覆盖六阶段列判据分支：`plan_building`（`plan_graph IS NULL` 孤儿记录直接收敛 `failed` / 有图直接提交 / 空图直接 `CompletePlan`）、`plan_running`（单次查询 `GetFlow`，`FlowInit` 调 `common.UpdateFlowInitToPending` 等下一拍 / 未终态等下一拍 / 失败阻断 Apply / 成功翻译并 `CompletePlan` 与按 `Mode` 分流）、`apply_building`（无图基于已落盘 `plan_results` + 还原 `PlanNodes` + 最新 `States` 建图 / 有图直接提交严禁重算 / 空图跳过建流直接 `succeeded`）、`apply_running`（单次查询 `apply_flow_id` / 成功收口 / 失败标 `failed` 且不改动 `iac_state`）

## 4. `pkg/cron` 巡检任务与 iac-server 服务装配

- [x] 4.1 实现单拍巡检方法与 `croncore.Task` 适配任务（`Next()` 读取 `cc.IacServer().Orchestrator.WatchIntervalSec`，`Do(kt)` 检查 `sd.IsMaster()` 主节点守卫、拉取启用租户或回退 `DefaultTenantID`、为每个租户创建独立 `tenantKt` 分页查询非终态 `iac_run` 并通过 `inFlight` 去重与有界并发池并发推进）
- [x] 4.2 将 `Orchestrator` 与 `pkg/cron` 接入 `cmd/iac-server/service/capability/capability.go` 与 `cmd/iac-server/service/service.go`（在 `NewService` 初始化 Orchestrator 与 `cron.Init`、注册巡检 cron 任务，并在 `shutdown.AddNotifier()` 时调用 `cron.Stop()` 优雅停机）

## 5. 测试基础设施与全量验收验证

- [x] 5.1 扩展 `cmd/iac-server/logics/orchestrator/common/flowtest/server.go`：支持多租户隔离的 `iac_runs`（`create`/`list`/`update`）、`iac_state/list`、`tenants/list`、`/api/v1/task/flows/{id}`、`/api/v1/task/tasks/list`、`task_managements/update` 状态更新，以及模拟节点结果返回与瞬时网络失败注入
- [x] 5.2 编写双模式调度单测：覆盖 AC-401（`plan_only` 完结不触发 Apply）、AC-402（`plan_and_apply` Plan 失败阻断 Apply）、AC-403（全 `NoOp` 无残留 `Deposed` 跳过空 Apply Flow）、`ErrPreventDestroy` 阻断同步失败任务单、空 Plan 图含/不含历史 `Deposed` 场景，以及 Apply 终态成功与失败保留 `iac_state` 现场
- [x] 5.3 编写六阶段恢复与并发控制单测：覆盖全部 6 条 §11.4 列判据恢复分支（含 AC-404 `apply_running` 续等零重复提交、AC-405 `apply_building` 已落图零重算、`FlowInit` 崩溃缝隙 CAS 补推）、`inFlight` 防重入、`sd.IsMaster() == false` 跳过，以及瞬时超时不误标 `failed` 并等待下轮恢复
- [x] 5.4 编写性能、容量与安全验收测试：`TestOrchestrate500Instances`（AC-P401，含新建/更新/CBD/孤儿/改绑混合拓扑）、100 条四阶段非终态记录恢复接管耗时 < 5s（AC-P402）、跨租户 `T1/biz=100` 与 `T2/biz=200` 同名 `block_id` 隔离（AC-S401），以及注入 `"SECRET_TOKEN_MOCK_9981"` 校验全链路日志与 `iac_run.reason` 零泄露（AC-S402）
- [x] 5.5 运行 `go test -race -v ./cmd/iac-server/...` 与 `go vet ./cmd/iac-server/...` 确认全部测试通过且无数据竞争，更新 `cmd/iac-server/service/service_test.go`（如装配变更影响现有测试）
