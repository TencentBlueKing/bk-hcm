# 业务一级视图（容器·待拆解）

> status: drafted · kind: module
> globs: `src/views/business/**`

一级视图 /business/:bizId 容器，待拆解。

## 职责

`src/views/business/load-balancer/components/lb-spec-type-dialog/index.tsx` 为购买表单提供规格选择弹框，按库存筛选规格并补充本地性能参数。规格确认和参数缺失见 [购买带宽](load-balancer/purchase-bandwidth.md)。

（待补充：本模块的核心职责、边界、关键文件与对外接口。）

## 关键流程 / 注意事项

（待补充：由 workflow 在首次改动本模块时深化。）

## 明细目录

<!-- bkdevbuddy:toc:start -->
<!-- bkdevbuddy:toc:end -->

（上方标记块由 `bkdevbuddy docs deepen` 按 `modules/<id>/` 目录自动生成，**请勿手工编辑**；拆出 topic 后 deepen 一次即出现链接。）

## 明细约定

优先在本文件用章节深化。**本轮只碰模块的一块、且本文件已有实质章节**时，优先拆 `modules/<id>/<topic>.md`（并行改同一模块时能少撞正文）；某块稳定超 80–120 行是兜底阈值。topic 文件首行写 `# 标题`、紧随一行摘要（TOC 据此渲染）。拆出后勿复制正文。

## 证书识别字段

`src/views/business/cert-manager/index.tsx` 的列表、搜索、删除确认和单条分配弹窗以 `cloud_id` 作为「证书ID」识别字段，名称仅作辅助；删除/分配请求仍提交内部 `id`，二者不能混用。
