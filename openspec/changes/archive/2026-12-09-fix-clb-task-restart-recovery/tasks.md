> **编码约束（全部代码任务通用）**：Go 单函数长度 ≤ 80 行；值与指针转换导入 `cvt "hcm/pkg/tools/converter"` 并使用 `cvt.PtrToVal` / `cvt.ValToPtr`；非必要不使用 `else`（优先提前 `return`/`continue`）；map 操作优先使用 `hcm/pkg/tools/maps`。

## 1. 公共状态校验 Helper（`cmd/task-server`）

- [x] 1.1 在 `cmd/task-server/logics/flow/batch_task_common.go` 中新增 `TaskDetailCheckResult`（含 `InitIDs`、`RunnableIDs`、`Skip`、`SkipReason`）、`CheckTaskDetailRunnable` 与 `StartTaskDetails`（返回 `(*TaskDetailCheckResult, error)`，供批次型和逐条循环型 Action 复用）：遇到 `cancel` 整批跳过；存在 `init`/`running` 时放行并返回 `InitIDs`（避免对已 `running` 明细重复写库）及 `RunnableIDs`（排除同批已终态的 `success`/`failed` 明细）；全批已终态时若含 `failed` 返回 `errf.InvalidParameter`、全 `success` 返回 `Skip=true`；未知状态立即返回 `errf.InvalidParameter`；在 `BatchUpdateTaskDetailState` 入口补充空 `ids` 提前返回防卫。

## 2. 批次型 CLB Action 状态放行改造（10 个 Action，6 个文件）

- [x] 2.1 更新 `cmd/task-server/logics/action/load-balancer/batch_task_tcloud_bind_targets.go`（`BatchTaskBindTargetAction`）：接入 `actionflow.StartTaskDetails`，跳过时返回 `checkRes.SkipReason`，`defer` 终态写回仅针对 `checkRes.RunnableIDs`。
- [x] 2.2 更新 `cmd/task-server/logics/action/load-balancer/batch_task_tcloud_delete_listener.go`（`BatchTaskDeleteListenerAction`）：接入 `actionflow.CheckTaskDetailRunnable`（仅对 `checkRes.InitIDs` 置 `running`）；当监听器列表查询为空（`len(lblList) == 0`）时将 `checkRes.RunnableIDs` 写回 `success` 终态（写回失败返回错误），避免重启前已删除但未写回导致明细卡在 `running`；`defer` 终态写回同样仅针对 `checkRes.RunnableIDs`。
- [x] 2.3 更新 `cmd/task-server/logics/action/load-balancer/batch_task_sync_lb.go`（`BatchTaskSyncLbDeleteAction`、`BatchTaskSyncLbUpsertAction`）：在 `prepareSyncLbTaskDetails` 中接入 `actionflow.StartTaskDetails` 并返回 `(*actionflow.TaskDetailCheckResult, error)`，`finishSyncLbTaskDetails` 终态写回仅针对 `checkRes.RunnableIDs`。
- [x] 2.4 更新 `cmd/task-server/logics/action/load-balancer/target_group_rs.go`（`AddTargetToGroupAction`、`RemoveTargetAction`、`ModifyTargetPortAction`、`ModifyTargetWeightAction`）与 `cmd/task-server/logics/action/load-balancer/bind_targets.go`（`ListenerRuleAddTargetAction`）：删除旧的包内 `validateDetailListStatus`，5 个 Action 统一调用 `actionflow.StartTaskDetails` 且 `defer` 仅写回 `checkRes.RunnableIDs`；`ModifyTargetPortAction` 新增重入判断（`len(checkRes.InitIDs) < len(checkRes.RunnableIDs)`）与 `filterPendingModifyPortTargets` 过滤已完成改端口的 RS；`ListenerRuleAddTargetAction` 将 `defer` 提前至 `GetResBasicInfo` 之前（避免查询 LB 失败后卡在 `running`）并修复 `updateErr` 变量遮蔽。
- [x] 2.5 更新 `cmd/task-server/logics/action/load-balancer/batch_task_tcloud_create_l7rule.go`（`BatchTaskTCloudCreateL7RuleAction`）：接入 `actionflow.CheckTaskDetailRunnable`，向 `checkExistsRule` 传入 `checkRes.RunnableIDs` 跳过已终态明细避免覆写原状态与原因，并将 `checkRes.InitIDs` 传入 `createNonExists` 仅对 `nonExists` 中处于 `init` 的明细置 `running`。

## 3. 逐条循环型 CLB Action 重入与跳过保护（3 个 Action，3 个文件）

- [x] 3.1 更新 `cmd/task-server/logics/action/load-balancer/batch_task_tcloud_unbind_targets.go`（`BatchTaskUnBindTargetAction`）：在 `Run` 循环内逐条调用 `actionflow.StartTaskDetails(..., []string{detailID})`，`cancel`/`success` 直接 `continue` 跳过且不触发外层 `BatchUpdateTaskDetailResultState` 写回；`init`/`running` 允许继续执行（`init` 置 `running`，`running` 直接执行）并照常写回终态；查询失败或 `failed`/非法状态直接返回报错。
- [x] 3.2 更新 `cmd/task-server/logics/action/load-balancer/batch_task_tcloud_modify_rs_weight.go`（`BatchTaskModifyRsWeightAction`）：采用与 3.1 一致的逐条状态放行、终态跳过不覆写与非法状态拦截逻辑。
- [x] 3.3 更新 `cmd/task-server/logics/action/load-balancer/batch_task_tcloud_create_listener.go`（`BatchTaskTCloudCreateListenerAction`）：在 `!opt.AbortOnFailed` 模式下循环前先通过 `CheckTaskDetailRunnable` 构建 `runnableSet`（遇到 `cancel`/全 `success` 整批跳过，全终态含 `failed` 报错，混合批次跳过已终态 `success`/`failed` 明细继续执行剩余 `init`/`running` 明细）；循环内逐条调用 `StartTaskDetails` 放行并保护终态；`createSingleListener` 移除 `detailId` 参数并保留原有 `checkListenerExists` 幂等判断；修复 `AbortOnFailed` 分支失败时返回 `createErr`（而非 `nil`）。

## 4. 本地编译与规范检查

- [x] 4.1 运行 `go build ./cmd/task-server/...` 确认编译通过，并检查编码规范（函数 ≤ 80 行、无不必要 `else`、未改动 `data-service`/`pkg/dal`/`pkg/api` 等目录）。

## 5. 测试环境重启恢复验证（需人工 / 真实环境参与）

- [ ] 5.1 `[人工/真实环境验证]` 单独部署 `task-server` 至测试环境，发起批次型（如批量绑定 RS）与逐条循环型（如批量解绑 RS / 创建监听器）CLB 异步任务，在 `task_detail` 进入 `running` 状态后强制重启 `task-server`，验证 WatchDog 重派后不再报 `status(running) is not init`，最终全部收敛为明确终态且同批已 `success`/`cancel` 明细不被覆写。
