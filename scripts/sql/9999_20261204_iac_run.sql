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
    SQLVER=9999,HCMVER=v9.9.9

    Notes:
    1. 新增 IaC 编排运行记录表 iac_run
*/

START TRANSACTION;

CREATE TABLE IF NOT EXISTS `iac_run`
(
    `id`                 varchar(64) NOT NULL COMMENT '主键ID（由 id_generator 分配）',
    `bk_biz_id`          bigint      NOT NULL COMMENT '业务ID',
    `repo_id`            varchar(64) NOT NULL COMMENT '所属IaC仓库ID，关联 iac_repository.id',
    `spec_id`            varchar(64) NOT NULL COMMENT '所属Spec版本ID，关联 iac_spec.id',
    `spec_version`       varchar(64) NOT NULL COMMENT '本次编排执行的Spec版本号',
    `mode`               varchar(32) NOT NULL COMMENT '执行模式：plan_only 或 plan_and_apply',
    `phase`              varchar(32) NOT NULL COMMENT '编排阶段：plan_building、plan_running、apply_building、apply_running、succeeded、failed',
    `plan_task_mgmt_id`  varchar(64) NOT NULL DEFAULT '' COMMENT 'Plan阶段异步任务单ID，关联 task_management.id',
    `apply_task_mgmt_id` varchar(64) NOT NULL DEFAULT '' COMMENT 'Apply阶段异步任务单ID，关联 task_management.id',
    `plan_flow_id`       varchar(64) NOT NULL DEFAULT '' COMMENT 'Plan阶段异步任务流ID，关联 async_flow.id',
    `apply_flow_id`      varchar(64) NOT NULL DEFAULT '' COMMENT 'Apply阶段异步任务流ID，关联 async_flow.id',
    `plan_graph`         json                 DEFAULT NULL COMMENT 'Plan图快照，未生成时为NULL',
    `plan_results`       json                 DEFAULT NULL COMMENT 'Plan结果快照，未生成时为NULL',
    `apply_graph`        json                 DEFAULT NULL COMMENT 'Apply图快照，未生成时为NULL',
    `reason`             text                 DEFAULT NULL COMMENT '失败原因，未失败时为NULL',
    `creator`            varchar(64) NOT NULL COMMENT '创建者',
    `reviser`            varchar(64) NOT NULL COMMENT '更新者',
    `created_at`         timestamp   NOT NULL DEFAULT CURRENT_TIMESTAMP COMMENT '创建时间',
    `updated_at`         timestamp   NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP COMMENT '更新时间',
    PRIMARY KEY (`id`),
    KEY `idx_biz_phase` (`bk_biz_id`, `phase`),
    KEY `idx_repo_phase` (`repo_id`, `phase`),
    KEY `idx_plan_task_mgmt` (`plan_task_mgmt_id`),
    KEY `idx_apply_task_mgmt` (`apply_task_mgmt_id`)
) ENGINE = InnoDB
  DEFAULT CHARSET = utf8mb4
  COLLATE = utf8mb4_bin COMMENT ='IaC编排运行记录表';

INSERT INTO id_generator(`resource`, `max_id`)
VALUES ('iac_run', '0');

CREATE OR REPLACE VIEW `hcm_version`(`hcm_ver`, `sql_ver`) AS
SELECT 'v9.9.9' as `hcm_ver`, '9999' as `sql_ver`;

COMMIT;
