import { PaginationType } from '@/typings';
import { ResourceTypeEnum } from '@/common/resource-constant';
import { ITaskItem, ITaskDetailItem } from '@/store/task';

export enum TaskClbType {
  CREATE_L4_LISTENER = 'create_layer4_listener',
  CREATE_L7_LISTENER = 'create_layer7_listener',
  CREATE_L7_RULE = 'create_layer7_rule',
  DELETE_LISTENER = 'listener_delete',
  DELETE_URL_RULE = 'delete_url_rule',
  BINDING_L4_RS = 'binding_layer4_rs',
  BINDING_L7_RS = 'binding_layer7_rs',
  LISTENER_ADD_TARGET = 'listener_add_target',
  UNBIND_LAYER4_RS = 'listener_layer4_unbind_rs',
  UNBIND_LAYER7_RS = 'listener_layer7_unbind_rs',
  MODIFY_LAYER4_RS_WEIGHT = 'listener_layer4_rs_weight',
  MODIFY_LAYER7_RS_WEIGHT = 'listener_layer7_rs_weight',
  TARGET_GROUP_ADD_RS = 'target_group_add_rs',
  TARGET_GROUP_MODIFY_PORT = 'target_group_modify_port',
  TARGET_GROUP_MODIFY_WEIGHT = 'target_group_modify_weight',
  TARGET_GROUP_REMOVE_RS = 'target_group_remove_rs',
  SYNC_LOAD_BALANCER = 'sync_load_balancer',
}

export type TaskType = TaskClbType;

export enum TaskStatus {
  RUNNING = 'running',
  FAILED = 'failed',
  SUCCESS = 'success',
  DELIVER_PARTIAL = 'deliver_partial',
  CANCELED = 'cancel',
}

export enum TaskSource {
  SOPS = 'sops',
  EXCEL = 'excel',
  API = 'api',
  WEB = 'web',
}

export enum TaskDetailStatus {
  INIT = 'init',
  RUNNING = 'running',
  FAILED = 'failed',
  SUCCESS = 'success',
  CANCEL = 'cancel',
}

export interface ISearchCondition {
  account?: string;
  type?: TaskType;
  state?: TaskStatus;
  source?: TaskSource;
  created_at?: string;
  creator?: string;
  [key: string]: any;
}

export interface ISearchProps {
  resource: ResourceTypeEnum;
  condition: ISearchCondition;
}

export interface IDataListProps {
  resource: ResourceTypeEnum;
  list: ITaskItem[];
  pagination: PaginationType;
}

export interface IActionListProps {
  resource: ResourceTypeEnum;
  list: ITaskDetailItem[];
  detail: Partial<ITaskItem>;
  pagination: PaginationType;
  selectable?: boolean;
}
