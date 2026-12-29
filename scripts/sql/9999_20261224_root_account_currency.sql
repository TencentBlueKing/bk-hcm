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

/*
 SQLVER=9999,HCMVER=v9.9.9.9

 Notes:
 1. root_account 新增列 currency，作为一级账号的权威币种属性（USD/CNY），未维护时为空串。
 2. 不做按站点默认映射回填；存量币种由上线前一次性提供的逐账号数据初始化，
    覆盖率须达 100% 后方可上线。
*/

START TRANSACTION;

ALTER TABLE `root_account`
    ADD COLUMN `currency` VARCHAR(16) NOT NULL DEFAULT '' COMMENT '币种(USD/CNY)' AFTER `site`;

CREATE OR REPLACE VIEW `hcm_version`(`hcm_ver`, `sql_ver`) AS
SELECT 'v9.9.9.9' AS `hcm_ver`,
       '9999'      AS `sql_ver`;

COMMIT;
