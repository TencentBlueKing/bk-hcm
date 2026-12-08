## Context

当前负载均衡（CLB）12 类异步任务（共 13 个 Action，位于 `cmd/task-server/logics/action/load-balancer/` 下 9 个文件）在执行前会查询对应的 `task_detail` 记录并校验状态。现有实现存在两处直接导致服务重启恢复失败的问题：
1. **重启残留 `running` 被拦截**：全部 13 个 Action 均仅放行 `detail.State == enumor.TaskDetailInit`。当 `task-server` 在明细已更新为 `running` 后因发布或异常重启，WatchDog 重新派发该 `async_flow_task` 时，Action 直接返回 `status(running) is not init`，且位于终态写回之前，导致 `task_detail` 永久卡在 `running`，顶层 `task_management` 永久停留在“执行中”。
2. **逐条循环型 Action 重跑覆写已终态明细**：`BatchTaskUnBindTargetAction`、`BatchTaskModifyRsWeightAction`、`BatchTaskTCloudCreateListenerAction` 在外层循环调用单条方法后无条件执行 `BatchUpdateTaskDetailResultState`。服务重启重跑时，前序已完成（`success`）的明细会因状态非 `init` 报错并被外层覆写为 `failed`，已被用户取消（`cancel`）的明细也会在返回 `nil, nil` 后被外层覆写为 `success`。

**关键约束**：
- 本次变更收窄为仅修改 `cmd/task-server` 的极简方案，不改动 `data-service` / `pkg/dal` / `pkg/api` / `cloud-server` / `pkg/async`。
- 不重构与重启恢复状态放行无关的既有 Action 结构（如 `target_group_rs.go` 的 `defer`/返回值、`batch_task_tcloud_create_l7rule.go` 的前置检查顺序等）。
- 遵守仓库 Go 编码约定：单函数长度 ≤ 80 行；值与指针转换使用 `cvt "hcm/pkg/tools/converter"`；非必要不使用 `else`；map 操作优先使用 `hcm/pkg/tools/maps`。

## Goals / Non-Goals

**Goals:**
- 为全部 12 类 CLB 异步任务（13 个 Action）统一放行 `init` 和 `running` 状态，解决 `task-server` 重启后任务永久卡在 `running` 的主要矛盾。
- 保障已达终态（`success`、`cancel`、`failed`）的明细在重跑时不被覆写状态或原因；避免非幂等场景（如 `ModifyTargetPortAction`）重入时重复调用云 API 报错。
- 保持对全终态含 `failed` 批次、单条 `failed` 明细及其他未知状态的拦截（返回 `errf.InvalidParameter`）。

**Non-Goals:**
- 不改动 `data-service`、`pkg/dal/table`、`pkg/dal/dao`、`pkg/api/data-service`（不新增 `ClearReason`，不改 `DetailTable.Reason` 类型）。
- 不放行 `failed` 态重入重跑，不解决 `failed` 重试后清空历史 `reason` 问题。
- 不引入通用的批次型 Action 按索引切片载荷框架（仅对非幂等的 `ModifyTargetPortAction` 重入场景按本地 DB 端口过滤已完成改端口的 RS，及在 `BatchTaskTCloudCreateL7RuleAction.checkExistsRule` 中跳过已终态明细）。
- 不做 `target_group_rs.go` `defer`/命名返回值重构、`batch_task_tcloud_create_l7rule.go` 前置检查重排等与重启恢复无关的大改（仅修正 `bind_targets.go` 中 `GetResBasicInfo` 失败会导致明细卡 `running` 的 `defer` 位置，以及 `batch_task_tcloud_create_listener.go` 中 `AbortOnFailed` 返回 `nil` error 的问题）。
- 不改动 `cloud-server`、`pkg/async`（含 `watch_dog.go`）、前端 UI、数据库表结构及线上历史存量卡死单据。

## Decisions

### Decision 1: 状态准入策略（仅放行 `init` 与 `running`，保护同批已终态明细）

