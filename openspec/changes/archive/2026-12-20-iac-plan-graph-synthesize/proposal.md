## Why

调度器拿到阶段一 `blocks` 之后，还不能判断每个实例该创建、更新、替换还是删除，也不能把 Plan 图交给 `task-server` 执行。Plan 图若漏掉孤儿实例、放过环路，或没有把下游 `create_before_destroy` 传到上游 `resource`，后续 Apply 会在先建后删和先删后建之间成环。北向 Plan 目前也不返回 `has_diff`，只比较落库状态和计划态会把外部漂移误合成 `NoOp`。本变更实现 Plan 建图、CBD 传播、Plan 异步任务流创建（`task_management` + `task_detail` + `async_flow`）与 `iac_run` 状态更新，以及 Plan 动作合成与结果落盘。

## What Changes

- 在 `cmd/iac-server/logics/orchestrator` 定义本需求读写的 `PlanNode`、`PlanTaskResult`、`PlanRecord`、Plan 任务参数 `PlanNodeTaskParam` / `PlanTaskDetailParam` 和内存态 `StateRecord` / `ObjectRecord`。`PlanTaskResult.HasDiff` 使用 `*bool`，动作使用已有的 `enumor.ApplyAction`。
- 在 `pkg/criteria/enumor` 补充 Plan 异步任务流所需枚举：`FlowIacPlan`、`ActionIacPlanNode`、`TaskManagementResIac`、`TaskIacPlan` 及对应 `Validate()` 分支。
- 实现 Plan 建图与 CBD 传播（入参含 `*kit.Kit`，错误返回前记录脱敏日志）：为每个 block 分配递增序号 `ID`，按 `depends_on` 写入前置节点序号；`import` 按成对跳过 `module.<name>` 精准剥离节点级 `import.` 映射到 `to` 地址读 `Prior`，允许 1 个 `import` 与 1 个同名 `resource` 共存共享目标地址 `Prior`；识别 `resource` / `data` 孤儿；依赖缺失返回 `ErrMissingDependency`；Kahn 检测有环返回 `ErrGraphCycle`；`create_before_destroy` 只沿 `resource` 向上游传播，遇到 `data` 或 `import` 停止，不翻转 Plan 边。
- 实现 Plan 异步任务流发起与 `iac_run` 更新：落盘 `plan_graph`；通过 `data-service` 创建 `task_management` 与节点级 `task_detail` 并回写 `iac_run.plan_task_management_id`；通过 `task-server` 提交 `IsInitState=true` 的自定义 `FlowIacPlan`（每个 `PlanNode` 一个 `CustomFlowTask`，`Params` 为 `PlanNodeTaskParam`，不重复携带 `ActionID`/`bk_biz_id`/`run_id`）；回写 `task_management.flow_ids`、`task_detail.flow_id`/`task_action_ids` 与 `iac_run.plan_flow_id`/`phase=plan_running`，并在 Flow 创建完成后同步清空 `iac_run.plan_graph`（写 `[]`）释放大字段空间；最后把 Flow 推进到 `pending` 启动。失败时标记 `iac_run` 为 `failed` 并取消已创建的孤立任务单。
- 实现动作合成与结果落盘（入参含 `*kit.Kit`，错误返回前记录脱敏日志）：按固定优先级产出 9 类 `ApplyAction`（首次导入时与 `import` 配对的 `resource` 合成 `NoOp`）；`HasDiff == nil` 时回退比较 `PlannedState` 与 `Prior.State`，`UnknownPaths` 非空视为 `Update`；为每条历史残留 `Deposed` 追加带原键的 `Delete` 记录；`prevent_destroy` 遇到含销毁的动作返回 `ErrPreventDestroy`；支持将合成结果写入 `iac_run.plan_results` 并按 `RunMode` 推进阶段（`plan_only` → `succeeded`，`plan_and_apply` → `apply_building`）。
- 三个领域错误使用本包哨兵，文案只包含 `block_id` 和动作名。
- 不实现 `task-server` 侧调用 `hc-service` 的 `ActionIacPlanNode` 执行器，不实现 Flow 轮询等待与中断恢复，不展开动态 `count` / `for_each`，不建 Apply 图，不写 `iac_state`，不实现 `data-service` 的 `iac_run` / `iac_state` handler 与 DAO。

## Capabilities

### New Capabilities

- `iac-plan-graph`：Plan 节点映射、孤儿识别、依赖与无环校验、CBD 向上游 `resource` 传播。
- `iac-plan-flow-dispatch`：Plan 异步任务流创建（`task_management` + `task_detail` + `async_flow`）与 `iac_run` 在 Plan 阶段的原子更新。
- `iac-plan-synthesize`：9 类动作合成、`HasDiff` 缺省回退、历史 `Deposed` 的 `Delete` 记录、`prevent_destroy` 阻断，以及合成结果落盘 `iac_run`。

### Modified Capabilities

（无。`openspec/specs/` 中尚无 Plan 建图、Plan 任务流发起或动作合成的基线 spec。）

## Impact

- **代码**：
  - `pkg/criteria/enumor`：`async_flow_name.go`、`async_task_name.go`、`task.go` 新增 IaC Plan 枚举常量与校验分支。
  - `cmd/iac-server/logics/orchestrator`：新增 Plan 建图、Plan 异步任务流提交、动作合成与 `iac_run` 更新代码，以及单元测试与 1000 节点基准测试。
- **依赖**：复用 `pkg/iacparser.Block`、`pkg/client/data-service/global`（`IacRun`、`TaskManagement`、`TaskDetail`）与 `pkg/client/task-server`（`CreateCustomFlow`、`UpdateCustomFlowState`）。不新增外部依赖。
- **消费方**：后续 Flow 调度恢复子需求编排 Plan 发起、轮询等待与合成落盘；Apply 建边子需求读取 `[]PlanRecord` 与 `[]PlanNode`；`task-server` 执行器子需求按 `ActionIacPlanNode` 与 `PlanNodeTaskParam` 实现节点执行。
- **不改动**：`orchestrator.Interface.Execute` 签名、`pkg/client/data-service/global` 与 `pkg/client/task-server` 既有方法签名、`cmd/iac-server` 路由、`cmd/data-service` handler、数据库表、`cmd/task-server` Action 实现、北向插件协议。
