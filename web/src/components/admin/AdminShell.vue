<script setup lang="ts">
import SvgIcon from "@/components/icons/SvgIcon.vue";
import { computed, onBeforeUnmount, onMounted, ref, watch } from "vue";
import logo from "@/assets/logo.png";
import compactLogo from "@/assets/logo-l.png";
import AdminAccountChip from "@/components/admin/AdminAccountChip.vue";
import AdminGlobalActions from "@/components/admin/AdminGlobalActions.vue";
import AdminNavIcon from "@/components/admin/AdminNavIcon.vue";
import { useAdminLoadingBar } from "@/composables/useAdminLoadingBar";
import type { AdminMenuAppearance } from "@/config/adminMenu";
import "@/styles/admin-menu.css";

interface NavItem {
  key: string;
  label: string;
  icon: string;
}

const SIDEBAR_COLLAPSED_KEY = "litepan-admin-sidebar-collapsed";
const MOBILE_BREAKPOINT = 768;
const SIDEBAR_RAIL_BREAKPOINT = 1280;

const props = withDefaults(
  defineProps<{
    nav: NavItem[];
    modelValue: string;
    appearance: AdminMenuAppearance;
    lockedKeys?: string[];
    homeReturnMode?: "sidebar" | "top_icon";
    navLoading?: boolean;
  }>(),
  { homeReturnMode: "top_icon", navLoading: false },
);
const emit = defineEmits<{
  "update:modelValue": [string];
  preload: [string];
  logout: [];
  "edit-menu": [];
  goHome: [];
}>();

const sidebarCollapsed = ref(false);
const sidebarRailExpanded = ref(false);
const mobileDrawerOpen = ref(false);
const isMobile = ref(false);
const isMedium = ref(false);
const { visible: pageLoadingVisible } = useAdminLoadingBar();

const sidebarCompact = computed(() => {
  if (isMobile.value) return false;
  if (isMedium.value) return !sidebarRailExpanded.value;
  return sidebarCollapsed.value;
});

const sidebarToggleLabel = computed(() => {
  if (isMobile.value) return mobileDrawerOpen.value ? "关闭菜单" : "打开菜单";
  return sidebarCompact.value ? "展开侧栏" : "收起侧栏";
});

function readCollapsedPref() {
  try {
    sidebarCollapsed.value = localStorage.getItem(SIDEBAR_COLLAPSED_KEY) === "1";
  } catch {
    sidebarCollapsed.value = false;
  }
}

function persistCollapsedPref() {
  try {
    localStorage.setItem(SIDEBAR_COLLAPSED_KEY, sidebarCollapsed.value ? "1" : "0");
  } catch {}
}

function syncViewport() {
  const wasMedium = isMedium.value;
  isMobile.value = window.innerWidth <= MOBILE_BREAKPOINT;
  isMedium.value = !isMobile.value && window.innerWidth <= SIDEBAR_RAIL_BREAKPOINT;
  if (isMedium.value !== wasMedium) sidebarRailExpanded.value = false;
  if (!isMobile.value) mobileDrawerOpen.value = false;
}

function syncSidebarWidthVar() {
  const width = isMobile.value ? "0px" : sidebarCompact.value ? "64px" : "220px";
  document.documentElement.style.setProperty("--sidebar-width", width);
}

function toggleSidebar() {
  if (isMobile.value) {
    mobileDrawerOpen.value = !mobileDrawerOpen.value;
    return;
  }
  if (isMedium.value) {
    sidebarRailExpanded.value = !sidebarRailExpanded.value;
    return;
  }
  sidebarCollapsed.value = !sidebarCollapsed.value;
  persistCollapsedPref();
}

function closeMobileDrawer() {
  mobileDrawerOpen.value = false;
}

let preloadTimer: number | undefined;

function cancelPreload() {
  window.clearTimeout(preloadTimer);
}

function schedulePreload(key: string) {
  cancelPreload();
  preloadTimer = window.setTimeout(() => emit("preload", key), 150);
}

function selectNav(key: string) {
  cancelPreload();
  emit("update:modelValue", key);
  closeMobileDrawer();
}

function goHomeFromSidebar() {
  emit("goHome");
  closeMobileDrawer();
}

