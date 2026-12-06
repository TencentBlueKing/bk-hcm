## Context

调度器管理 IaC 版本并决定何时执行。解析器把 HCL 解析成 `[]*iacparser.Block`。调度器随后调用编排器的一个入口，由编排器把 blocks 编成可执行图并提交到 task-server。

图节点、动作记录和状态对象要等建图、合成子需求真正读写时再定义。存储访问走 data-service，本变更只给出可调用的客户端。

## Goals / Non-Goals

**Goals:**

- 在 `cmd/iac-server/logics/orchestrator` 冻结编排器接口 `Interface` 及其启动方法 `Execute`。
- `ExecuteReq` 只包含 `BkBizID`、`SpecVersion`、`Mode`、`Blocks`。
- 给出 `iac_run`、`iac_state` 的 data-service 请求模型和客户端方法，图与对象列保持 `json.RawMessage`。

**Non-Goals:**

- 不定义 `PlanNode`、`PlanRecord`、`ApplyNode`、`StateRecord`、`ObjectRecord`、`FlowSubmit` 等图结构。
- 不实现 `stateKey`、`DeposedKey`、`ActionID` 校验。
- 不定义本包错误哨兵，参数错误使用项目已有的 validator / `errf`。
- 不实现内存 Mock、data-service handler、DAO、DDL。
- 不实现设计文档 §11.3 的四类 `iac_state` 写操作。
- 不调用 `task-server`，不注册 `POST /api/v1/iac/runs`。

## Decisions

### 1. 编排入口

```go
// package orchestrator (cmd/iac-server/logics/orchestrator)
type Interface interface {
    Execute(kt *kit.Kit, req *ExecuteReq) (*ExecuteResp, error)
}
```

按 HCM 现有 `cmd/<server>/logics/<domain>` 分层（与 `cmd/iac-server/logics/audit` 一致），把编排器作为进程内领域逻辑接口放在 `cmd/iac-server/logics/orchestrator`，不暴露 HTTP 接口。后续任务实现该 `Interface` 并实例化，通过 `cmd/iac-server/service/capability.Capability` 注入，供 `service` 层的调度器直接调用，避免 `service` 根包与子包产生循环依赖。

`ExecuteReq` 携带 `BkBizID`、`SpecVersion`、`Mode`、`Blocks`。`Validate()` 使用 `validator.Validate.Struct`。`Mode` 使用 `enumor.RunMode`，返回阶段使用 `enumor.RunPhase`。本变更只定义接口与入出参，不实例化。

建图逻辑留到对应子需求，与它们的入参结构一起定义。

### 2. data-service 客户端

客户端挂在 `pkg/client/data-service/global.Client`：

- `IacRunClient`：`/iac_runs/create|update|list|delete`
- `IacStateClient`：`/iac_states/create|update|list|delete`

Create / Update 使用 `items` 批量体，List 使用 `*core.ListReq`，Delete 使用 `filter.Expression`，与现有 `TaskManagementClient` 一致。`plan_graph`、`plan_results`、`apply_graph`、`current_obj`、`deposed_objs` 都是 `json.RawMessage`。

`iac_run` 用 `plan_task_management_id` 与 `apply_task_management_id` 分别关联 plan、apply 的任务单。任务中心在一条 `task_management` 的 detail 全部终态后收口，不能把两个阶段挂在同一条单上。`plan_only` 时 apply 字段保持空。

本变更不注册 `cmd/data-service` 路由。

### 3. 枚举

`RunMode`、`RunPhase`、`ApplyAction`、`ApplyOp` 已在 `pkg/criteria/enumor/iac_dag.go`。本入口只用前两个。Flow / Task 状态继续复用 `enumor.FlowState` / `enumor.TaskState`，成功值是 `success`。

## Risks / Trade-offs

- **[Risk] 后续子需求仍可能改列名** → **Mitigation**：客户端方法固定为 CRUD，JSON 列不解释内部结构，列调整只改请求字段。
- **[Risk] 没有服务端实现时客户端调用会 404** → **Mitigation**：本变更只保证编译期可调用；handler 与 DAO 由存储子需求补齐。

## Migration Plan

编排器接口放在 `cmd/iac-server/logics/orchestrator`，不单独建 `pkg/iacdag`。回滚即删除该目录并去掉两个客户端字段。

## Open Questions

- `iac_state` 的服务端落库归存储适配子需求还是 State 管理子需求，由后续排期决定。客户端两侧都可以调用。