对 `task_detail.state` 采用统一准入规则：
- `cancel`：取消粒度为整个 `task_management`，任一明细为 `cancel` 即整批跳过，返回 `Skip=true` 及 `SkipReason`，避免覆盖取消态或误变更云资源。
- `init`：首次执行，纳入 `InitIDs` 与 `RunnableIDs`，放行并更新为 `running`。
- `running`：服务重启中断残留，纳入 `RunnableIDs` 放行继续执行，跳过重复置 `running` 的写库操作。
- `success` / `failed`（已终态）：
  - 若同批内仍存在 `init` 或 `running` 明细（`len(RunnableIDs) > 0`），放行并仅针对 `RunnableIDs` 写回终态，跳过已落盘的 `success`/`failed` 明细以避免覆写原状态与原因；
  - 若同批所有明细均已终态（`len(RunnableIDs) == 0`）：只要存在 `failed`，返回 `errf.Newf(errf.InvalidParameter, ...)` 拦截；全为 `success` 则返回 `Skip=true` 跳过。
- 未知状态（不在 `init`/`running`/`success`/`failed`/`cancel` 内）：立即返回 `errf.Newf(errf.InvalidParameter, ...)` 拦截。

**为何不放行 `failed` 重跑与不改 `data-service`**：本次核心线上痛点是发布/重启导致任务卡死在 `running` 无法收敛（连页面“失败任务重执行”都不可用）；放行 `failed` 重跑会连带引入 `data-service` 清空历史 `reason`、跨服务部署顺序及复杂回归面，投入产出比低，故明确收窄砍掉。

### Decision 2: 极简公共状态校验 Helper（`cmd/task-server/logics/flow/batch_task_common.go`）

在 `actionflow` 包中提供两层轻量状态校验辅助函数与统一返回结构 `TaskDetailCheckResult{InitIDs, RunnableIDs, Skip, SkipReason}`：

- **`CheckTaskDetailRunnable(kt *kit.Kit, ids []string) (*TaskDetailCheckResult, error)`**（纯校验，供延迟置 `running` 的 `BatchTaskDeleteListenerAction`、`BatchTaskTCloudCreateL7RuleAction` 以及 `BatchTaskTCloudCreateListenerAction` 在 `!AbortOnFailed` 下的预检使用）：
  1. 调用 `ListTaskDetail(kt, ids)` 批量查询本批明细；
  2. 遍历检查每条 `detail.State`：
     - `enumor.TaskDetailCancel` → 记录日志并立即返回 `&TaskDetailCheckResult{Skip: true, SkipReason: reason}, nil`；
     - `enumor.TaskDetailInit` → 加入 `InitIDs` 与 `RunnableIDs`；
     - `enumor.TaskDetailRunning` → 加入 `RunnableIDs`（无需重复置 `running`）；
     - `enumor.TaskDetailSuccess` → `continue` 跳过；
     - `enumor.TaskDetailFailed` → 记录首个 `firstFailedID`（不立即报错，待整批遍历完判断是否存在未终态明细）；
     - 其他未知状态 → 立即返回 `errf.Newf(errf.InvalidParameter, ...)` 拦截；
  3. 若 `len(runnableIDs) > 0` → 返回 `&TaskDetailCheckResult{InitIDs: initIDs, RunnableIDs: runnableIDs}, nil`；
  4. 否则（全批均已终态）：若 `firstFailedID != ""` → 返回 `errf.Newf(errf.InvalidParameter, ...)`；否则全为 `success`，记录日志并返回 `&TaskDetailCheckResult{Skip: true, SkipReason: "all task details already succeeded"}, nil`。