function onKeydown(e: KeyboardEvent) {
  if (e.key === "Escape" && mobileDrawerOpen.value) closeMobileDrawer();
}

onMounted(() => {
  readCollapsedPref();
  syncViewport();
  syncSidebarWidthVar();
  window.addEventListener("resize", syncViewport);
  window.addEventListener("keydown", onKeydown);
});

watch([sidebarCompact, isMobile], () => {
  syncSidebarWidthVar();
});

watch(mobileDrawerOpen, (open) => {
  if (typeof document === "undefined") return;
  document.body.style.overflow = open && isMobile.value ? "hidden" : "";
});

onBeforeUnmount(() => {
  cancelPreload();
  window.removeEventListener("resize", syncViewport);
  window.removeEventListener("keydown", onKeydown);
  document.body.style.overflow = "";
  document.documentElement.style.removeProperty("--sidebar-width");
});
</script>

<template>
  <div
    class="admin"
    :class="{
      'admin--collapsed': sidebarCompact,
      'admin--cut-selection': appearance.selection === 'cut-owl' && !sidebarCompact,
      'admin--drawer-open': isMobile && mobileDrawerOpen,
      'admin--mobile': isMobile,
    }"
  >
    <div
      v-if="isMobile"
      class="sidebar-backdrop"
      :class="{ 'sidebar-backdrop--visible': mobileDrawerOpen }"
      aria-hidden="true"
      @click="closeMobileDrawer"
    />

    <aside class="sidebar" :data-admin-menu-size="appearance.size">
      <header class="sidebar__header">
        <!-- 点击 logo 展开/收缩侧栏（桌面端）；hover 显示自定义 tooltip 提示 -->
        <span
          class="sidebar__logo-wrap"
          :class="{ 'sidebar__logo-wrap--clickable': !isMobile }"
          @click="!isMobile && toggleSidebar()"
        >
          <img
            :src="sidebarCompact ? compactLogo : logo"
            alt="LitePan"
            class="sidebar__logo"
          />
          <span v-if="!isMobile" class="sidebar-logo-tip" role="tooltip">
            {{ sidebarCompact ? "展开侧栏" : "收缩侧栏" }}
          </span>
        </span>
      </header>

      <nav class="sidebar__nav" :aria-busy="navLoading">
        <template v-if="navLoading">
          <span v-for="index in 5" :key="`nav-skeleton-${index}`" class="nav-item nav-item--skeleton" aria-hidden="true">
            <span class="nav-skeleton nav-skeleton__icon" />
            <span class="nav-skeleton nav-skeleton__label" />
          </span>
        </template>
        <template v-else>
          <button
            v-for="item in nav"
            :key="item.key"
            type="button"
            class="nav-item"
            :class="{
              'nav-item--active': item.key === modelValue,
              'nav-item--locked': lockedKeys?.includes(item.key),
            }"
            :aria-current="item.key === modelValue ? 'page' : undefined"
            :disabled="lockedKeys?.includes(item.key)"
            @pointerenter="schedulePreload(item.key)"
            @pointerleave="cancelPreload"
            @focus="emit('preload', item.key)"
            @click="selectNav(item.key)"
          >
            <AdminNavIcon :name="item.icon" class="nav-item__icon" />
            <span class="nav-item__label">{{ item.label }}</span>
            <span
              v-if="appearance.selection === 'cut-owl' && item.key === modelValue &&
                !sidebarCompact && (!isMobile || mobileDrawerOpen)"
              class="admin-nav-arrows"
              aria-hidden="true"
            >
              <i>›</i><i>›</i><i>›</i>
            </span>
          </button>
          <button
            v-if="homeReturnMode === 'sidebar'"
            type="button"
            class="nav-item nav-item--home"
            @click="goHomeFromSidebar"
          >
            <AdminNavIcon name="home" class="nav-item__icon" />
            <span class="nav-item__label">返回首页</span>
          </button>
        </template>
      </nav>

      <footer class="sidebar__footer">
        <AdminAccountChip
          :compact="sidebarCompact"
          @logout="emit('logout')"
          @edit-menu="emit('edit-menu')"
        />
      </footer>
    </aside>

    <header class="global-chrome">
      <!-- 移动端：汉堡按钮打开抽屉（桌面端收缩入口移到侧栏边缘按钮） -->
      <button
        v-if="isMobile"
        type="button"
        class="sidebar-toggle"
        :class="{ 'sidebar-toggle--active': mobileDrawerOpen }"
        :aria-label="sidebarToggleLabel"
        :aria-expanded="mobileDrawerOpen"
        @click="toggleSidebar"
      >
        <SvgIcon :name="mobileDrawerOpen ? 'hand-close' : 'hand-menu'" :size="18" />
      </button>

      <div id="admin-chrome-tabs" class="global-chrome__tabs"></div>
      <div class="global-chrome__spacer" />
      <div id="admin-chrome-actions" class="global-chrome__actions"></div>
      <AdminGlobalActions
        :show-home-return="homeReturnMode === 'top_icon'"
        @go-home="emit('goHome')"
      />
      <Transition name="admin-loading-bar">
        <div v-if="pageLoadingVisible" class="global-loading-bar" aria-hidden="true">
          <span />
        </div>
      </Transition>
    </header>

    <main class="admin__body">
      <slot />
    </main>
  </div>
