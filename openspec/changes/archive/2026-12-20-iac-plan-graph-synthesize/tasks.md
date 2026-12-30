## 1. 枚举与领域类型（`iac-plan-flow-dispatch`、`iac-plan-graph`、`iac-plan-synthesize`）

- [x] 1.1 在 `pkg/criteria/enumor` 补充 Plan 异步任务流枚举及校验：`async_flow_name.go` 新增 `FlowIacPlan = "iac_plan"` 并加入 `defaultFlowNameMap`；`async_task_name.go` 新增 `ActionIacPlanNode = "iac_plan_node"` 并加入 `ActionName.Validate()`；`task.go` 新增 `TaskManagementResIac = "iac"`（加入 `TaskManagementResource.Validate()`）与 `TaskIacPlan = "iac_plan"`
- [x] 1.2 新增 `cmd/iac-server/logics/orchestrator/plan_types.go`，定义 `PlanNode`、`PlanNodeTaskParam`（不含冗余 `id`/`bk_biz_id`/`run_id`，含 `Validate()`）、`PlanTaskDetailParam`（仅含 `block_id`/`kind`，含 `Validate()`）、`PlanTaskResult`（`HasDiff *bool`，json `has_diff` 且无 `omitempty`）、`PlanRecord`（`Action` 使用 `enumor.ApplyAction`）、`StateRecord`、`ObjectRecord` 与 `PlanFlowSubmitResult`
- [x] 1.3 新增 `cmd/iac-server/logics/orchestrator/plan_errors.go`，导出领域错误哨兵 `ErrMissingDependency`、`ErrGraphCycle`、`ErrPreventDestroy` 及脱敏错误构造函数（文案仅包含 `block_id`、属性路径名或动作枚举，不包含 `Config`、`Prior.State` 或 `Private` 原始内容）

## 2. Plan 建图与 CBD 传播（`iac-plan-graph`）

- [x] 2.1 新增 `cmd/iac-server/logics/orchestrator/plan_graph.go`，以 Builder 模式（`planGraphBuilder`）与 `kt *kit.Kit` 错误脱敏日志实现 `stateKey(block)`（成对跳过 `module.<name>` 精准剥离节点级 `import.`，正确处理子模块名为 `import` 与下标引号含 `.import.`）、配置节点映射、`import` 与同名 `resource` 共存及非法重复地址拦截、`blocks` 顺序递增编号（`"1"`、`"2"`……）
- [x] 2.2 在 `plan_graph.go` 中实现孤儿实例识别：仅对 `Current != nil` 且未被本次配置状态地址命中的 `state` 条目按 `block_id` 字典序追加孤儿 `PlanNode`（`Block == nil`、`DependOn` 为空、不加入 `configIndex`），跳过仅含 `Deposed` 的记录且不产生 `import` 孤儿
- [x] 2.3 在 `plan_graph.go` 中实现 `DependsOn` 存在性校验（缺失返回 `ErrMissingDependency`）、前置节点序号连边、Kahn 算法无环校验（成环返回 `ErrGraphCycle`），以及无环后的 CBD 沿 `resource` 链向上游传播（遇 `data`/`import` 停止且不打标、不翻转边），保证 `BuildPlanGraph` 不修改入参

## 3. 动作合成与 `prevent_destroy` 校验（`iac-plan-synthesize`）

- [x] 3.1 新增 `cmd/iac-server/logics/orchestrator/plan_synthesize.go`，带 `kt *kit.Kit` 实现错误脱敏日志、非孤儿节点 `PlanTaskResult` 完整性校验（`results` 以 `PlanNode.ID` 为键，必须存在且 `Status == "Succeeded"`；`PlanTaskResult` 是 flow task 加工结果）与 11 级优先级 9 类 `enumor.ApplyAction` 合成逻辑（含首次导入时同名 `import` 配对 `resource` 合成 `NoOp`）
- [x] 3.2 在 `plan_synthesize.go` 中实现 `HasDiff` 三态判定与缺省回退（`HasDiff != nil` 优先遵循 `*HasDiff`；`HasDiff == nil` 时按 JSON 解码 `Prior.State` 与 `PlannedState` 深度对比并结合 `UnknownPaths` 判定 `Update`/`NoOp`，解码失败不泄露原始字节）
- [x] 3.3 在 `plan_synthesize.go` 中实现历史残留 `Deposed` 扫描（按 `(block_id, deposed_key)` 字典序追加带原 `DeposedKey` 的 `Delete` 记录）与 `prevent_destroy` 阻断校验（命中 `Delete`/`CreateThenDelete`/`DeleteThenCreate` 返回 `ErrPreventDestroy`）

