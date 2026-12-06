## Why

整份 Plan 合成出实例动作后，`iac-server` 还不能直接交给 `task-server` 执行云上变更：替换实例要拆成创建与销毁两个节点，CBD 替换要先建新对象并把旧对象暂存到确定性的 `DeposedKey` 下，历史残留 `Deposed` 也需要独立销毁节点；若建边顺序不当，级联替换、原地改绑、删中间层改直连和依赖反转会触发云侧引用拒删或在图内成环。本变更实现 Apply 图的拆点、Pass 1～4 四趟扫描建边与传递约简，并按与 Plan 一致的边界发起 Apply 异步任务流及更新 `iac_run`。

## What Changes

- 补齐 `ObjectRecord` 在旧依赖计算与无配置 `#destroy` 执行时所需的元数据字段（`DependsOn`、定位三元组 `Plugin`/`PluginInstanceID`/`TypeName` 与 `Identity`），并在 `cmd/iac-server/logics/orchestrator` 定义 `ApplyBuildInput`、`ApplyNode`、`ApplyTaskDetailParam`、`ApplyNodeTaskParam`、`ApplyFlowSubmitResult` 与 `ErrInvalidParam`。
- 在 `pkg/criteria/enumor` 补充 Apply 异步任务流枚举：`FlowIacApply`、`ActionIacApplyNode`、`TaskIacApply` 及对应 `Validate()` 分支。
- 实现 Apply 拆点与 `DeposedKey` 派生（F-301）：按 `[]PlanRecord` 拆分 `#apply`、`#destroy`、`#forget`；`CreateThenDelete` 派生并校验 `d_{run_id}`；历史残留 `Deposed` 沿用原 `DeposedKey` 并从 `State[block_id].Deposed[key]` 读取 `Prior` 与 `OldDeps`；全 `NoOp` 返回空切片。
- 实现 Pass 1～4 四趟扫描管线与传递约简（F-302）：
  - Pass 1：新依赖正向连边 `U#apply → V#apply`。
  - Pass 2：单向建立同实例先删后建、`StateDeps` 销毁到 `#apply`、旧依赖反向清理（豁免 `V=CBD` 且 `U=DBC` 的 `V#destroy → U#destroy`）及旧下游销毁到旧上游原地更新。
  - Pass 3：收集 `initDefer` 种子（本次 CBD、历史 `Deposed`、被 `Update` 解绑的销毁节点），沿清理链扩散至 `deferDestroy`，翻转 CBD 同实例边，并按两档优先级 + `(d.BlockID, d.DeposedKey, c.BlockID)` 字典序做跨实例防环反转。
  - Pass 4：Kahn 入度剥离成环检测（成环返回 `ErrGraphCycle` 并附带 `(BlockID, Op)`）、两跳可达 DFS 传递约简，以及确定性短序号 `ID`（`"1"`、`"2"`……）与 `DependOn` 映射。
- 实现 Apply 异步任务流发起与 `iac_run` 更新（`ApplyDispatcher.SubmitApplyFlow`）：落盘 `iac_run.apply_graph`；空图时直接将 `iac_run` 推进至 `succeeded`；非空图时创建 `task_management` 与 `task_detail`、回写 `apply_task_management_id`、提交 `IsInitState=true` 的 `FlowIacApply`、绑定任务单与明细、将 `iac_run` 更新为 `apply_running`（写入 `apply_flow_id` 并清空 `apply_graph` 为 `[]`）、CAS 推进 Flow 至 `pending`；中途失败取消孤立任务单并标记 `iac_run` 为 `failed`。
- 不实现 `task-server` 侧调用 `hc-service` 的 `ActionIacApplyNode` 执行器（含 `lifecycle.destroy = false` 跳过云端删除），不实现 Flow 轮询等待与中断恢复，不更新 `iac_state`，不实现 `data-service` handler 与 DAO。

## Capabilities

### New Capabilities

- `iac-apply-graph`：Apply 节点拆分、`d_{run_id}` 确定性键派生、历史残留 `Deposed` 销毁节点构建、Pass 1～4 四趟扫描建边、防环反转与两跳可达 DFS 传递约简。
- `iac-apply-flow-dispatch`：Apply 异步任务流枚举注册、任务流创建（`task_management` + `task_detail` + `async_flow`）与 `iac_run` 在 Apply 发起阶段的更新。

### Modified Capabilities

（无。`openspec/specs/` 中尚无 Apply 建图或 Apply 任务流发起的基线 spec。）

## Impact

- **代码**：
  - `pkg/criteria/enumor`：`async_flow_name.go`、`async_task_name.go`、`task.go` 新增 IaC Apply 枚举与校验分支。
  - `cmd/iac-server/logics/orchestrator`：扩展 `plan_types.go`（`ObjectRecord` 字段）与 `plan_errors.go`（`ErrInvalidParam` 及 Apply 环错误格式化），新增 `apply_types.go`、`apply_graph.go`、`apply_flow.go` 及对应表驱动单测与 1000 节点基准测试。
- **依赖**：复用 `pkg/iacparser.Block`、`pkg/criteria/enumor`（`ApplyAction`、`ApplyOp`、`BlockKind`、`RunPhase`）、`pkg/client/data-service` 与 `pkg/client/task-server`。不引入任何外部图论库。
- **消费方**：后续《Flow双模式调度与中断幂等恢复》串联 Plan 与 Apply 调度等待及恢复；`task-server` 执行器子需求消费 `ActionIacApplyNode` 与 `ApplyNodeTaskParam`。
- **不改动**：`orchestrator.Interface.Execute` 签名、`BuildPlanGraph` / `SynthesizePlan` 既有行为、`cmd/iac-server` HTTP 路由、`cmd/data-service` handler、数据库表结构、北向插件协议。
