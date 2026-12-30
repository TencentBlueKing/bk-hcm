## 1. 枚举、ObjectRecord 扩展与 Apply 领域类型（`iac-apply-graph`、`iac-apply-flow-dispatch`）

- [x] 1.1 在 `pkg/criteria/enumor` 补充 Apply 异步任务流枚举及校验：`async_flow_name.go` 新增 `FlowIacApply = "iac_apply"` 并加入 `defaultFlowNameMap`；`async_task_name.go` 新增 `ActionIacApplyNode = "iac_apply_node"` 并加入 `ActionName.Validate()`；`task.go` 新增 `TaskIacApply = "iac_apply"`
- [x] 1.2 在 `cmd/iac-server/logics/orchestrator/plan_types.go` 为 `ObjectRecord` 补充可选字段 `DependsOn []string`、`Plugin string`、`PluginInstanceID string`、`TypeName string` 与 `Identity json.RawMessage`；在 `plan_errors.go` 新增 `ErrInvalidParam` 哨兵、脱敏构造函数 `InvalidParamError` 以及格式化环上 `(BlockID, Op)` 的 `ApplyGraphCycleError`（包装 `ErrGraphCycle`）
- [x] 1.3 新增 `cmd/iac-server/logics/orchestrator/apply_types.go`，定义 `ApplyBuildInput`、`ApplyNode`、`ApplyTaskDetailParam`（含 `Validate()`）、`ApplyNodeTaskParam`（含 `Validate()`）与 `ApplyFlowSubmitResult`

## 2. Apply 拆点与四趟扫描建边修剪（`iac-apply-graph`）

- [x] 2.1 新增 `cmd/iac-server/logics/orchestrator/apply_graph.go`，以 Builder 模式（`applyGraphBuilder`）与 `kt *kit.Kit` 脱敏日志实现 F-301 拆点逻辑：全 `NoOp` 返回 `[]ApplyNode{}`；按 `Action` 拆分 `#apply`/`#destroy`/`#forget`；`CreateThenDelete` 派生并正则校验 `d_{run_id}`；历史残留 `Deposed` 沿用原键并从 `State[block_id].Deposed[key]` 加载 `Prior`，非法 `RunID` 或缺失 `PlanNode`/历史 `Deposed` 返回 `ErrInvalidParam`
- [x] 2.2 在 `apply_graph.go` 中计算 `NewDeps`、`OldDeps`、`StateDeps`，实现 **Pass 1**（`U ∈ NewDeps(V)` 正向连 `U#apply → V#apply`）与 **Pass 2**（同实例 `U#destroy → U#apply`、`StateDeps` 销毁 → `V#apply` 且历史 `Deposed` 仅对 `Update` 连边、旧依赖反向清理并豁免 `V=CBD && U=DBC` 的 `V#destroy → U#destroy`、非历史 `V#destroy` → 旧上游 `Update` 的 `U#apply`，自动去重平行边）
- [x] 2.3 在 `apply_graph.go` 中实现 **Pass 3**（收集 CBD / 历史 `Deposed` / 被 `Update` 解绑三类 `initDefer` 种子 → 沿 Pass 2 的 `destroy → destroy` 边向后扩散至 `deferDestroy` 并记录两档优先级 → 翻转本次 CBD 同实例边为 `U#apply → U#destroy` → 一次性拆出跨实例 `d → c` 出边，按两档 + `(d.BlockID, d.DeposedKey, c.BlockID)` 字典序逐条用预分配代次 BFS 检测 `d → ... → c` 可达性并立即回连 `c → d` 或回退 `d → c`）
- [x] 2.4 在 `apply_graph.go` 中实现 **Pass 4**（Kahn 有序入度剥离成环检测，成环返回 `ApplyGraphCycleError`；无环时基于布尔切片实现两跳可达 DFS 传递约简，按确定性拓扑序分配 `"1"`、`"2"`……短序号 `ApplyNode.ID` 并生成升序 `DependOn`，保证 `BuildApplyGraph` 不修改入参）

## 3. Apply 异步任务流提交与 `iac_run` 更新（`iac-apply-flow-dispatch`）

- [x] 3.1 新增 `cmd/iac-server/logics/orchestrator/apply_flow.go`，定义持有 `*dataservice.Client` 与 `*tsclient.Client` 的 `ApplyDispatcher` 及 `NewApplyDispatcher(apiClient *client.ClientSet)`
- [x] 3.2 实现 `ApplyDispatcher.SubmitApplyFlow(kt, runID, bkBizID, nodes)`：落盘 `iac_run.apply_graph`；空图直接将 `iac_run` 更新为 `succeeded`（清空 `apply_graph` 为 `[]`）；非空图依次创建 `task_management`（非 nil 空 `Vendors`/`AccountIDs`）与分批 `task_detail` → 回写 `iac_run.apply_task_management_id` → 提交 `IsInitState=true` 的 `FlowIacApply`（携带 `ApplyNodeTaskParam`）→ 绑定 `task_management.flow_ids` 与 `task_detail` → 更新 `iac_run`（`apply_flow_id` + `apply_running` + 清空 `apply_graph` 为 `[]`）→ CAS 推 Flow 从 `init` 至 `pending`；中途失败取消孤立任务单并标记 `iac_run` 为 `failed`

## 4. 测试与性能基准验证

- [x] 4.1 新增 `cmd/iac-server/logics/orchestrator/apply_graph_test.go`，包含带顶部 ASCII 期望拓扑图的设计文档 §9 七实例五层综合场景测试（验证 9 节点 8 边及 3 条冗余直连边剪除，AC-302），并表驱动覆盖 CBD 拆点与历史 `Deposed` 构建（AC-301）、11 类典型 U/V 组合矩阵（含依赖反转豁免、删中间层改直连、双 Update 无边，AC-304）、清理后继扩散防环与 Kahn 成环拦截（AC-303）、`ErrInvalidParam` 边界与确定性重复调用一致性，以及 1,000 节点 3,000 边 `BenchmarkBuildApplyGraph`（断言耗时 < 35ms，AC-P301）
- [x] 4.2 新增 `cmd/iac-server/logics/orchestrator/apply_flow_test.go`，通过 `httptest.NewServer` + `client.NewClientSet` 验证新增 Apply 枚举 `Validate()`、非空图 9 步顺序与请求体校验、全 `NoOp` 空图直接推进 `iac_run` 至 `succeeded`、以及建流中途失败取消孤立 `task_management` 并标记 `iac_run` 为 `failed`
- [x] 4.3 执行 `go test -v -race ./pkg/criteria/enumor/... ./cmd/iac-server/logics/orchestrator/...` 与 `go test -bench=BenchmarkBuildApplyGraph -count=5 -benchmem ./cmd/iac-server/logics/orchestrator/...`，确认全部单测、竞态检查与 < 35ms 性能指标通过