</template>

<style scoped>
.admin {
  --admin-chrome-h: 55px;
  --sidebar-width: 220px;
  display: grid;
  grid-template-columns: var(--sidebar-width) minmax(0, 1fr);
  grid-template-rows: var(--admin-chrome-h) minmax(0, 1fr);
  height: 100vh;
  overflow: hidden;
  background: var(--bg);
}

.admin--collapsed {
  --sidebar-width: 64px;
}

.admin--mobile {
  --sidebar-width: 0px;
  grid-template-columns: minmax(0, 1fr);
}

.sidebar-backdrop {
  display: none;
}

.sidebar {
  grid-column: 1;
  grid-row: 1 / -1;
  z-index: 120;
  position: relative;
  min-height: 0;
  display: flex;
  flex-direction: column;
  background: var(--admin-sidebar-bg);
  box-shadow: var(--admin-sidebar-shadow);
  color: #fff;
  border-right: 1px solid var(--admin-sidebar-border);
  border-top-right-radius: var(--radius-lg);
  transition: transform 0.28s ease, box-shadow 0.28s ease;
}

/* 点击 logo 展开/收缩侧栏（桌面端）；hover 显示自定义 tooltip */
.sidebar__header {
  position: relative;
}

.sidebar__logo-wrap {
  position: relative;
  display: flex;
  align-items: center;
  justify-content: center;
  height: 100%;
  width: 100%;
}

.sidebar__logo-wrap--clickable {
  cursor: pointer;
}

/* 自定义 tooltip：黑底白字，浮在 logo 下方、分割线上方（header 内），深浅色主题通用 */
.sidebar-logo-tip {
  position: absolute;
  top: calc(50% + 28px);
  left: 50%;
  transform: translateX(-50%);
  z-index: 220;
  padding: 3px 9px;
  border-radius: var(--radius-xs);
  background: #18181b;
  color: #fff;
  font-size: 11px;
  line-height: 1.35;
  white-space: nowrap;
  opacity: 0;
  pointer-events: none;
  transition: opacity 0.15s ease;
  box-shadow: 0 2px 8px rgba(15, 23, 42, 0.3);
}

.sidebar__logo-wrap:hover .sidebar-logo-tip,
.sidebar-logo-tip:focus-visible {
  opacity: 1;
}

.sidebar__header {
  flex-shrink: 0;
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  height: 98px;
  padding: 0;
  border-bottom: 1px solid rgba(255, 255, 255, 0.15);
}

.sidebar__logo {
  max-width: 128px;
  max-height: 52px;
  width: auto;
  height: auto;
  object-fit: contain;
  object-position: center;
  transition: max-width 0.2s ease, max-height 0.2s ease;
}

.sidebar__nav {
  flex: 1;
  min-height: 0;
  display: flex;
  flex-direction: column;
  gap: var(--admin-menu-gap);
  padding: 10px 16px 16px;
  overflow-x: hidden;
  overflow-y: auto;
  scrollbar-width: thin;
  scrollbar-color: rgba(255, 255, 255, 0.35) transparent;
}