- **`StartTaskDetails(kt *kit.Kit, ids []string) (*TaskDetailCheckResult, error)`**（校验并启动，供其余批次型 Action 及全部 3 个逐条循环型 Action 直接复用）：
  - 调用 `CheckTaskDetailRunnable(kt, ids)`，若 `checkRes.Skip` 为 `true` 直接返回 `checkRes, nil`；否则仅对 `checkRes.InitIDs` 调用 `BatchUpdateTaskDetailState(kt, checkRes.InitIDs, enumor.TaskDetailRunning)`，成功返回 `checkRes, nil`。
- 在 `BatchUpdateTaskDetailState` 入口增加 `if len(ids) == 0 { return nil }` 防卫，避免空切片发起无效 RPC。

### Decision 3: 13 个 Action 分两类最小改动

#### 类型 A：批次型 Action（10 个，6 个文件）
统一接入 `CheckTaskDetailRunnable` / `StartTaskDetails`，终态写回均收窄为 `checkRes.RunnableIDs`，不覆写同批已终态明细：

| 文件 | Action | 改动要点 |
|------|--------|---------|
| `batch_task_tcloud_bind_targets.go` | `BatchTaskBindTargetAction` | 用 `actionflow.StartTaskDetails` 替换原 `ListTaskDetail` + 状态循环 + 置 `running`；跳过时 `return checkRes.SkipReason, nil`；`defer` 终态写回仅针对 `checkRes.RunnableIDs`。 |
| `batch_task_tcloud_delete_listener.go` | `BatchTaskDeleteListenerAction` | 校验阶段改用 `actionflow.CheckTaskDetailRunnable`（跳过时 `return checkRes.SkipReason, nil`）；当 `batchListListenerByIDs` 返回空（`len(lblList) == 0`，如重启前监听器已删完但 `defer` 未写回）时，调用 `BatchUpdateTaskDetailResultState` 将 `checkRes.RunnableIDs` 写回 `success` 终态（写回失败返回 error）后再返回，避免明细卡在 `running`；非空时仅对 `checkRes.InitIDs` 置 `running`，`defer` 写回 `checkRes.RunnableIDs`。 |
| `batch_task_sync_lb.go` | `BatchTaskSyncLbDeleteAction`、`BatchTaskSyncLbUpsertAction` | 在 `prepareSyncLbTaskDetails` 中直接调用 `actionflow.StartTaskDetails` 并返回 `(*actionflow.TaskDetailCheckResult, error)`；`defer` 调用 `finishSyncLbTaskDetails` 时传入 `checkRes.RunnableIDs`。 |
| `target_group_rs.go` | `AddTargetToGroupAction`、`RemoveTargetAction`、`ModifyTargetPortAction`、`ModifyTargetWeightAction` | 删除包内旧的 `validateDetailListStatus`，4 个 Action 统一调用 `actionflow.StartTaskDetails` 并在 `defer` 中写回 `checkRes.RunnableIDs`；`ModifyTargetPortAction` 额外通过 `len(checkRes.InitIDs) < len(checkRes.RunnableIDs)` 识别重入，并在每批调用云 API 前通过 `filterPendingModifyPortTargets` 查本地 target 当前端口，过滤已更新为 `NewPort` 的 RS，避免非幂等改端口接口报错。 |
| `bind_targets.go` | `ListenerRuleAddTargetAction` | 接入 `actionflow.StartTaskDetails`；将 `taskDetailState` 与 `defer` 提前到 `GetResBasicInfo` 之前（`GetResBasicInfo` 失败时置 `TaskDetailFailed`，避免明细永久卡在 `running`），`defer` 内改用 `updateErr` 避免遮蔽外层 `err` 且终态写回仅针对 `checkRes.RunnableIDs`。 |
| `batch_task_tcloud_create_l7rule.go` | `BatchTaskTCloudCreateL7RuleAction` | 保持原 `getListenerWithLb` → `CheckTaskDetailRunnable` → `checkExistsRule` → `createNonExists` 顺序不变；向 `checkExistsRule` 传入 `checkRes.RunnableIDs`，跳过已终态明细避免覆写原状态与原因；将 `checkRes.InitIDs` 传入 `createNonExists`，与 `nonExists` 取交集生成 `toRunningIDs`，仅对处于 `init` 且待创建的明细置 `running`。 |

