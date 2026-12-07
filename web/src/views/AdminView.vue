<script setup lang="ts">
import {
  computed,
  defineAsyncComponent,
  onMounted,
  ref,
  watch,
  type Component,
} from "vue";
import { onBeforeRouteLeave, onBeforeRouteUpdate, useRoute, useRouter } from "vue-router";
import AdminShell from "@/components/admin/AdminShell.vue";
import WarningBanner from "@/components/admin/WarningBanner.vue";
import AdminEmptyState from "@/components/admin/AdminEmptyState.vue";
import AdminAnnouncementModal from "@/components/admin/AdminAnnouncementModal.vue";
import { useAnnouncement } from "@/composables/useAnnouncement";
import AdminMenuEditor from "@/components/admin/AdminMenuEditor.vue";
import { fetchAdminMenuConfig } from "@/api/adminMenu";
import {
  ADMIN_PAGE_KEYS,
  emptyAdminMenuOverrides,
  getAdminPage,
  normalizeAdminMenuOverrides,
  resolveAdminMenuAppearance,
  resolveAdminPages,
  type AdminMenuOverrides,
} from "@/config/adminMenu";

const adminPageLoaders = {
  dashboard: () => import("@/components/admin/DashboardManagement.vue"),
  accounts: () => import("@/components/admin/AccountManagement.vue"),
  settings: () => import("@/components/admin/SystemSettings.vue"),
  tasks: () => import("@/components/admin/TaskManagement.vue"),
  tools: () => import("@/components/admin/AuxToolsManagement.vue"),
  "cross-transfer": () => import("@/components/admin/CrossDriveTransferPage.vue"),
  share: () => import("@/components/admin/FileShareManagement.vue"),
};
const DashboardManagement = defineAsyncComponent(adminPageLoaders.dashboard);
const AccountManagement = defineAsyncComponent(adminPageLoaders.accounts);
const SystemSettings = defineAsyncComponent(adminPageLoaders.settings);
const TaskManagement = defineAsyncComponent(adminPageLoaders.tasks);
const AuxToolsManagement = defineAsyncComponent(adminPageLoaders.tools);
const CrossDriveTransferPage = defineAsyncComponent(adminPageLoaders["cross-transfer"]);
const FileShareManagement = defineAsyncComponent(adminPageLoaders.share);
import { logout, fetchSystemConfig } from "@/api/auth";
import { useAuthStore } from "@/stores/auth";
import { provideAdminPageContext } from "@/composables/useAdminLoadingBar";
import { useUnsavedChanges } from "@/composables/useUnsavedChanges";
import { toast } from "@/composables/useToast";

const BROWSER_LOCATION_STORAGE_KEY = "litepan:index:browser-location";
const BROWSER_LOCATION_RESET_ONCE_KEY = "litepan:index:reset-once";
const LEGACY_TASK_TOOL_TABS = new Set(["scrape", "aggregate"]);

const navKeys = ADMIN_PAGE_KEYS;
const route = useRoute();
const router = useRouter();
const auth = useAuthStore();
const { dirty, confirmLeave, discardChanges } = useUnsavedChanges();
let resetBrowserLocationOnLeave = false;
const preloadedPages = new Set<string>();

const mustChangePassword = computed(() => auth.mustChangePassword);
const passwordChangeReason = computed(() => auth.passwordChangeReason);

const announcement = useAnnouncement();

const passwordChangeMessage = computed(() => {
  if (passwordChangeReason.value === "default_credentials") {
    return "当前仍在使用默认管理员口令（admin/admin）。请修改密码后继续，或在下方导入旧备份恢复原有设置。";
  }
  if (passwordChangeReason.value === "temporary_password") {
    return "当前会话使用临时密码登录，请先到系统设置 → 账号安全修改密码。";
  }
  return "当前管理员密码为非安全状态。请先到系统设置 → 账号安全修改密码。";
});

const menuOverrides = ref<AdminMenuOverrides>(emptyAdminMenuOverrides());
const menuConfigState = ref<"loading" | "ready" | "failed">("loading");
let menuConfigLoading = false;
const menuEditorOpen = ref(false);
const menuAppearance = computed(() => resolveAdminMenuAppearance(menuOverrides.value));
const menuPages = computed(() => resolveAdminPages(menuOverrides.value));
const nav = computed(() =>
  menuPages.value
    .filter((item) => !item.hidden)
    .map((item) => ({ key: item.key, label: item.label, icon: item.icon })),
);
const firstVisiblePageKey = computed(
  () => menuPages.value.find((item) => !item.hidden)?.key ?? "dashboard",
);
const homePageKey = computed(() => firstVisiblePageKey.value);
function navigateCrumb(to?: { page: string; tab?: string }) {
  if (!to) return;
  void router.push({ query: to });
}

