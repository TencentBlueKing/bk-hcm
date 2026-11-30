### 描述

- 该接口提供版本：v9.9.9+。
- 该接口所需权限：业务访问。
- 该接口功能描述：按 ID 删除 IaC 插件实例。

### URL

DELETE /api/v1/cloud/bizs/{bk_biz_id}/iac_plugins/instance/{id}

### 输入参数

| 参数名称      | 参数类型   | 必选 | 描述             |
|-----------|--------|----|----------------|
| bk_biz_id | int64  | 是  | 业务 ID，URL 路径参数 |
| id        | string | 是  | 实例 ID，URL 路径参数 |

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
