import type { RouteLocationNormalizedLoaded, RouteRecordName, RouteRecordRaw } from 'vue-router';
import i18n from '@/language/i18n';
import { isMenuIdAuthorized, type IViewAuthChecker } from '@/constants/view-auth';
import {
  MENU_BUSINESS,
  MENU_BUSINESS_CERT_MANAGEMENT,
  MENU_BUSINESS_CLOUD_ACCOUNT,
  MENU_BUSINESS_DISK_MANAGEMENT,
  MENU_BUSINESS_EIP_MANAGEMENT,
  MENU_BUSINESS_HOST_MANAGEMENT,
  MENU_BUSINESS_LOAD_BALANCER,
  MENU_BUSINESS_NETWORK_INTERFACE_MANAGEMENT,
  MENU_BUSINESS_OPERATION_LOG,
  MENU_BUSINESS_RECYCLEBIN,
  MENU_BUSINESS_ROUTEING_TABLE_MANAGEMENT,
  MENU_BUSINESS_SECURITY_GROUP_MANAGEMENT,
  MENU_BUSINESS_SUBNET_MANAGEMENT,
  MENU_BUSINESS_TASK_MANAGEMENT,
  MENU_BUSINESS_TICKET_MANAGEMENT,
  MENU_BUSINESS_VPC_MANAGEMENT,
  MENU_SERVICE,
  MENU_SERVICE_REQUEST,
  MENU_SERVICE_TICKET_DETAILS,
  MENU_SERVICE_TICKET_MANAGEMENT,
  MENU_RESOURCE,
  MENU_RESOURCE_ACCOUNT_MANAGEMENT,
  MENU_RESOURCE_VENDOR_CONFIG,
  MENU_RESOURCE_MANAGE,
  MENU_RESOURCE_OPERATION_LOG,
  MENU_RESOURCE_RECYCLEBIN,
  MENU_SCHEME,
  MENU_BILL_ROOT_ACCOUNT,
  MENU_BILL_MAIN_ACCOUNT,
  MENU_BILL_MANAGE,
} from '@/constants/menu-symbol';
import { businessViews, resourceViews, serviceViews } from '@/views';

/**
 * 菜单定义，与路由解耦：菜单只按 name 引用路由，显示名、图标、分组、显隐归菜单。
 * 顶栏高亮与侧栏看 getCurrentTopMenu：多数页面用 matched[0]，单据管理归服务请求。
 */
export interface IMenu {
  id: symbol | string;
  i18n: string;
  icon?: string;
  groupIcon?: string;
  group?: string;
  route?: {
    name?: symbol | string;
    path: string;
  };
  menu?: IMenu[];
  visibility?: boolean | (() => boolean);
}

const { ENABLE_CLOUD_SELECTION, ENABLE_ACCOUNT_BILL } = window.PROJECT_CONFIG;
const { t } = i18n.global;

const findRoute = (views: RouteRecordRaw[], id: symbol | string): RouteRecordRaw | undefined => {
  for (const view of views) {
    if (view.name === id) return view;
    const child = view.children?.length ? findRoute(view.children, id) : undefined;
    if (child) return child;
  }
  return undefined;
};

export const getMenuRoute = (views: RouteRecordRaw[], id: symbol | string) => {
  const view = findRoute(views, id);
  return view ? { name: view.name, path: view.path } : { name: '', path: '' };
};

export const toMenuKey = (id: symbol | string) => (typeof id === 'symbol' ? id.description : id);