function normalize(value: unknown): string {
  const raw = String(value ?? "").trim();
  const v = raw;
  if (mustChangePassword.value && v !== "settings") return "settings";
  return navKeys.includes(v) ? v : "dashboard";
}

const page = ref(normalize(route.query.page));
provideAdminPageContext(page);

const currentPageMeta = computed(() =>
  menuPages.value.find((item) => item.key === page.value),
);

const crumbs = computed(() => {
  const pageMeta = currentPageMeta.value;
  const pageLabel = pageMeta?.label ?? getAdminPage(page.value)?.label ?? page.value;
  const tabCfg = getAdminPage(page.value);
  const queryTab = String(route.query.tab ?? "");
  const tabLabel = tabCfg?.tabs.find((tab) => tab.key === queryTab)?.label;
  const items: { label: string; to?: { page: string; tab?: string } }[] = [
    { label: "后台", to: { page: homePageKey.value } },
  ];
  if (tabCfg && tabLabel) {
    items.push({ label: pageLabel, to: { page: page.value, tab: tabCfg.defaultTab } });
    items.push({ label: tabLabel });
  } else {
    items.push({ label: pageLabel });
  }
  return items;
});

const adminHomeReturnMode = ref<"sidebar" | "top_icon">("top_icon");
const cachedPageComponents: Record<string, Component> = {
  dashboard: DashboardManagement,
  accounts: AccountManagement,
  tasks: TaskManagement,
  tools: AuxToolsManagement,
};
const cachedPageComponent = computed(() => cachedPageComponents[page.value] ?? null);

const pageTitle = computed(
  () => currentPageMeta.value?.label ?? getAdminPage(page.value)?.label ?? "后台",
);

function pageIsVisible(key: string): boolean {
  return menuPages.value.some((item) => item.key === key && !item.hidden);
}

async function redirectToFirstVisiblePage() {
  const target = firstVisiblePageKey.value;
  if (!target || target === page.value) return;
  page.value = target;
  await router.replace({ query: buildPageQuery(target) });
}

function preloadAdminPage(key: string) {
  const loader = adminPageLoaders[key as keyof typeof adminPageLoaders];
  if (!loader || preloadedPages.has(key)) return;
  preloadedPages.add(key);
  void loader().catch(() => preloadedPages.delete(key));
}

async function loadAdminUiConfig() {
  try {
    const cfg = await fetchSystemConfig();
    adminHomeReturnMode.value = cfg.admin_home_return_mode === "sidebar" ? "sidebar" : "top_icon";
  } catch {
    adminHomeReturnMode.value = "top_icon";
  }
}

async function loadAdminMenuConfig(): Promise<boolean> {
  if (menuConfigLoading) return false;
  menuConfigLoading = true;
  try {
    menuOverrides.value = normalizeAdminMenuOverrides(await fetchAdminMenuConfig());
  } catch {
    menuConfigState.value = "failed";
    return false;
  } finally {
    menuConfigLoading = false;
  }
  menuConfigState.value = "ready";
  const explicitPage = String(route.query.page ?? "").trim();
  const explicitPageExists = navKeys.includes(explicitPage);
  if ((!explicitPage || !explicitPageExists) && !pageIsVisible(page.value)) {
    await redirectToFirstVisiblePage();
  }
  return true;
}

async function openMenuEditor() {
  if (mustChangePassword.value) {
    toast.info("请先修改管理员密码，再编辑菜单");
    return;
  }
  if (menuConfigLoading) {
    toast.info("菜单配置加载中，请稍候");
    return;
  }
  if (menuConfigState.value !== "ready" && !(await loadAdminMenuConfig())) {
    toast.error("菜单配置读取失败，请稍后重试");
    return;
  }
  menuEditorOpen.value = true;
}

async function handleMenuSaved(next: AdminMenuOverrides) {
  menuOverrides.value = normalizeAdminMenuOverrides(next);
  menuEditorOpen.value = false;
  toast.success("菜单已更新");
  if (!pageIsVisible(page.value)) {
    await redirectToFirstVisiblePage();
  }
}

function isPageLocked(key: string): boolean {
  return mustChangePassword.value && key !== "settings";
}

async function changePage(next: string) {
  if (isPageLocked(next)) return;
  if (next === page.value) return;
  await router.push({ query: buildPageQuery(next) });
}

async function goHome() {
  resetBrowserLocationOnLeave = true;
  try {
    await router.push("/");
  } finally {
    resetBrowserLocationOnLeave = false;
  }
}

async function handleLogout() {
  if (!(await confirmPendingChanges())) return;
  try {
    await logout();
  } catch {
    /* 即使接口失败也清本地状态 */
  }
  auth.clear();
  toast.success("已退出登录");
  await router.push("/login");
}

