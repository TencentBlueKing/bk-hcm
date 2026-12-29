## MODIFIED Requirements

### Requirement: R-015 硬校验分档

系统 SHALL 对每个订单执行硬校验，任一项不通过 MUST 返回 `errf.InvalidParameter` 且错误信息 MUST 指明具体不通过的字段。校验项为：`currency` 枚举合法且与该二级账号所属一级账号的 `currency` 一致（沿用 `CurrencyCode.Equal()` 的 `RMB = CNY` 等价规则，不再以所属 summary root 的 `currency` 为比对基准）；`vendor` 通过 `enumor.Vendor.Validate()`；`gpu_type` 必填；`order_at` 按 `constant.DateTimeLayout` 可解析；`usage_start_at` / `usage_end_at` 为非必填，两者都传入时须可解析且 `usage_start_at` < `usage_end_at`；分摊月份 month ∈ [1,12]；主数据 `cost` > 0；分摊金额不要求为正；`device_num` / `card_num` 为非必填，传入时不得为负；N 条分摊金额合计 = 优惠后总价；分摊明细至少 1 条且不设条数上限。

`usage_start_at` / `usage_end_at` 改为非必填后，系统 MUST NOT 再校验「分摊月份落在使用起止区间内」，账期合法性只由 `bill_month` 的 1-12 取值域与分摊合计等式保证。

#### Scenario: 全部硬校验字段合法时通过

- **GIVEN** 全部硬校验字段取值合法，且 `currency` 与该二级账号所属一级账号的 `currency` 一致
- **WHEN** 调用请求结构体的校验方法
- **THEN** 校验通过，无错误返回

#### Scenario: 硬校验反例逐一被拒并指明字段

- **GIVEN** 分别构造 `currency=JPY`（非法枚举）、`vendor` 非法、`gpu_type` 缺失、`order_at` 缺失、`usage_start_at` ≥ `usage_end_at`、分摊月份 = 13、`cost` = 0、`card_num` = -1、`device_num` = -1
- **WHEN** 逐一执行校验
- **THEN** 每个用例均返回 `errf.InvalidParameter`
- **AND** 错误信息指明具体不通过的字段名

#### Scenario: 使用起止时间缺失时不做区间约束

- **GIVEN** 一个不传 `usage_start_at` / `usage_end_at` 的订单，分摊月份为任意合法月份
- **WHEN** 执行校验
- **THEN** 校验通过，不因缺少使用区间而被拒

#### Scenario: 分摊金额合计等于总价时通过

- **GIVEN** 优惠后总价 = 3000.00，分摊明细为 1000.00 / 1000.00 / 1000.00
- **WHEN** 执行校验
- **THEN** 校验通过

#### Scenario: 单条分摊金额不要求为正

- **GIVEN** 优惠后总价 = 3000.00，分摊明细为 -100.00 / 0 / 3100.00
- **WHEN** 执行校验
- **THEN** 校验通过

#### Scenario: 分摊金额合计不等于总价时被拒

- **GIVEN** 优惠后总价 = 3000.00，分摊明细为 1000.00 / 1000.00 / 999.99
- **WHEN** 执行校验
- **THEN** 返回 `errf.InvalidParameter`
- **AND** 错误信息指明分摊合计（2999.99）与总价（3000.00）不一致

#### Scenario: currency 与二级账号比对函数可被映射后复用

- **GIVEN** 「`currency` 与该二级账号一致」的比对基准依赖云账号映射结果，而映射动作发生在写入域
- **WHEN** 契约域提供该比对能力
- **THEN** 契约域提供一个可复用的比对函数（即 `ValidatePrepaidCurrency`），由写入域在映射完成后调用
- **AND** 比对基准为该二级账号所属一级账号的 `currency` 字段，不再依赖 summary root 的 `currency`
- **AND** 沿用 `CurrencyCode.Equal()` 的 `RMB = CNY` 等价规则

#### Scenario: 订单币种与所属一级账号币种不一致时被拒

- **GIVEN** 订单所属二级账号映射到的一级账号 `currency` 为 `USD`，订单 `currency` 为 `CNY`
- **WHEN** 由写入域在映射完成后调用契约域的币种比对函数
- **THEN** 返回 `errf.InvalidParameter`，错误信息指明 `currency` 与所属一级账号币种不一致

#### Scenario: 尚无账单汇总记录时预付费币种校验仍可完成

- **GIVEN** 订单所属一级账号 `currency` 为 `CNY`，该一级账号尚无任何 `bill_summary_root` 记录
- **WHEN** 执行预付费币种硬校验
- **THEN** 校验以一级账号 `currency` 为基准正常完成，不因缺少汇总记录而失败
