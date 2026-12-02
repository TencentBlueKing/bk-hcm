import type { RouteLocationNormalized, RouteRecordRaw } from 'vue-router';
import { Message } from 'bkui-vue';
import i18n from '@/language/i18n';
import Meta from '@/router/meta';
import { VendorEnum } from '@/common/constant';
import { AUTH_FIND_PERMISSION_POLICY_LIBRARY } from '@/constants/auth-symbols';
import { MENU_RESOURCE, MENU_RESOURCE_VENDOR_CONFIG, MENU_RESOURCE_PERMISSION_POLICY } from '@/constants/menu-symbol';
import { isViewAuthorized } from '@/constants/view-auth';
import { useAuthStore } from '@/store/auth';

const { t } = i18n.global;

// 当前支持的云厂商白名单（默认取第一项）
export const SUPPORTED_VENDOR_CONFIG_VENDORS: VendorEnum[] = [VendorEnum.TCLOUD];
export const DEFAULT_VENDOR_CONFIG_VENDOR = SUPPORTED_VENDOR_CONFIG_VENDORS[0];

export const isSupportedVendorConfigVendor = (vendor: unknown): vendor is VendorEnum =>
  typeof vendor === 'string' && SUPPORTED_VENDOR_CONFIG_VENDORS.includes(vendor as VendorEnum);

// 按优先级声明各 tab 路由，父级重定向时落到首个有权限的 tab；全无权时回退到默认首个 tab（触发无权限页）
const VENDOR_CONFIG_TAB_ROUTES = [MENU_RESOURCE_PERMISSION_POLICY];

export const resolveDefaultVendorConfigTab = () => {
  const authStore = useAuthStore();
  return (
    VENDOR_CONFIG_TAB_ROUTES.find((routeName) => isViewAuthorized(routeName, authStore)) ?? VENDOR_CONFIG_TAB_ROUTES[0]
  );
};

// 校验 :vendor 参数：非法厂商提示并回退到默认厂商，避免用不支持的厂商发请求或改数据
const guardVendorParam = (to: RouteLocationNormalized) => {
  const { vendor } = to.params;
  if (!vendor || isSupportedVendorConfigVendor(vendor)) return true;
  Message({ theme: 'warning', message: t('暂不支持该云厂商') });
  return {
    name: resolveDefaultVendorConfigTab(),
    params: { vendor: DEFAULT_VENDOR_CONFIG_VENDOR },
    query: to.query,
    replace: true,
  };
};

export const vendorConfigRoutes: RouteRecordRaw[] = [
  {
    name: MENU_RESOURCE_VENDOR_CONFIG,
    path: 'vendor-config',
    component: () => import('./index.vue'),
    redirect: (to) => ({
      name: resolveDefaultVendorConfigTab(),
      params: { vendor: DEFAULT_VENDOR_CONFIG_VENDOR },
      query: to.query,
    }),
    beforeEnter: guardVendorParam,
    meta: {
      ...new Meta({
        owner: MENU_RESOURCE,
        activeKey: MENU_RESOURCE_VENDOR_CONFIG,
        menu: { i18n: t('云厂商配置') },
      }),
    },
    children: [
      {
        path: ':vendor',
        beforeEnter: guardVendorParam,
        redirect: (to) => ({
          name: resolveDefaultVendorConfigTab(),
          params: {
            vendor: isSupportedVendorConfigVendor(to.params.vendor) ? to.params.vendor : DEFAULT_VENDOR_CONFIG_VENDOR,
          },
          query: to.query,
        }),
      },
      {
        name: MENU_RESOURCE_PERMISSION_POLICY,
        path: ':vendor/permission-policy',
        component: () => import('@/views/permission-policy/entry-rsc.vue'),
        beforeEnter: guardVendorParam,
        meta: {
          ...new Meta({
            owner: MENU_RESOURCE,
            activeKey: MENU_RESOURCE_VENDOR_CONFIG,
            auth: { view: { type: AUTH_FIND_PERMISSION_POLICY_LIBRARY } },
            menu: { i18n: t('云厂商配置') },
          }),
        },
      },
    ],
  },
];

// 原「工作台 / 服务请求 → 权限策略库」地址转址到资源运营 → 云厂商配置
export const vendorConfigLegacy: RouteRecordRaw[] = [
  { path: '/service/permission-policy', redirect: { name: MENU_RESOURCE_VENDOR_CONFIG } },
];

export default vendorConfigRoutes;