async function handlePasswordUpdated() {
  await auth.load();
  if (!auth.mustChangePassword) {
    toast.success("密码已更新，后台功能已解锁");
    void loadAdminMenuConfig();
  }
}

function buildPageQuery(pageKey: string): Record<string, string> {
  const query: Record<string, string> = { page: pageKey };
  if (pageKey === "settings" && mustChangePassword.value) {
    query.tab = "security";
  }
  return query;
}

async function confirmPendingChanges(): Promise<boolean> {
  if (!dirty.value) return true;
  if (!(await confirmLeave())) return false;
  discardChanges();
  return true;
}

onBeforeRouteUpdate(() => {
  // 干净页面同步放行，避免每次 sidebar/tab 导航都多等一轮异步守卫。
  if (!dirty.value) return true;
  return confirmPendingChanges();
});

onBeforeRouteLeave(async (to) => {
  if (!(await confirmPendingChanges())) return false;
  if (resetBrowserLocationOnLeave && to.name === "home") {
    localStorage.removeItem(BROWSER_LOCATION_STORAGE_KEY);
    sessionStorage.setItem(BROWSER_LOCATION_RESET_ONCE_KEY, "1");
  }
  return true;
});

watch(
  () => [route.query.page, route.query.tab] as const,
  ([qPage, qTab]) => {
    const pageKey = String(qPage ?? "").trim();
    const tabKey = String(qTab ?? "").trim();
    // 旧书签：任务管理里的刮削 → 辅助工具；聚合已下线，落到刮削页
    if (pageKey === "tasks" && LEGACY_TASK_TOOL_TABS.has(tabKey)) {
      const tab = tabKey === "aggregate" ? "scrape" : tabKey;
      void router.replace({ query: { ...route.query, page: "tools", tab } });
      return;
    }
    if (pageKey === "tools" && tabKey === "aggregate") {
      void router.replace({ query: { ...route.query, page: "tools", tab: "scrape" } });
      return;
    }
    const target = normalize(qPage);
    if (target !== page.value) page.value = target;
  },
  { immediate: true },
);

watch(mustChangePassword, (locked) => {
  if (locked) {
    page.value = "settings";
  }
});

onMounted(async () => {
  // 守卫进入后台时已拉取过认证状态，有缓存则跳过，避免重复的 /auth/status 往返。
  if (!auth.loaded) await auth.load();
  // 后台 UI 配置只影响“返回首页”按钮样式，不在首屏关键路径上，后台并行拉取。
  void loadAdminUiConfig();
  void loadAdminMenuConfig();
  void announcement.check();
  if (mustChangePassword.value) {
    page.value = "settings";
    router.replace({ query: buildPageQuery("settings") });
  }
});
</script>

<template>
  <AdminShell
    :nav="nav"
    :appearance="menuAppearance"
    :model-value="page"
    :page-title="pageTitle"
    :crumbs="crumbs"
    @navigate="navigateCrumb"
    :home-return-mode="adminHomeReturnMode"
    :locked-keys="mustChangePassword ? navKeys.filter((k) => k !== 'settings') : []"
    :nav-loading="menuConfigState === 'loading'"
    @update:model-value="changePage"
    @preload="preloadAdminPage"
    @go-home="goHome"
    @logout="handleLogout"
    @edit-menu="openMenuEditor"
  >
    <WarningBanner v-if="mustChangePassword">
      <span>🛡️</span>
      <span>{{ passwordChangeMessage }}</span>
    </WarningBanner>

    <AdminAnnouncementModal
      :open="announcement.open.value"
      :item="announcement.item.value"
      @close="announcement.dismiss()"
    />

    <AdminEmptyState
      v-if="!cachedPageComponent && !['settings', 'cross-transfer', 'share'].includes(page)"
      icon="screwdriver-wrench"
      :title="`「${pageTitle}」功能开发中`"
    />
    <KeepAlive>
      <SystemSettings
        v-if="page === 'settings'"
        :force-password-change="mustChangePassword"
        :password-change-reason="passwordChangeReason"
        @password-updated="handlePasswordUpdated"
        @admin-ui-updated="loadAdminUiConfig"
      />
      <CrossDriveTransferPage v-else-if="page === 'cross-transfer'" />
      <FileShareManagement v-else-if="page === 'share'" />
      <component :is="cachedPageComponent" v-else-if="cachedPageComponent" :key="page" />
    </KeepAlive>
  </AdminShell>

  <AdminMenuEditor
    v-if="menuEditorOpen"
    :pages="menuPages"
    :appearance="menuAppearance"
    :active-key="page"
    @close="menuEditorOpen = false"
    @saved="handleMenuSaved"
  />
</template>

<style scoped>
</style>
