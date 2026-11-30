/*
 * TencentBlueKing is pleased to support the open source community by making
 * 蓝鲸智云 - 混合云管理平台 (BlueKing - Hybrid Cloud Management System) available.
 * Copyright (C) 2022 THL A29 Limited,
 * a Tencent company. All rights reserved.
 * Licensed under the MIT License (the "License");
 * you may not use this file except in compliance with the License.
 * You may obtain a copy of the License at http://opensource.org/licenses/MIT
 * Unless required by applicable law or agreed to in writing,
 * software distributed under the License is distributed on
 * an "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND,
 * either express or implied. See the License for the
 * specific language governing permissions and limitations under the License.
 *
 * We undertake not to change the open source license (MIT license) applicable
 *
 * to the current version of the project delivered to anyone in the future.
 */

package constant

const (
	// IaCPluginMessageMaxLen 是 iac_plugin.message 的列宽，对应建表的 varchar(255)。
	// 后续截断写入 message 的失败原因时使用。
	IaCPluginMessageMaxLen = 255
	// IaCPluginSwitchLockLeaseSeconds 是 cloud-server 启停插件时的 etcd 锁租约时长（秒）。
	IaCPluginSwitchLockLeaseSeconds int64 = 60
	// IacPluginInstancePropertiesField 是插件实例合并后的配置字段名。
	IacPluginInstancePropertiesField = "properties"
	// IacPluginInstanceSecretAttrsField 是插件实例敏感属性列名。
	IacPluginInstanceSecretAttrsField = "secret_attrs"
)