const businessMenus: IMenu[] = [
  {
    id: MENU_BUSINESS_HOST_MANAGEMENT,
    i18n: '主机',
    group: '云资源',
    groupIcon: 'bkhcm-icon-vpc',
    route: getMenuRoute(businessViews, MENU_BUSINESS_HOST_MANAGEMENT),
  },
  {
    id: MENU_BUSINESS_DISK_MANAGEMENT,
    i18n: '硬盘',
    group: '云资源',
    route: getMenuRoute(businessViews, MENU_BUSINESS_DISK_MANAGEMENT),
  },
  {
    id: MENU_BUSINESS_VPC_MANAGEMENT,
    i18n: 'VPC',
    group: '云资源',
    route: getMenuRoute(businessViews, MENU_BUSINESS_VPC_MANAGEMENT),
  },
  {
    id: MENU_BUSINESS_SUBNET_MANAGEMENT,
    i18n: '子网',
    group: '云资源',
    route: getMenuRoute(businessViews, MENU_BUSINESS_SUBNET_MANAGEMENT),
  },
  {
    id: MENU_BUSINESS_EIP_MANAGEMENT,
    i18n: '弹性IP',
    group: '云资源',
    route: getMenuRoute(businessViews, MENU_BUSINESS_EIP_MANAGEMENT),
  },
  {
    id: MENU_BUSINESS_NETWORK_INTERFACE_MANAGEMENT,
    i18n: '网络接口',
    group: '云资源',
    route: getMenuRoute(businessViews, MENU_BUSINESS_NETWORK_INTERFACE_MANAGEMENT),
  },
  {
    id: MENU_BUSINESS_ROUTEING_TABLE_MANAGEMENT,
    i18n: '路由表',
    group: '云资源',
    route: getMenuRoute(businessViews, MENU_BUSINESS_ROUTEING_TABLE_MANAGEMENT),
  },
  {
    id: MENU_BUSINESS_SECURITY_GROUP_MANAGEMENT,
    i18n: '安全组',
    group: '云资源',
    route: getMenuRoute(businessViews, MENU_BUSINESS_SECURITY_GROUP_MANAGEMENT),
  },
  {
    id: MENU_BUSINESS_LOAD_BALANCER,
    i18n: '负载均衡',
    group: '云资源',
    route: getMenuRoute(businessViews, MENU_BUSINESS_LOAD_BALANCER),
  },
  {
    id: MENU_BUSINESS_CERT_MANAGEMENT,
    i18n: '证书托管',
    group: '云资源',
    route: getMenuRoute(businessViews, MENU_BUSINESS_CERT_MANAGEMENT),
  },
  {
    id: MENU_BUSINESS_TICKET_MANAGEMENT,
    i18n: t('单据管理'),
    group: '操作管理',
    groupIcon: 'bkhcm-icon-operation-record',
    route: getMenuRoute(businessViews, MENU_BUSINESS_TICKET_MANAGEMENT),
  },
  {
    id: MENU_BUSINESS_TASK_MANAGEMENT,
    i18n: '任务管理',
    group: '操作管理',
    route: getMenuRoute(businessViews, MENU_BUSINESS_TASK_MANAGEMENT),
  },
  {
    id: MENU_BUSINESS_OPERATION_LOG,
    i18n: '操作记录',
    group: '操作管理',
    route: getMenuRoute(businessViews, MENU_BUSINESS_OPERATION_LOG),
  },
  {
    id: MENU_BUSINESS_CLOUD_ACCOUNT,
    i18n: '云账号管理',
    icon: 'bkhcm-icon-account-manage',
    route: getMenuRoute(businessViews, MENU_BUSINESS_CLOUD_ACCOUNT),
  },
  {
    id: MENU_BUSINESS_RECYCLEBIN,
    i18n: '回收站',
    icon: 'bkhcm-icon-recyclebin',
    route: getMenuRoute(businessViews, MENU_BUSINESS_RECYCLEBIN),
  },
];

// 服务请求侧栏：单据管理仍在 /service/ticket，但个人权限页面不进工作台
const serviceRequestMenus: IMenu[] = [
  {
    id: MENU_SERVICE_TICKET_MANAGEMENT,
    i18n: t('单据管理'),
    icon: 'bkhcm-icon-my-apply',
    route: getMenuRoute(serviceViews, MENU_SERVICE_TICKET_MANAGEMENT),
  },
];

// 工作台：公共事务当前仅保留资源选型（受开关控制，全部二级菜单隐藏时一级菜单自动隐藏）
const workbenchMenus: IMenu[] = [
  {
    id: MENU_SCHEME,
    i18n: '资源选型',
    group: '公共事务',
    groupIcon: 'bkhcm-icon-user-8',
    visibility: () => ENABLE_CLOUD_SELECTION === 'true',
    route: getMenuRoute(serviceViews, MENU_SCHEME),
  },
];

const isAccountBillEnabled = () => ENABLE_ACCOUNT_BILL === 'true';

const resourceMenus: IMenu[] = [
  {
    id: MENU_RESOURCE_MANAGE,
    i18n: '资源纳管',
    group: '云资源',
    groupIcon: 'bkhcm-icon-vpc',
    route: getMenuRoute(resourceViews, MENU_RESOURCE_MANAGE),
  },
  {
    id: MENU_RESOURCE_ACCOUNT_MANAGEMENT,
    i18n: '账号管理',
    group: '云资源',
    route: getMenuRoute(resourceViews, MENU_RESOURCE_ACCOUNT_MANAGEMENT),
  },
  {
    id: MENU_RESOURCE_RECYCLEBIN,
    i18n: '回收管理',
    group: '云资源',
    route: getMenuRoute(resourceViews, MENU_RESOURCE_RECYCLEBIN),
  },
  {
    id: MENU_RESOURCE_VENDOR_CONFIG,
    i18n: t('云厂商配置'),
    group: '云资源',
    route: getMenuRoute(resourceViews, MENU_RESOURCE_VENDOR_CONFIG),
  },
  {
    id: MENU_BILL_ROOT_ACCOUNT,
    i18n: '一级账号',
    group: '云账单管理',
    groupIcon: 'bkhcm-icon-account-manage',
    visibility: isAccountBillEnabled,
    route: getMenuRoute(resourceViews, MENU_BILL_ROOT_ACCOUNT),
  },
  {
    id: MENU_BILL_MAIN_ACCOUNT,
    i18n: '二级账号',
    group: '云账单管理',
    visibility: isAccountBillEnabled,
    route: getMenuRoute(resourceViews, MENU_BILL_MAIN_ACCOUNT),
  },
  {
    id: MENU_BILL_MANAGE,
    i18n: '账单管理',
    group: '云账单管理',
    visibility: isAccountBillEnabled,
    route: getMenuRoute(resourceViews, MENU_BILL_MANAGE),
  },
  {
    id: MENU_RESOURCE_OPERATION_LOG,
    i18n: '操作记录',
    icon: 'bkhcm-icon-operation-record',
    route: getMenuRoute(resourceViews, MENU_RESOURCE_OPERATION_LOG),
  },
];

