### 描述

- 该接口提供版本：v9.9.9+。
- 该接口所需权限：业务访问。
- 该接口功能描述：查询 IaC 插件实例列表。

### URL

POST /api/v1/cloud/bizs/{bk_biz_id}/iac_plugins/instance/list

### 输入参数

| 参数名称      | 参数类型   | 必选 | 描述             |
|-----------|--------|----|----------------|
| bk_biz_id | int64  | 是  | 业务 ID，URL 路径参数 |
| filter    | object | 是  | 查询过滤条件         |
| page      | object | 是  | 分页设置           |

#### filter

| 参数名称  | 参数类型        | 必选 | 描述                                                              |
|-------|-------------|----|-----------------------------------------------------------------|
| op    | enum string | 是  | 操作符（枚举值：and、or）。如果是 and，则表示多个 rule 之间是且的关系；如果是 or，则表示多个 rule 之间是或的关系。 |
| rules | array       | 是  | 过滤规则。rules 为空数组时表示查询全部数据。                                        |

#### rules[n]

| 参数名称  | 参数类型        | 必选 | 描述                                          |
|-------|-------------|----|---------------------------------------------|
| field | string      | 是  | 查询字段，见下方查询参数介绍                              |
| op    | enum string | 是  | 操作符（枚举值：eq、neq、gt、gte、lt、lte、in、nin、cs、cis） |
| value | 可变类型        | 是  | 查询条件的值                                      |

#### page

| 参数名称  | 参数类型   | 必选 | 描述                                                                                                      |
|-------|--------|----|---------------------------------------------------------------------------------------------------------|
| count | bool   | 是  | 是否返回总记录条数。为 true 时只返回 count，details 为空，start 和 limit 需为 0。为 false 时按 start 和 limit 返回 details，count 为 0 |
| start | uint32 | 否  | 记录开始位置，起始值为 0                                                                                            |
| limit | uint32 | 否  | 每页限制条数，最大 500，不能为 0                                                                                      |
| sort  | string | 否  | 排序字段                                                                                                    |
| order | string | 否  | 排序顺序（枚举值：ASC、DESC）                                                                                      |

#### 查询参数介绍

| 参数名称        | 参数类型   | 描述                            |
|-------------|--------|-------------------------------|
| id          | string | 实例 ID                         |
| plugin_name | string | 插件名称                          |
| name        | string | 实例名称                          |
| memo        | string | 备注                            |
| creator     | string | 创建者                           |
| reviser     | string | 更新者                           |
| created_at  | string | 创建时间，标准格式：2006-01-02T15:04:05Z |
| updated_at  | string | 更新时间，标准格式：2006-01-02T15:04:05Z |
| attrs       | object | 非敏感属性，按明文匹配。可过滤整列，也可过滤 attrs.<字段名> |

filter 不支持 properties、secret_attrs 及其子路径作为查询条件。

### 调用示例

```json
{
  "filter": {
    "op": "and",
    "rules": [
      {
        "field": "plugin_name",
        "op": "eq",
        "value": "tencentcloud"
      }
    ]
  },
  "page": {
    "count": false,
    "start": 0,
    "limit": 20
  }
}
```

注意：该接口为脱敏接口，properties 部分字段为加密后的密文。

### 响应示例

```json
{
  "code": 0,
  "message": "",
  "data": {
    "count": 0,
    "details": [
      {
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
    ]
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

| 参数名称    | 参数类型   | 描述        |
|---------|--------|-----------|
| count   | uint64 | 匹配到的总记录条数 |
| details | array  | 查询返回的数据   |

#### data.details[n]

| 参数名称        | 参数类型   | 描述                            |
|-------------|--------|-------------------------------|
| id          | string | 实例 ID                         |
| plugin_name | string | 插件名称                          |
| name        | string | 实例名称                          |
| properties  | object | 实例配置，部分字段为加密后的密文              |
| extension   | object | 扩展字段                          |
| memo        | string | 备注                            |
| creator     | string | 创建者                           |
| reviser     | string | 更新者                           |
| created_at  | string | 创建时间，标准格式：2006-01-02T15:04:05Z |
| updated_at  | string | 更新时间，标准格式：2006-01-02T15:04:05Z |
