### 描述

- 该接口提供版本：v1.0.0+。
- 该接口所需权限：业务访问。
- 该接口功能描述：按云厂商查询业务下的云盘列表，返回云盘通用字段、厂商差异化字段 `extension` 以及挂载实例字段。与 `POST /api/v1/cloud/bizs/{bk_biz_id}/disks/list` 相比，本接口会返回 `extension`；Azure 云盘的真实可用区在 `extension.zones` 中。
- 接口会在服务端自动追加 `vendor = 路径参数` 的过滤条件，一次请求只查询指定云厂商的云盘。

### URL

POST /api/v1/cloud/bizs/{bk_biz_id}/vendors/{vendor}/disks/list

#### 路径参数说明

| 参数名称   | 参数类型 | 必选 | 描述 |
|------------|----------|------|------|
| bk_biz_id  | int64    | 是   | 业务 ID |
| vendor     | string   | 是   | 云厂商。枚举值：tcloud、aws、gcp、azure、huawei |

### 请求参数

| 参数名称 | 参数类型   | 必选 | 描述 |
|----------|------------|------|------|
| page     | Page       | 是   | 分页配置 |
| filter   | FilterExp  | 是   | 查询条件。查询该厂商全部云盘时可传 `{"op":"and","rules":[]}`；服务端会再追加 vendor 过滤条件 |

#### Page

| 参数名称 | 参数类型 | 必选 | 描述 |
|----------|----------|------|------|
| count    | bool     | 是   | 是否返回总记录条数。为 true 时只返回 count，不返回 details，此时 start 和 limit 需为 0；为 false 时按 start/limit 返回 details |
| limit    | uint     | 是   | 每页限制条数，最大 500，不能为 0 |
| start    | uint     | 否   | 记录开始位置，起始值为 0 |
| sort     | string   | 否   | 排序字段 |
| order    | string   | 否   | 排序顺序。枚举值：ASC、DESC |

#### FilterExp

| 参数名称 | 参数类型    | 必选 | 描述 |
|----------|-------------|------|------|
| op       | string      | 是   | 操作符。枚举值：and、or |
| rules    | Rule Array  | 是   | 过滤规则。为空数组时表示查询全部数据 |

#### Rule[n]

| 参数名称 | 参数类型 | 必选 | 描述 |
|----------|----------|------|------|
| field    | string   | 是   | 查询字段名称，可用字段参见 `list_disk.md` 的“查询参数介绍” |
| op       | string   | 是   | 操作符。枚举值：eq、neq、gt、gte、lt、lte、in、nin、cs、cis |
| value    | any      | 是   | 查询条件值 |

### 调用示例

#### 请求参数示例

查询业务下 Azure 云盘列表：

```json
{
  "page": {
    "count": false,
    "start": 0,
    "limit": 10
  },
  "filter": {
    "op": "and",
    "rules": []
  }
}
```

#### 返回参数示例

```json
{
  "code": 0,
  "message": "",
  "data": {
    "count": 1,
    "details": [
      {
        "id": "000001uq",
        "vendor": "azure",
        "account_id": "000001ab",
        "name": "disk-azure-001",
        "bk_biz_id": 2,
        "cloud_id": "/subscriptions/xxx/resourceGroups/rg-test/providers/Microsoft.Compute/disks/disk-azure-001",
        "region": "eastasia",
        "zone": "",
        "disk_size": 50,
        "disk_type": "Premium_LRS",
        "status": "ATTACHED",
        "recycle_status": "",
        "is_system_disk": false,
        "memo": null,
        "creator": "admin",
        "reviser": "admin",
        "created_at": "2023-01-16T03:30:41Z",
        "updated_at": "2023-01-16T08:39:28Z",
        "instance_type": "cvm",
        "instance_id": "000001us",
        "extension": {
          "resource_group_name": "rg-test",
          "encrypted": false,
          "os_type": "Linux",
          "sku_name": "Premium_LRS",
          "sku_tier": "Premium",
          "zones": ["1"]
        }
      }
    ]
  }
}
```

### 响应参数说明

| 参数名称 | 参数类型 | 描述 |
|----------|----------|------|
| code     | int      | 状态码 |
| message  | string   | 请求信息 |
| data     | Data     | 响应数据 |

#### Data

| 参数名称 | 参数类型     | 描述 |
|----------|--------------|------|
| count    | int          | 当前规则能匹配到的总记录条数，当 limit > 0 时返回，用于分页 |
| details  | Disk Array   | 查询返回的数据 |

#### Disk[n]

| 参数名称       | 参数类型              | 描述 |
|----------------|-----------------------|------|
| id             | string                | 云盘 ID |
| vendor         | string                | 云厂商 |
| account_id     | string                | 云账号 ID |
| name           | string                | 云盘名 |
| bk_biz_id      | int                   | 分配给的业务 ID |
| cloud_id       | string                | 云盘在云厂商上的 ID |
| region         | string                | 地域 |
| zone           | string                | 通用可用区字段。Azure 云盘该字段为空，可用区请查看 `extension.zones` |
| disk_size      | uint                  | 云盘大小，单位 GB |
| disk_type      | string                | 云盘类型 |
| status         | string                | 云盘状态 |
| recycle_status | string                | 回收状态 |
| is_system_disk | bool                  | 是否系统盘 |
| memo           | string                | 云盘备注 |
| creator        | string                | 创建者 |
| reviser        | string                | 更新者 |
| created_at     | string                | 创建时间，标准格式：2006-01-02T15:04:05Z |
| updated_at     | string                | 更新时间，标准格式：2006-01-02T15:04:05Z |
| instance_type  | string                | 挂载实例类型，当前固定为 cvm；未挂载时为空 |
| instance_id    | string                | 挂载的主机 ID；未挂载时为空 |
| extension      | DiskExtension[vendor] | 各云厂商的差异化字段 |

#### DiskExtension[azure]

| 参数名称            | 参数类型      | 描述 |
|---------------------|---------------|------|
| resource_group_name | string        | 资源组名 |
| encrypted           | boolean       | 是否加密 |
| os_type             | string        | 操作系统类型 |
| sku_name            | string        | SKU 名称 |
| sku_tier            | string        | SKU 层 |
| zones               | string array  | 可用区数组。Azure 云盘的可用区以该字段为准 |

其他云厂商的 `extension` 字段说明参见 `get_disk.md`。