.sidebar__nav::-webkit-scrollbar {
  width: 6px;
}

.sidebar__nav::-webkit-scrollbar-thumb {
  background: rgba(255, 255, 255, 0.3);
  border-radius: 4px;
}

.admin--cut-selection .sidebar {
  border-right: 0;
}

.admin--cut-selection .sidebar__nav {
  padding-inline-end: 0;
  scrollbar-width: none;
}

.admin--cut-selection .sidebar__nav::-webkit-scrollbar {
  display: none;
}

.sidebar__footer {
  flex-shrink: 0;
  padding: 16px;
  border-top: 1px solid var(--admin-footer-border);
}

.nav-item {
  position: relative;
  display: flex;
  flex: none;
  align-items: center;
  height: var(--admin-menu-row-height);
  padding: 0 20px;
  width: 100%;
  text-align: left;
  border: none;
  background: transparent;
  color: rgba(255, 255, 255, 0.85);
  border-radius: var(--radius-md);
  font-size: var(--admin-menu-font-size);
  font-weight: 500;
  transition: background-color 0.2s ease, color 0.2s ease, box-shadow 0.2s ease;
  cursor: pointer;
}

.nav-item:hover:not(.nav-item--active):not(:disabled) {
  background: var(--admin-nav-hover-bg);
  color: #fff;
}

.nav-item--active,
.nav-item--active:hover {
  background: var(--admin-nav-active-bg);
  color: var(--admin-nav-active-color);
  font-weight: 600;
  box-shadow: var(--admin-nav-active-shadow);
}

.admin--cut-selection .nav-item {
  border-radius: var(--radius-md) 0 0 var(--radius-md);
}

.admin--cut-selection .nav-item--active {
  padding-inline-end: 52px;
}

.nav-item--home {
  text-decoration: none;
  margin-top: 4px;
}

.nav-item--skeleton {
  pointer-events: none;
  cursor: default;
  gap: 24px;
}

.nav-skeleton {
  background: rgba(255, 255, 255, 0.18);
  border-radius: 5px;
  animation: nav-skeleton-pulse 1.35s ease-in-out infinite;
}

.nav-skeleton__icon {
  width: 18px;
  height: 18px;
  flex: none;
}

.nav-skeleton__label {
  width: 82px;
  height: 9px;
}

.admin--collapsed .nav-item--skeleton {
  justify-content: center;
  padding: 0;
  gap: 0;
}

.admin--collapsed .nav-skeleton__label {
  display: none;
}

@keyframes nav-skeleton-pulse {
  0%, 100% { opacity: 0.45; }
  50% { opacity: 0.95; }
}

.nav-item--locked,
.nav-item:disabled {
  opacity: 0.55;
  cursor: not-allowed;
}

.nav-item:disabled:hover {
  background: transparent;
  color: rgba(255, 255, 255, 0.85);
}

.nav-item__icon {
  margin-right: 24px;
  flex-shrink: 0;
}

.nav-item__label {
  min-width: 0;
  overflow: hidden;
  white-space: nowrap;
  text-overflow: ellipsis;
}

.admin--collapsed .sidebar__header {
  height: 98px;
  padding: 0;
}

.admin--collapsed .sidebar__logo {
  max-width: 28px;
  max-height: 34px;
}

.admin--collapsed .sidebar__nav {
  padding: 10px 8px 12px;
}

.admin--collapsed .sidebar__footer {
  padding: 8px;
}

.admin--collapsed .nav-item {
  justify-content: center;
  padding: 0;
}

.admin--collapsed .nav-item__icon {
  margin-right: 0;
}

.admin--collapsed .nav-item__label {
  display: none;
}

.sidebar-toggle {
  flex-shrink: 0;
  width: 36px;
  height: 36px;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  border: none;
  border-radius: var(--radius-sm);
  background: transparent;
  color: var(--text-muted);
  cursor: pointer;
  transition: var(--transition);
}

.sidebar-toggle:hover,
.sidebar-toggle--active {
  color: var(--brand);
  background: var(--surface-sunken);
}

