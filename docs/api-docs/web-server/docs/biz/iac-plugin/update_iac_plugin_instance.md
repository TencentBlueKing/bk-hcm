### 描述

- 该接口提供版本：v9.9.9+。
- 该接口所需权限：业务访问。
- 该接口功能描述：更新 IaC 插件实例。

### URL

PATCH /api/v1/cloud/bizs/{bk_biz_id}/iac_plugins/instance/{id}

### 输入参数

| 参数名称       | 参数类型   | 必选 | 描述                                      |
|------------|--------|----|-----------------------------------------|
| bk_biz_id  | int64  | 是  | 业务 ID，URL 路径参数                          |
| id         | string | 是  | 实例 ID，URL 路径参数                          |
| name       | string | 否  | 实例名称，最长 128。name、properties、extension、memo 至少传一个 |
| properties | object | 否  | 实例配置。传入后按全量覆盖更新                        |
| extension  | object | 否  | 扩展字段                                    |
| memo       | string | 否  | 备注，最长 255                                |

注意：传入 properties 时按当前启用版本的 Schema 全量覆盖配置；不传 properties 时只更新 name、extension、memo 中已传入的字段。

### 调用示例

```json
{
  "name": "prod-gz-new"
}
```

### 响应示例

```json
{
  "code": 0,
  "message": "",
  "data": null
}
```

### 响应参数说明

| 参数名称    | 参数类型   | 描述   |
|---------|--------|------|
| code    | int32  | 状态码  |
| message | string | 请求信息 |
| data    | object | 响应数据 |
