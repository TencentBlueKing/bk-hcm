## Why

在生产环境发布或异常导致 `task-server` 服务重启时，负载均衡（CLB）12 类异步任务（共 13 个 Action）在 WatchDog 重新派发进入 `Action.Run` 后，会被前置校验 `detail.State != init` 拦截在终态写回之前（返回 `status(running) is not init`），导致对应 `task_detail` 永久停留在 `running`、顶层 `task_management` 永久卡在“执行中”，前端无法重试且标准运维（SOPS）自动化流程超时。此外，3 个逐条循环型 Action 在重启重跑时，对同批内已处于 `success` 或 `cancel` 的明细会报错拦截或被外层逻辑覆写状态。

本次变更采用**抓主要矛盾的极简方案**，仅在 `cmd/task-server` 层放行重启残留的 `running` 状态并保护已终态（`success`/`cancel`）明细，以最小改动量彻底解决服务重启卡 `running` 问题。

## What Changes

### 本期包含
- **仅修改 `cmd/task-server` 下全部 12 类操作 `task_detail` 的 CLB 异步任务（共 13 个 Action）**：
  - 涉及 9 个文件共 13 个 Action：
    - 批次型（10 个）：`BatchTaskBindTargetAction`、`BatchTaskDeleteListenerAction`、`BatchTaskSyncLbDeleteAction`、`BatchTaskSyncLbUpsertAction`、`AddTargetToGroupAction`、`RemoveTargetAction`、`ModifyTargetPortAction`、`ModifyTargetWeightAction`、`ListenerRuleAddTargetAction`、`BatchTaskTCloudCreateL7RuleAction`。
    - 逐条循环型（3 个）：`BatchTaskUnBindTargetAction`、`BatchTaskModifyRsWeightAction`、`BatchTaskTCloudCreateListenerAction`。
- **状态校验只放行 `init` 和 `running`（不重跑 `failed` 态，且保护同批已终态明细不被覆写）**：
  - **批次型 Action（10 个）**：
    - 查出 `task_detail` 列表后：若遇到任意 `cancel`，整批跳过返回 `SkipReason` 与 `nil`；若存在未终态明细（`init`/`running`），放行执行并收集 `InitIDs`（仅将 `init` 置为 `running` 避免重复写库）和 `RunnableIDs`（所有未终态明细，排除同批已落盘的 `success`/`failed` 明细）；
    - 当全部明细均已终态时：若存在 `failed`，返回 `errf.InvalidParameter` 拦截；若全为 `success`，直接跳过返回 `SkipReason` 与 `nil`；遇到未知状态立即返回 `errf.InvalidParameter`；
    - 终态写回仅针对 `checkRes.RunnableIDs`，避免覆写同批内已终态的 `success`/`failed` 明细；
    - `BatchTaskDeleteListenerAction` 重入时若监听器已不存在（查询结果为空），主动将 `checkRes.RunnableIDs` 写回 `success` 终态（写回失败返回错误），避免重启前已删完但未写回导致明细永久卡在 `running`；
    - `BatchTaskTCloudCreateL7RuleAction` 在 `checkExistsRule` 中仅检查 `checkRes.RunnableIDs` 对应的规则，跳过已终态明细避免覆写原状态与原因；
    - `ModifyTargetPortAction` 在重入（`len(checkRes.InitIDs) < len(checkRes.RunnableIDs)`）时通过 `filterPendingModifyPortTargets` 查询本地 DB 当前端口并过滤已更新为目标端口的 RS，避免对已改完端口的 RS 再次按旧端口调用云 API 报错；
    - `ListenerRuleAddTargetAction` 将状态写回 `defer` 提前至 `GetResBasicInfo` 之前并修复 `updateErr` 变量遮蔽，避免查询 LB 失败后明细滞留在 `running`。
  - **逐条循环型 Action（3 个）**：
    - 逐条调用 `StartTaskDetails(..., []string{detailID})`：
      - `cancel` 或 `success` → `continue` 直接跳过，不调用云 API、不触发外层写回、不覆盖已终态明细；
      - `init` 或 `running` → 允许继续执行（`init` 置 `running`，`running` 直接执行），结束后照常写回 `success`/`failed`；
      - 其他状态（含 `failed`）或明细查询失败 → 直接返回报错，不覆盖原明细状态；
    - `BatchTaskTCloudCreateListenerAction` 在 `!opt.AbortOnFailed`（允许部分失败继续）模式下，循环前先批量调用 `CheckTaskDetailRunnable` 构建 `runnableSet`：遇到 `cancel` 或全 `success` 整批跳过，全终态含 `failed` 返回报错，混合批次则跳过已终态（`success`/`failed`）明细并继续执行剩余 `init`/`running` 明细；在 `opt.AbortOnFailed == true` 且创建失败时修复返回 `createErr`（而非 `nil`）。

### 本期不包含
- **不改动 `data-service` 与数据层**：不修改 `pkg/api/data-service/task`、`cmd/data-service`、`pkg/dal/table`、`pkg/dal/dao`（不新增 `ClearReason`，不修改 `DetailTable.Reason` 类型，无跨服务部署顺序要求）。
- **不放行 `failed` 态自动重试重入**：本次专注解决服务重启卡 `running` 问题，已处于 `failed` 的明细不会被重跑（全终态含 `failed` 或单条遇到 `failed` 仍返回 `errf.InvalidParameter`，混合批次仅跳过已 `failed` 明细执行剩余 `init`/`running` 明细）。
- **不引入通用的批次载荷按索引切片框架与无关重构**：不引入 `TaskDetailClassifyResult` 4 切片与通用的按索引切入参设计（仅针对非幂等的 `ModifyTargetPortAction` 重入场景按本地 DB 端口过滤待改端口 RS，及在 `BatchTaskTCloudCreateL7RuleAction.checkExistsRule` 中跳过已终态明细）；不重构 `target_group_rs.go` 的 `defer`/命名返回值，不重排 `batch_task_tcloud_create_l7rule.go` 前置检查顺序。
- **不改动外围系统与存量数据**：不修改 `cloud-server`、`pkg/async`（含 `watch_dog.go`）、前端 UI、数据库表结构，不处理线上历史存量卡死单据。

## Capabilities

### New Capabilities
- `clb-task-action-reentry`: `task-server` 中 12 类 CLB 异步任务（13 个 Action）在服务重启后的 `running` 状态放行重入与 `success`/`cancel` 终态跳过保护。

### Modified Capabilities
<!-- 无既有 openspec/specs/ 能力的需求变更 -->

## Impact

- **受影响代码（仅 `cmd/task-server`）**：
  - `cmd/task-server/logics/flow/batch_task_common.go`（轻量状态校验 helper 与空切片防卫）
  - `cmd/task-server/logics/action/load-balancer/` 下 9 个文件共 13 个 Action 实现（`batch_task_tcloud_bind_targets.go`、`batch_task_tcloud_delete_listener.go`、`batch_task_sync_lb.go`、`target_group_rs.go`、`bind_targets.go`、`batch_task_tcloud_create_l7rule.go`、`batch_task_tcloud_unbind_targets.go`、`batch_task_tcloud_modify_rs_weight.go`、`batch_task_tcloud_create_listener.go`）
- **兼容性与发布**：无 **BREAKING** 变更，不涉及数据库变更或 `data-service`/`cloud-server` 改动，只需单独发布 `task-server`。
