### 描述

- 该接口提供版本：v9.9.9+。
- 该接口所需权限：业务访问。
- 该接口功能描述：按 ID 查询 IaC 插件实例。

### URL

GET /api/v1/cloud/bizs/{bk_biz_id}/iac_plugins/instance/{id}

### 输入参数

| 参数名称      | 参数类型   | 必选 | 描述             |
|-----------|--------|----|----------------|
| bk_biz_id | int64  | 是  | 业务 ID，URL 路径参数 |
| id        | string | 是  | 实例 ID，URL 路径参数 |

### 响应示例

注意：该接口为脱敏接口，properties 部分字段为加密后的密文。

```json
{
  "code": 0,
  "message": "",
  "data": {
    "id": "00000001",
    "plugin_name": "tencentcloud",
    "name": "prod-gz",
    "properties": {
      "region": "ap-guangzhou",
      "secret_key": "base64-cipher"
    },
    "extension": {},
    "memo": "广州生产实例",
    "creator": "user",
    "reviser": "user",
    "created_at": "2026-10-20T10:00:00Z",
    "updated_at": "2026-10-20T10:00:00Z"
  }
}
```

### 响应参数说明

| 参数名称    | 参数类型   | 描述   |
|---------|--------|------|
| code    | int32  | 状态码  |
| message | string | 请求信息 |
| data    | object | 响应数据 |

#### data

| 参数名称        | 参数类型   | 描述                                      |
|-------------|--------|-----------------------------------------|
| id          | string | 实例 ID                                   |
| plugin_name | string | 插件名称                                    |
| name        | string | 实例名称                                    |
| properties  | object | 实例配置，部分字段为加密后的密文                        |
| extension   | object | 扩展字段                                    |
| memo        | string | 备注                                      |
| creator     | string | 创建者                                     |
| reviser     | string | 更新者                                     |
| created_at  | string | 创建时间，标准格式：2006-01-02T15:04:05Z           |
| updated_at  | string | 更新时间，标准格式：2006-01-02T15:04:05Z           |
