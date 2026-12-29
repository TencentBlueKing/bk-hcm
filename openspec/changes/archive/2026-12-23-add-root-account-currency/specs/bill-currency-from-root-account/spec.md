## ADDED Requirements

### Requirement: 账单汇总页币种展示以一级账号币种为准

账单汇总页「一级账号」维度的币种列 SHALL 取一级账号的 `currency` 字段，与账单拉取任务状态及 `bill_summary_root.currency` 的结果币种无关。展示 SHALL 在账单拉取完成前即显示正确币种，不再出现「核算中」阶段以站点推导值或硬编码 `USD` 兜底显示的情形。

#### Scenario: 账单拉取完成前展示录入币种
- **GIVEN** 某一级账号录入币种为 `CNY`，其账单拉取任务尚未完成、尚无 `bill_summary_root` 记录
- **WHEN** 用户查看账单汇总页「一级账号」维度
- **THEN** 币种列 SHALL 显示 `CNY`，不显示为 `USD` 或兜底默认币种

#### Scenario: 中国站账号录入美元时展示美元
- **GIVEN** 某一级账号 `site` 为中国站且录入币种为 `USD`
- **WHEN** 用户查看账单汇总页「一级账号」维度
- **THEN** 币种列 SHALL 显示 `USD`，不按站点显示 `CNY`

#### Scenario: 修改币种后展示立即切换
- **GIVEN** 某一级账号币种由 `USD` 修改为 `CNY`
- **WHEN** 用户刷新账单汇总页
- **THEN** 币种列 SHALL 显示新币种 `CNY`

### Requirement: 调账创建校验基准为一级账号币种

`CreateBillAdjustmentItem` SHALL 读取所属一级账号的 `currency` 作为调账币种校验与落库基准，MUST NOT 再经 `buildSummaryRootListReq` 查询 `currency != ""` 的最新 `bill_summary_root` 记录作为比对基准，也 MUST NOT 因无汇总记录而报 `summary root not found`。当调账币种与一级账号币种不一致时应返回错误，沿用 `CurrencyCode.Equal()` 的 `RMB = CNY` 等价规则。

#### Scenario: 账单尚未汇总时仍可创建调账
- **GIVEN** 某一级账号录入币种为 `CNY`，尚无任何 `bill_summary_root` 记录
- **WHEN** 创建币种为 `CNY` 的调账项
- **THEN** 校验通过并落库币种 `CNY`，不报 `summary root not found`

#### Scenario: 调账币种与一级账号币种不一致被拒
- **GIVEN** 某一级账号录入币种为 `USD`
- **WHEN** 创建币种为 `CNY` 的调账项
- **THEN** 系统 SHALL 返回币种不一致错误，含期望币种 `USD` 与实际币种 `CNY`

#### Scenario: 调账提交 RMB 与 CNY 等价通过
- **GIVEN** 某一级账号录入币种为 `CNY`
- **WHEN** 创建币种为 `RMB` 的调账项
- **THEN** 依据 `CurrencyCode.Equal()` 视为一致，校验通过

### Requirement: 预付费同步与月汇总调账校验基准为一级账号币种

预付费同步 `ValidatePrepaidCurrency` 与月汇总调账校验 `getAdjustmentSummary` SHALL 以所属一级账号的 `currency` 为比对基准，沿用 `CurrencyCode.Equal()` 的 `RMB = CNY` 等价规则，不再依赖汇总记录币种。币种修改后新增校验 SHALL 以新币种为准；历史账单与已确认调账记录 SHALL NOT 回溯重算币种。

#### Scenario: 预付费订单币种与一级账号币种一致时通过
- **GIVEN** 预付费订单所属一级账号币种为 `USD`，订单 `currency` 为 `USD`
- **WHEN** 执行 `ValidatePrepaidCurrency`
- **THEN** 校验通过

#### Scenario: 预付费订单币种与一级账号币种不一致时被拒
- **GIVEN** 预付费订单所属一级账号币种为 `USD`，订单 `currency` 为 `CNY`
- **WHEN** 执行 `ValidatePrepaidCurrency`
- **THEN** 系统 SHALL 返回 `errf.InvalidParameter`，指明 `currency` 与一级账号币种不一致

#### Scenario: 月汇总调账校验以一级账号币种比对
- **GIVEN** 调账所属一级账号币种为 `CNY`，调账币种为 `USD`
- **WHEN** `getAdjustmentSummary` 执行调账币种校验
- **THEN** 系统 SHALL 返回币种不一致错误

#### Scenario: 币种修改后新增校验按新币种执行且不回溯历史
- **GIVEN** 某一级账号币种由 `USD` 改为 `CNY`，存在历史账单与已确认调账记录币种为 `USD`
- **WHEN** 创建新的调账或预付费订单
- **THEN** 新增校验 SHALL 以 `CNY` 为基准
- **AND** 历史账单与已确认调账记录的币种 SHALL 保持 `USD`，不回溯重算