#### 类型 B：逐条循环型 Action（3 个，3 个文件）
涵盖 `batch_task_tcloud_unbind_targets.go`（`BatchTaskUnBindTargetAction`）、`batch_task_tcloud_modify_rs_weight.go`（`BatchTaskModifyRsWeightAction`）、`batch_task_tcloud_create_listener.go`（`BatchTaskTCloudCreateListenerAction`）。

- **改动要点**：
  1. 在 `Run` 的 `for` 循环中逐条调用 `actionflow.StartTaskDetails(..., []string{detailID})`：
     - 查询失败或遇到 `failed`/非法状态 → 直接 `return nil, err`，不触发 `BatchUpdateTaskDetailResultState` 覆盖原明细状态；
     - 返回 `checkRes.Skip == true`（该条为 `cancel` 或 `success`）→ 直接 `continue` 跳过本条，不调用云 API，也不触发外层 `BatchUpdateTaskDetailResultState` 写回；
     - 放行（`init` 已被置为 `running`，`running` 跳过重复写库）→ 继续执行单条云操作逻辑，结束后照常通过 `BatchUpdateTaskDetailResultState` 写回 `success`/`failed`。
  2. `BatchTaskTCloudCreateListenerAction` 额外处理：
     - 当 `!opt.AbortOnFailed` 时，循环前先批量调用 `CheckTaskDetailRunnable(asyncKit, opt.ManagementDetailIDs)`：若 `checkRes.Skip` 直接返回 `checkRes.SkipReason, nil`（取消或全成功）；否则构建 `runnableSet`，循环中跳过不在 `runnableSet` 内的已终态（`success`/`failed`）明细，防止前序已 `failed` 的明细阻塞同批剩余 `init`/`running` 明细恢复；
     - `createSingleListener` 移除 `detailId` 参数与内嵌状态校验，保留原有 `checkListenerExists` 幂等检查逻辑；
     - 修复 `targetState == enumor.TaskDetailFailed && opt.AbortOnFailed` 分支返回 `nil, err`（实际为 `nil`）的 bug，改为 `return nil, createErr`。

## Risks / Trade-offs

- **[Trade-off] 批次型 Action 不引入通用的按索引切片载荷机制**：对于幂等接口（绑定 RS、删监听器、同步 LB、加/删目标组 RS、改权重等），若某批次内出现极罕见的混合态，仍以原批次载荷执行云 API，但终态写回仅覆盖 `checkRes.RunnableIDs` 保护已终态明细；对于存在覆写风险或非幂等的两个特例，`BatchTaskTCloudCreateL7RuleAction` 在 `checkExistsRule` 中按 `RunnableIDs` 跳过已终态明细，`ModifyTargetPortAction` 在重入时查本地 DB 过滤已完成改端口的 RS。
- **[Trade-off] 不放行 `failed` 态重跑**：开启底层 `Retry` 的任务在首次失败写回 `failed` 后仍不会被重跑（全终态含 `failed` 报错拦截，混合批次仅跳过已 `failed` 明细），沿用现有失败处理与页面「失败任务重执行」机制，不引入 `data-service` 改动与跨服务发布风险。
- **[Risk] 逐条循环型 Action 跳过 `success`/`cancel`（及 `!AbortOnFailed` 下已 `failed`）明细后外层不写回**：在 `Run` 循环开头进行状态判定并在跳过时直接 `continue`，确保不进入单条操作也不触发 `BatchUpdateTaskDetailResultState` 覆写，并结合测试环境重启恢复验证确认。

## Migration Plan

1. **无数据库与跨服务依赖**：仅发布 `task-server` 单服务即可，`data-service`、`cloud-server` 与前端均无需变更或重启。
2. **回滚策略**：直接回滚 `task-server` 镜像即可，无任何状态结构或协议兼容性问题。