// 不声明 menu 的一级菜单不显示侧栏；声明了 menu 但二级菜单全部隐藏时，一级菜单也不显示
const menus: IMenu[] = [
  { id: MENU_BUSINESS, i18n: '业务资源', menu: businessMenus },
  {
    id: MENU_SERVICE,
    i18n: '工作台',
    menu: workbenchMenus,
    // /service 父路由仍重定向到单据管理，工作台默认入口落到资源选型
    route: getMenuRoute(serviceViews, MENU_SCHEME),
  },
  {
    id: MENU_SERVICE_REQUEST,
    i18n: '服务请求',
    menu: serviceRequestMenus,
    route: getMenuRoute(serviceViews, MENU_SERVICE_TICKET_MANAGEMENT),
  },
  { id: MENU_RESOURCE, i18n: '资源运营', menu: resourceMenus },
];

// 受控菜单是否可见：单页菜单看自身 viewId，容器菜单按 menuId 关联视图 OR 聚合
export const isMenuAuthorized = (menu: IMenu, authStore: IViewAuthChecker) => isMenuIdAuthorized(menu.id, authStore);

const filter = (items: IMenu[]): IMenu[] => {
  // 同分组只需在任一项声明 groupIcon：先从完整定义收集再回填到保留项，
  // 避免分组首项因 visibility 或视图权限 hideMenu 隐藏后丢失分组图标
  const groupIcons = new Map<string, string>();
  items.forEach((item) => {
    if (item.group && item.groupIcon && !groupIcons.has(item.group)) {
      groupIcons.set(item.group, item.groupIcon);
    }
  });

  return items
    .filter((item) => {
      if (!Object.prototype.hasOwnProperty.call(item, 'visibility')) return true;
      return typeof item.visibility === 'function' ? item.visibility() : !!item.visibility;
    })
    .map((item) => {
      const groupIcon = item.groupIcon ?? (item.group ? groupIcons.get(item.group) : undefined);
      return {
        ...item,
        ...(groupIcon ? { groupIcon } : {}),
        ...(item.menu?.length ? { menu: filter(item.menu) } : {}),
      };
    });
};

/** 顶栏：一级菜单按 visibility 过滤 */
export const getMenus = () => filter(menus);

/**
 * 通用顶栏可见菜单：结合 visibility、路由注册与视图权限过滤。
 * 声明了二级菜单（menu）的一级菜单，若过滤后无任何可见二级菜单，则整个一级菜单不显示。
 */
export const getVisibleMenus = (hasRoute: (name: RouteRecordName) => boolean, authStore: IViewAuthChecker): IMenu[] =>
  filter(menus).reduce<IMenu[]>((acc, top) => {
    if (Array.isArray(top.menu)) {
      const visibleChildren = top.menu.filter(
        (child) => Boolean(child.route?.name) && hasRoute(child.route!.name!) && isMenuAuthorized(child, authStore),
      );
      if (!visibleChildren.length) return acc;

      let resolvedRoute: IMenu['route'];
      if (top.route?.name) {
        const isTargetVisible = visibleChildren.some((child) => child.route?.name === top.route?.name);
        resolvedRoute = isTargetVisible ? top.route : visibleChildren[0].route;
      }
      const target = resolvedRoute?.name ?? top.id;
      if (!hasRoute(target)) return acc;

      acc.push({ ...top, ...(resolvedRoute ? { route: resolvedRoute } : {}), menu: visibleChildren });
      return acc;
    }

    const target = top.route?.name ?? top.id;
    if (!hasRoute(target) || !isMenuAuthorized(top, authStore)) return acc;
    acc.push(top);
    return acc;
  }, []);

/**
 * 当前页面所属的一级菜单（顶栏激活与侧栏）。
 * 单据管理与工作台都挂在 /service 下，matched[0] 都是工作台；单据页改按页面归到服务请求。
 */
const isServiceRequestRoute = (key: unknown) =>
  key === MENU_SERVICE_TICKET_MANAGEMENT || key === MENU_SERVICE_TICKET_DETAILS;

const resolveTopMenuId = (route: RouteLocationNormalizedLoaded) => {
  if (isServiceRequestRoute(route.name) || isServiceRequestRoute(route.meta.activeKey)) return MENU_SERVICE_REQUEST;
  return route.matched[0]?.name;
};

export const getCurrentTopMenu = (route: RouteLocationNormalizedLoaded) => {
  const top = menus.find((item) => item.id === resolveTopMenuId(route));
  return top && { ...top, menu: filter(top.menu ?? []) };
};
