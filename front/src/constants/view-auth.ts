import type { RouteRecordName } from 'vue-router';
import type { IAuthSign } from '@/common/auth-service';
import {
  MENU_BILL_ROOT_ACCOUNT,
  MENU_BILL_MAIN_ACCOUNT,
  MENU_BILL_MANAGE,
  MENU_RESOURCE_ACCOUNT_MANAGEMENT,
  MENU_RESOURCE_PERMISSION_POLICY,
  MENU_RESOURCE_VENDOR_CONFIG,
  MENU_RESOURCE_OPERATION_LOG,
  MENU_RESOURCE_RECYCLEBIN,
} from './menu-symbol';
import {
  AUTH_ACCESS_BIZ,
  AUTH_BIZ_FIND_AUDIT,
  AUTH_FIND_ACCOUNT,
  AUTH_FIND_ROOT_ACCOUNT,
  AUTH_FIND_MAIN_ACCOUNT,
  AUTH_FIND_ACCOUNT_BILL,
  AUTH_FIND_PERMISSION_POLICY_LIBRARY,
  AUTH_FIND_RECYCLE_BIN,
} from './auth-symbols';

export interface IViewAuthConfig {
  // 真实路由 name（与路由守卫 checkViewPermission 缓存键一致）
  viewId: RouteRecordName;
  authSign: IAuthSign;
  // 无权限时是否隐藏对应菜单；页面是否拦截只看路由 meta.auth.view
  hideMenu?: boolean;
  // 容器菜单下的子页 / tab 指向所属侧栏菜单 id；缺省时等同于 viewId
  menuId?: RouteRecordName;
}

export interface IViewAuthChecker {
  isViewPermissionCached: (viewId: RouteRecordName) => boolean;
  hasViewPermission: (viewId: RouteRecordName) => boolean;
}

// 任一业务的访问权限，业务资源无权限页（noBiz）按它判定
export const VIEW_AUTH_BIZ_ACCESS = Symbol('view_auth_biz_access');

/**
 * 视图权限预鉴权配置
 * 在 preload 中合成一次请求批量鉴权；authSign 只用静态 sign，transform 不能返回数组（结果按下标对齐）
 */
export const viewAuthConfig: IViewAuthConfig[] = [
  { viewId: MENU_BILL_ROOT_ACCOUNT, authSign: { type: AUTH_FIND_ROOT_ACCOUNT }, hideMenu: true },
  { viewId: MENU_BILL_MAIN_ACCOUNT, authSign: { type: AUTH_FIND_MAIN_ACCOUNT } },
  { viewId: MENU_BILL_MANAGE, authSign: { type: AUTH_FIND_ACCOUNT_BILL }, hideMenu: true },
  {
    viewId: MENU_RESOURCE_PERMISSION_POLICY,
    menuId: MENU_RESOURCE_VENDOR_CONFIG,
    authSign: { type: AUTH_FIND_PERMISSION_POLICY_LIBRARY },
    hideMenu: true,
  },
  { viewId: MENU_RESOURCE_ACCOUNT_MANAGEMENT, authSign: { type: AUTH_FIND_ACCOUNT }, hideMenu: true },
  { viewId: MENU_RESOURCE_RECYCLEBIN, authSign: { type: AUTH_FIND_RECYCLE_BIN }, hideMenu: true },
  { viewId: MENU_RESOURCE_OPERATION_LOG, authSign: { type: AUTH_BIZ_FIND_AUDIT }, hideMenu: true },
  { viewId: VIEW_AUTH_BIZ_ACCESS, authSign: { type: AUTH_ACCESS_BIZ } },
];

// hideMenu: true 的单个视图集合（供页内 tab / 子视图入口过滤）
const hideViewIds = new Set(viewAuthConfig.filter((config) => config.hideMenu).map((config) => config.viewId));

// 按所属菜单 id（menuId ?? viewId）分组，支持容器菜单多子页 OR 聚合
const menuAuthGroups = viewAuthConfig.reduce((groups, config) => {
  const targetMenuId = config.menuId ?? config.viewId;
  const list = groups.get(targetMenuId) ?? [];
  list.push(config);
  groups.set(targetMenuId, list);
  return groups;
}, new Map<RouteRecordName, IViewAuthConfig[]>());

// 单个受控视图是否可见（hideMenu: true 需已缓存且有权，接口失败时视为不可见）
export const isViewAuthorized = (viewId: RouteRecordName, authStore: IViewAuthChecker) =>
  !hideViewIds.has(viewId) || (authStore.isViewPermissionCached(viewId) && authStore.hasViewPermission(viewId));

// 侧栏菜单是否可见：未配置或含常显项则常显；全为 hideMenu: true 时任一关联视图有权即显示（OR）
export const isMenuIdAuthorized = (menuId: RouteRecordName, authStore: IViewAuthChecker) => {
  const configs = menuAuthGroups.get(menuId);
  if (!configs?.length || configs.some((config) => !config.hideMenu)) return true;
  return configs.some(
    (config) => authStore.isViewPermissionCached(config.viewId) && authStore.hasViewPermission(config.viewId),
  );
};
