<script lang="ts" setup>
import { computed } from 'vue';
import { useRoute, useRouter, type RouteLocationRaw } from 'vue-router';
import { useI18n } from 'vue-i18n';
import Cookies from 'js-cookie';
import BkLoginUserinfo, { ActionItem } from '@blueking/login-userinfo';
import '@blueking/login-userinfo/vue3/vue3.css';
import http from '@/http';
import { LANGUAGE_TYPE } from '@/common/constant';
import { getCurrentTopMenu, getVisibleMenus, type IMenu } from '@/common/menu-service';
import { useUserStore } from '@/store';
import { useAuthStore } from '@/store/auth';
import { gotoLoginPage } from '@/utils/login-helper';
import ReleaseNote from '@/components/release-note/index.vue';

const { USER_MANAGE_URL, BK_DOMAIN } = window.PROJECT_CONFIG;

const { t } = useI18n();
const route = useRoute();
const router = useRouter();
const userStore = useUserStore();
const authStore = useAuthStore();

const LANG_COOKIE_NAME = 'blueking_language';

const language = Cookies.get(LANG_COOKIE_NAME) || LANGUAGE_TYPE.zh_cn;
const userinfo = computed(() => ({
  name: userStore.userData?.display_name ?? userStore.username,
  email: '',
  organization: userStore.userData?.tenant_id,
  timezone: userStore.userData?.time_zone,
}));

// 有 route 时链到指定页面。高亮按当前一级菜单，工作台和服务请求不能靠路由嵌套区分
const getNavTarget = (nav: IMenu) => nav.route?.name ?? nav.id;

// 通用显隐：过滤 visibility / 路由存在 / 视图权限，二级菜单全部不可见时隐藏对应一级菜单
const menus = computed(() => getVisibleMenus((name) => router.hasRoute(name), authStore));

const getNavLink = (nav: IMenu): RouteLocationRaw => ({ name: getNavTarget(nav) });

// 工作台与服务请求共用 /service，不能靠路由嵌套判断高亮
const isNavActive = (nav: IMenu) => getCurrentTopMenu(route)?.id === nav.id;

// 写到蓝鲸统一域名，与其它蓝鲸系统共用语言设置（#1897 用的 BK_HCM_DOMAIN 已在 #1647 改名为 BK_DOMAIN）
const handleChangeLang = async (lang: string) => {
  Cookies.remove(LANG_COOKIE_NAME, { path: '' });
  const cookieValue = lang;

  Cookies.set(LANG_COOKIE_NAME, cookieValue, {
    expires: 366,
    domain: BK_DOMAIN,
  });

  try {
    if (USER_MANAGE_URL) {
      await http.put(
        `${USER_MANAGE_URL}/api/v3/open-web/tenant/current-user/language/`,
        { language: cookieValue },
        {
          globalHeaders: false,
          globalError: false,
          headers: { 'X-Bk-Tenant-Id': userStore.tenantId },
        },
      );
    }
  } finally {
    window.location.reload();
  }
};

const handleLogout = () => {
  gotoLoginPage(undefined, true);
};

const handleOpenUserCenter = () => {
  if (userStore.userData?.user_center_url) {
    window.open(userStore.userData.user_center_url, '_blank');
  }
};

const handleOpenAuthCenter = () => {
  if (userStore.userData?.auth_center_url) {
    window.open(userStore.userData.auth_center_url, '_blank');
  }
};
</script>

<template>
  <header class="hcm-header">
    <nav class="header-nav">
      <RouterLink
        v-for="nav in menus"
        :key="nav.id"
        class="header-nav-link"
        :to="getNavLink(nav)"
        :class="{ 'router-link-active': isNavActive(nav) }"
        active-class=""
        exact-active-class=""
      >
        {{ t(nav.i18n) }}
      </RouterLink>
    </nav>
    <div class="header-end">
      <bk-dropdown class="dropdown">
        <span class="anchor anchor-lang">
          <i class="hcm-icon bkhcm-icon-yuyanqiehuanyingwen" v-if="language === LANGUAGE_TYPE.en" />
          <i class="hcm-icon bkhcm-icon-yuyanqiehuanzhongwen" v-else />
        </span>
        <template #content>
          <bk-dropdown-menu>
            <bk-dropdown-item @click="handleChangeLang(LANGUAGE_TYPE.zh_cn)">
              <i class="hcm-icon bkhcm-icon-yuyanqiehuanzhongwen lang-icon" />
              中文
            </bk-dropdown-item>
            <bk-dropdown-item @click="handleChangeLang(LANGUAGE_TYPE.en)">
              <i class="hcm-icon bkhcm-icon-yuyanqiehuanyingwen lang-icon" />
              English
            </bk-dropdown-item>
          </bk-dropdown-menu>
        </template>
      </bk-dropdown>
      <ReleaseNote />
      <BkLoginUserinfo :userinfo="userinfo">
        <template #action>
          <ActionItem @click="handleOpenUserCenter">
            <template #icon><span class="hcm-icon bkhcm-icon-user"></span></template>
            个人中心
          </ActionItem>
          <ActionItem @click="handleOpenAuthCenter">
            <template #icon><span class="hcm-icon bkhcm-icon-permission"></span></template>
            权限中心
          </ActionItem>
          <ActionItem theme="danger" @click="handleLogout">
            <template #icon><span class="hcm-icon bkhcm-icon-export"></span></template>
            退出登录
          </ActionItem>
        </template>
      </BkLoginUserinfo>
    </div>
  </header>
</template>

<style lang="scss" scoped>
.hcm-header {
  width: 100%;

  // 允许在 bk-navigation 的 header 容器里收缩，否则窄屏时整条顶栏被撑开
  min-width: 0;
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 16px;
}

// 一级菜单按内容自适应：项多了横向滚动，不换行、不挤压右侧工具区，
// 宽度不再依赖一级菜单数量（原先靠 html/body 的 980px 兜底，加菜单就会被压到换行）
.header-nav {
  display: flex;
  gap: 8px;
  min-width: 0;
  overflow-x: auto;
  scrollbar-width: none;

  &::-webkit-scrollbar {
    display: none;
  }
}

.header-nav-link {
  flex: 0 0 auto;
  white-space: nowrap;
  color: #96a2b9;
  font-size: 14px;
  padding: 0 16px;
  line-height: 52px;

  &.router-link-active,
  &:hover {
    color: #fff;
  }
}

.header-end {
  // 右侧工具区固定宽度，永远不参与压缩
  flex: 0 0 auto;
  display: flex;
  align-items: center;
  gap: 24px;

  .dropdown {
    .anchor {
      color: #96a2b9;
      cursor: pointer;

      &:hover {
        color: #fff;
      }
    }

    .anchor-lang {
      font-size: 16px;
    }
  }
}

.lang-icon {
  padding-right: 5px;
  font-size: 16px;
}

// 窄屏紧凑模式：一级菜单收窄内边距，尽量不触发横向滚动（html/body 兜底仍为 980px）
@media (width <= 1280px) {
  .header-nav {
    gap: 4px;
  }

  .header-nav-link {
    padding: 0 10px;
  }

  .header-end {
    gap: 16px;
  }
}
</style>
