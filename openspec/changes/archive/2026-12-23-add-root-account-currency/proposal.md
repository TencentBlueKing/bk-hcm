## Why

一级账号当前没有币种属性，账单汇总页展示的「币种」以及调账、预付费等校验使用的币种，都来自账单拉取/汇总任务产出的 `bill_summary_root.currency`。该值在账单拉取完成前是兜底默认币种（国际站经 `BaseRootAccount.DefaultCurrency()` 推导为 `USD`，汇总任务初值也硬编码为 `USD`），拉取完成后才被云厂商账单的实际币种覆盖。由此产生两个问题：

1. 账单拉取完成前币种错误——即使账号实际为人民币结算，页面在「核算中」阶段仍显示「美元」（原需求描述图 1 中所有账号均如此），直接影响成本口径与对账准确性。
2. 调账等校验依赖一条随拉取进度变化的动态汇总记录（`CreateBillAdjustmentItem` 通过 `buildSummaryRootListReq` 取该一级账号 `currency != ""` 的最新 `bill_summary_root`），当账单尚未汇总或币种尚未确定时无稳定基准可用。

根因是币种寄生在账单结果上，而非账号自身的固定属性。本变更在 `root_account` 上新增录入即生效的币种字段，并让展示与校验统一以该字段为准，从源头消除「先错后对」和动态依赖。

## What Changes

### 本期包含

- `root_account` 表与 `BaseRootAccount` 核心模型新增 `currency` 字段（枚举 `USD`/`CNY`，复用 `enumor.CurrencyCode`），一级账号录入接口必填、修改接口允许修改，列表/详情接口返回该字段；内外部版共用实现，均生效。
- **币种与站点解耦**：录入值即权威币种，中国站可选 `USD`、国际站可选 `CNY`，不做站点联动或强制改写；`BaseRootAccount.DefaultCurrency()` 不再作为币种生成来源，也不作为缺失兜底。
- **存量初始化**：上线前一次性提供各存量一级账号的明确币种数据完成初始化，不做任何按站点默认映射回填；币种缺失时告警并**上线前 100% 补齐后方可上线**（Q-001），不静默填充默认币种。
- **账单汇总页展示**：「一级账号」维度币种列改为取一级账号 `currency` 字段，与账单拉取任务状态及结果币种无关。
- **校验基准统一**：调账创建（`CreateBillAdjustmentItem`）、预付费同步（`ValidatePrepaidCurrency`）、月汇总调账校验（`getAdjustmentSummary`）的币种比对基准由「该一级账号最新账单汇总记录币种」改为「一级账号 `currency` 字段」；沿用 `RMB = CNY` 等价规则。
- **以录入为准与不一致报错**：后台账单拉取、日汇总、月汇总等任务不得自动改写一级账号币种；当账单币种与一级账号录入币种不一致时，报错提示（含期望币种与实际币种）并**阻断该账号后续账单汇总任务**（Q-002），交由人工核对，不自动覆盖；待人工处理、币种一致后恢复。
- 币种修改后，账单汇总展示与新增校验以新币种为准；历史账单与已确认调账记录的币种不回溯重算。

### 本期不包含

- 账单明细、各级账单汇总计算、账单导出、OBS 财务侧推送等非校验类场景的币种来源与换算逻辑（保持现状）。
- 「美元转人民币」勾选换算、汇率同步（Jarvis）逻辑调整。
- 币种枚举扩展（如 EUR、日元等新增币种）。
- 任何按站点默认映射的币种回填规则（含站点推导值作为缺失兜底）。
- 历史账单与已确认调账记录的币种回溯重算。
- 前端改动（归需求 1069995598141050939 的前端部分：录入/编辑币种下拉、列表币种列、调账弹窗币种自动带出只读）。

## Capabilities

### New Capabilities

- `root-account-currency`: 一级账号币种属性的数据模型（`root_account.currency`）、录入必填与允许修改、列表/详情返回、与站点解耦、存量上线前一次性数据初始化、后台不改写与不一致报错。
- `bill-currency-from-root-account`: 账单汇总页币种展示与调账创建、预付费同步、月汇总调账校验统一以一级账号币种为基准，及 `RMB = CNY` 等价规则的沿用。

### Modified Capabilities

- `prepaid-sync-contract`: `R-015 硬校验分档` 中「`currency` 与该二级账号所属 summary root 的 `currency` 一致」的比对基准，改为与所属一级账号的 `currency` 字段一致。

## Impact

**受影响的层级（跨 Access / Service / Resource 三层 + 基础设施）**：

- **Access Layer / account-server**：`root_accounts` 的 add / update / get / list 四个接口；`bills/adjustment_items/create` 与 `bills/prepaid_items/sync` 的币种校验逻辑。
- **Service Layer / account-server**：`BillManager.syncTenantMainControllers` 及 `MainAccountControllerOption.DefaultCurrency` 的传递链、`ValidatePrepaidCurrency`、`CreateBillAdjustmentItem` 的币种基准查询。
- **Service Layer / task-server**：`dailysummary`、`rootsummary`、`mainsummary`（含 `getAdjustmentSummary`）、`monthtask` 及 `monthtask` 下各减免/抵扣/对外账单明细生成处对币种的处理；后台任务不一致报错。
- **Resource Layer / data-service**：`root_account` 的 CRUD 协议与 DAO，随新列同步扩展。
- **Infrastructure / MySQL**：`root_account` 表 DDL 新增 `currency` 列；存量币种一次性初始化数据（不写自动映射）。
- **跨层公共包**：`pkg/api/core/account-set/root_account.go`（`BaseRootAccount` 与 `DefaultCurrency()`）、`pkg/dal/table/account-set/root_account.go`、`pkg/api/account-server/account-set/root_account.go`、`pkg/criteria/enumor/bill.go`（复用现有 `CurrencyCode`）。

**外部系统**：无新增外部系统集成。汇率来源（Jarvis）与 OBS 推送逻辑保持现状。

**兼容性与发布**：新增可空列为向后兼容扩展；存量初始化须在新版本服务上线前完成。内部版与外部版共用实现一次生效。