## 4. Plan 异步任务流提交与 `iac_run` 状态更新（`iac-plan-flow-dispatch`、`iac-plan-synthesize`）

- [x] 4.1 新增 `cmd/iac-server/logics/orchestrator/plan_flow.go`，`PlanDispatcher` 直接持有 `*dataservice.Client` 与 `*tsclient.Client` 本体及 `NewPlanDispatcher(apiClient *client.ClientSet)` 生产构造器
- [x] 4.2 实现 `PlanDispatcher.SubmitPlanFlow(kt, runID, bkBizID, nodes)`：按固定顺序落盘 `iac_run.plan_graph`（空图直接跳过建流）→ 创建 `task_management`（非 nil 空 `Vendors`/`AccountIDs`）与按 `constant.BatchOperationMaxLimit` 分批创建 `task_detail`（返回 ID 与 nodes 下标一一对应）→ 回写 `iac_run.plan_task_management_id` → 以 `IsInitState=true` 提交 `FlowIacPlan`（`ActionID` 直接使用 `PlanNode.ID`，携带 `PlanNodeTaskParam`）→ 回写 `task_management.flow_ids` 与 `task_detail` 关联 → 更新 `iac_run`（`plan_flow_id` + `plan_running` 并同步清空 `plan_graph` 为 `[]`）→ CAS 推进 Flow 从 `init` 至 `pending`（不创建 CLB 从 Flow）；发起方不自校验请求；每步失败记录脱敏日志，中途失败时取消孤立 `task_management` 并标记 `iac_run` 为 `failed`
- [x] 4.3 实现 `PlanDispatcher.CompletePlan`：调用 `SynthesizePlan`，成功时将 `[]PlanRecord` 写入 `iac_run.plan_results` 并按 `RunMode` 推进阶段（`plan_only` → `succeeded`，`plan_and_apply` → `apply_building`），失败时（含 `ErrPreventDestroy`）更新 `iac_run` 为 `failed` 并写入 `reason`

## 5. 测试与性能基准验证

- [x] 5.1 新增 `cmd/iac-server/logics/orchestrator/plan_graph_test.go`，包含带顶部 ASCII 期望结果图的完整建图场景用例 `TestBuildPlanGraphFullScenario`，以及表驱动覆盖配置/孤儿确定性编号、`import` 目标地址（含多 `.import.` 路径）与配对 `resource` 共存、非法重复地址报错、仅含 `Deposed` 跳过、空 `blocks` 全量孤儿、`ErrMissingDependency`（含依赖孤儿）、`ErrGraphCycle`、CBD 沿 `resource` 传播与 `data`/`import` 阻断、错误文案脱敏，以及 1,000 节点 3,000 边 `BenchmarkBuildPlanGraph`（断言耗时 < 15ms，覆盖 AC-201～AC-204、AC-P201）
- [x] 5.2 新增 `cmd/iac-server/logics/orchestrator/plan_synthesize_test.go`，表驱动覆盖 9 类动作合成、首次导入配对 `resource` 合成 `NoOp` 与二次运行正常更新、`HasDiff` 三种 JSON 形态反序列化与缺省回退、非孤儿缺失/失败结果拦截、历史 `Deposed` 追加 `Delete`、`prevent_destroy` 阻断三类销毁动作（覆盖 AC-201、AC-205、AC-206）
- [x] 5.3 新增 `cmd/iac-server/logics/orchestrator/plan_flow_test.go`，通过 `httptest.NewServer` + `client.NewClientSet` 验证新增枚举 `Validate()`、正常建流 9 步顺序与每步请求体 `Validate()`（含 `markPlanRunning` 同步清空 `plan_graph` 为 `[]`）、空图跳过建流、`CreateCustomFlow`/`TaskDetail.Update` 失败时取消任务单与 `iac_run` 标 `failed`（不抢跑 `plan_running`/`pending`），以及 `CompletePlan` 在 `plan_only`/`plan_and_apply`/合成失败三种分支下的 `iac_run` 更新
- [x] 5.4 执行 `go test -v -race ./pkg/criteria/enumor/... ./cmd/iac-server/logics/orchestrator/...` 与 `go test -bench=BenchmarkBuildPlanGraph -benchmem ./cmd/iac-server/logics/orchestrator/...`，确认全部单测、竞态检查与 < 15ms 性能指标通过
