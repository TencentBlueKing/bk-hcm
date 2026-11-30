### 描述

- 该接口提供版本：v9.9.9+。
- 该接口所需权限：业务访问。
- 该接口功能描述：创建 IaC 插件实例。

### URL

POST /api/v1/cloud/bizs/{bk_biz_id}/iac_plugins/instance/create

### 输入参数

| 参数名称       | 参数类型   | 必选 | 描述                         |
|------------|--------|----|----------------------------|
| bk_biz_id  | int64  | 是  | 业务 ID，URL 路径参数             |
| plugin_name | string | 是  | 插件名称，最长 128                 |
| name       | string | 是  | 实例名称，最长 128                 |
| properties | object | 否  | 实例配置，按当前启用版本的 Schema 校验     |
| extension  | object | 否  | 扩展字段                       |
| memo       | string | 否  | 备注，最长 255                   |

### 调用示例

```json
{
  "plugin_name": "tencentcloud",
  "name": "prod-gz",
  "properties": {
    "region": "ap-guangzhou"
  },
  "memo": "广州生产实例"
}
```

### 响应示例

```json
{
  "code": 0,
  "message": "",
  "data": {
    "id": "00000001"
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

| 参数名称 | 参数类型   | 描述   |
|------|--------|------|
| id   | string | 实例 ID |