.sidebar-toggle svg {
  width: 18px;
  height: 18px;
  stroke: currentColor;
  stroke-width: 2;
  fill: none;
  stroke-linecap: round;
  stroke-linejoin: round;
}

.global-chrome {
  grid-column: 1 / -1;
  grid-row: 1;
  position: relative;
  /* 顶栏（含铃铛下拉面板）必须高于内容区里 position+z-index 的元素（如账号卡片的菜单/色条 z-index:2），
     否则通知面板会被内容覆盖；sidebar(z:120) 与移动端遮罩(z:110) 仍在其上。 */
  z-index: 50;
  height: var(--admin-chrome-h);
  display: flex;
  align-items: center;
  gap: 10px;
  /* 顶栏左侧内边距对齐正文（24px） */
  padding-left: calc(var(--sidebar-width) + 24px);
  padding-right: 22px;
  background: var(--bg);
}

.global-chrome::after {
  content: "";
  position: absolute;
  right: 24px;
  bottom: 0;
  left: calc(var(--sidebar-width) + 24px);
  height: 1px;
  background: var(--border);
  pointer-events: none;
}

.global-chrome__spacer {
  flex: 1;
  min-width: 12px;
}

.global-chrome__tabs {
  display: flex;
  align-items: stretch;
  align-self: stretch;
  flex: 0 1 auto;
  min-width: 0;
  max-width: 62vw;
  overflow: hidden;
}

.global-chrome__tabs:empty {
  display: none;
}

.global-chrome__actions {
  display: flex;
  align-items: center;
  flex: 0 0 auto;
  min-width: 0;
}

.global-chrome__actions:empty {
  display: none;
}

.global-chrome__actions :deep(.tabbar__actions--header) {
  gap: 4px;
  padding-left: 0;
  border-left: 0;
}

.global-loading-bar {
  position: absolute;
  top: -1px;
  left: var(--sidebar-width);
  right: 0;
  height: 2px;
  overflow: hidden;
  pointer-events: none;
}

.global-loading-bar span {
  position: absolute;
  inset: 0;
  background: linear-gradient(
    90deg,
    transparent 0%,
    var(--brand-start) 45%,
    var(--brand-end) 55%,
    transparent 100%
  );
  transform: translateX(-100%);
  animation: admin-loading-slide 0.9s ease-in-out infinite;
}

.admin-loading-bar-enter-active,
.admin-loading-bar-leave-active {
  transition: opacity 0.16s ease;
}

.admin-loading-bar-enter-from,
.admin-loading-bar-leave-to {
  opacity: 0;
}

@keyframes admin-loading-slide {
  to {
    transform: translateX(100%);
  }
}

@media (prefers-reduced-motion: reduce) {
  .global-loading-bar span {
    animation: none;
    transform: none;
    background: var(--brand);
  }
}

.admin__body {
  grid-column: 2;
  grid-row: 2;
  min-height: 0;
  padding: 24px;
  overflow-x: clip;
  overflow-y: auto;
  background: var(--bg);
}

@media (max-width: 768px) {
  .sidebar-backdrop {
    display: block;
    position: fixed;
    inset: 0;
    z-index: 110;
    background: rgba(15, 23, 42, 0.35);
    opacity: 0;
    pointer-events: none;
    transition: opacity 0.22s ease;
  }

  .sidebar-backdrop--visible {
    opacity: 1;
    pointer-events: auto;
  }

  .sidebar {
    position: fixed;
    top: 0;
    left: 0;
    width: min(260px, 82vw);
    height: 100vh;
    transform: translateX(-100%);
    border-top-right-radius: 0;
  }

  .admin--drawer-open .sidebar {
    transform: translateX(0);
    box-shadow: 2px 0 16px rgba(15, 23, 42, 0.18);
  }

  .global-chrome {
    --admin-chrome-h: 42px;
    grid-column: 1;
    padding-left: 14px;
    padding-right: 14px;
  }

  .global-chrome::after {
    right: 14px;
    left: 14px;
  }

  .global-loading-bar {
    left: 0;
  }

  .admin__body {
    grid-column: 1;
    padding: 16px 14px calc(84px + env(safe-area-inset-bottom));
  }
}
</style>
