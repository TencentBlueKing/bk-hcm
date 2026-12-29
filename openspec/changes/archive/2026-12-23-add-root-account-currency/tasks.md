## 1. 数据模型与 DDL

- [x] 1.1 新增 SQL 变更文件：`root_account` 表增加可空列 `currency`（与现有币种列一致的 `varchar` 定义），SQLVER/HCMVER 按项目版本化惯例填写（`scripts/sql/9999_20261224_root_account_currency.sql`）
- [x] 1.2 `pkg/dal/table/account-set/root_account.go`：`RootAccountColumnDescriptor` 增加 `currency` 列、`RootAccountTable` 增加 `Currency enumor.CurrencyCode` 字段，`InsertValidate` 增加币种非空与 `Validate()` 校验
- [ ] 1.3 存量一次性初始化：按业务提供的逐账号币种数据执行 UPDATE，不做站点默认映射；执行后核对覆盖率 100%，缺失记录输出告警清单并**上线前补齐**（Q-001，未达 100% 阻断上线）—— 需业务提供存量数据后由运维执行，代码不写默认映射
- [x] 1.4 `pkg/api/core/account-set/root_account.go`：`BaseRootAccount` 增加 `Currency enumor.CurrencyCode` 字段；`DefaultCurrency()` 保留方法签名但不再作为币种生成与兜底来源，注释标明用途变更

## 2. 接口协议与 CRUD（account-server / data-service）

- [x] 2.1 `pkg/api/account-server/account-set/root_account.go`：`RootAccountCommonAddReq` 增加 `Currency`（`required` + `CurrencyCode.Validate()`）；`RootAccountUpdateReq` 增加 `Currency`（`omitempty` + `Validate()`）
- [x] 2.2 `pkg/api/data-service/account-set/root_account.go`：创建、更新、查询协议扩展 `currency` 字段
- [x] 2.3 `cmd/account-server/service/account-set/root-account/`：add / update / get / list 四处 service 逻辑透传 `currency`，更新接口允许修改币种，不校验与 `site` 的一致性
- [x] 2.4 `cmd/data-service/service/account-set/root-account/`：create / update / query / get DAO 扩展 `currency` 落库与返回
- [x] 2.5 接口文档：更新 `add_root_account.md`、`update_root_account.md`、`get_root_account.md`、`list_root_account.md` 的 `currency` 字段契约（不含业务逻辑描述）
- [x] 2.6 单测：录入必填、非法枚举拒绝、中国站选 `USD` / 国际站选 `CNY` 通过、修改币种生效

## 3. 币种基准传递链（account-server → task-server）

- [x] 3.1 `cmd/account-server/logics/bill/manager.go`：读取各一级账号的 `currency` 替代 `rootAccount.DefaultCurrency()` 注入 `MainAccountControllerOption`（字段重命名为 `RootAccountCurrency`）
- [x] 3.2 `mainaccount_controller.go` / `summarydaily_controller.go` / `puller/daily/daily.go`：透传一级账号币种，不再使用 `DefaultCurrency` 作为默认币种
- [x] 3.3 `cmd/task-server/logics/action/bill/dailysummary/dailysummary.go`：以一级账号币种为基准，账单币种与之一致时通过、不一致时报错提示（含期望与实际币种）并**阻断该账号后续账单汇总任务**（Q-002），不改写一级账号币种；人工纠正后恢复
- [x] 3.4 `rootsummary.go` / `mainsummary.go` / `monthtask.go` 及其下各明细生成处：展示（`billsummaryroot/list.go`）与校验基准以一级账号币种为准，汇总记录币种生成逻辑保留以维持历史行为
- [x] 3.5 单测：币种一致通过、不一致报错、人民币别名 `RMB = CNY` 不误报

## 4. 校验基准统一（account-server / task-server）

- [x] 4.1 `cmd/account-server/service/bill/billadjustment/bill_adjustment.go`：`CreateBillAdjustmentItem` 改为读取一级账号 `currency` 作为校验与落库基准，移除 `buildSummaryRootListReq` 对最新 `bill_summary_root` 的依赖；不再因无汇总记录报 `summary root not found`
- [x] 4.2 `pkg/api/account-server/bill/prepaiditem.go` 的 `ValidatePrepaidCurrency` 与 `cmd/account-server/service/bill/billprepaid/mapping.go`、`sync.go`：比对基准改为所属一级账号 `currency`，沿用 `Equal()`；`prepaid-sync-contract` 的 R-015 口径已在提案 delta spec 更新
- [x] 4.3 `cmd/task-server/logics/action/bill/mainsummary/mainsummary.go` 的 `getAdjustmentSummary`：调账币种校验基准改为一级账号币种
- [x] 4.4 单测：调账创建/预付费/月汇总三类校验的正例（含 `RMB = CNY`）与反例（币种不匹配报错含期望与实际币种）

## 5. 验证与收尾

- [x] 5.1 `go build ./pkg/... ./cmd/...` 与改动包 `go test` 通过
- [ ] 5.2 端到端抽查：账单拉取完成前汇总页币种正确、三类校验正反例、币种修改生效、账单币种不一致报错 —— 需部署环境验证
- [x] 5.3 验证已确认口径：Q-001 存量币种上线前 100% 补齐（缺失告警并阻断上线）、Q-002 账单币种不一致报错并阻断该账号后续账单汇总任务
