<script setup lang="ts">
import { computed, defineAsyncComponent, nextTick, onDeactivated, onMounted, onUnmounted, reactive, ref, watch, watchEffect } from "vue";
import { useRoute } from "vue-router";
import AppTabBar from "@/components/base/AppTabBar.vue";
import AdminSettingsDrawer from "@/components/admin/AdminSettingsDrawer.vue";
import SvgIcon from "@/components/icons/SvgIcon.vue";
import { useAdminPageLoader } from "@/composables/useAdminLoadingBar";
import { useSectionTabRoute } from "@/composables/useSectionTabRoute";
import { getAdminPageTabs } from "@/config/adminMenu";
import { useSettingsPageDirty } from "@/composables/useSettingsPageDirty";
import { readPanelSaving, type SettingsPanelExpose } from "@/composables/useSettingsForm";

const StrmScrapeSettings = defineAsyncComponent(() => import("@/components/admin/StrmScrapeSettings.vue"));

const props = defineProps<{ showStrmScrape: boolean }>();
const SCRAPE_TAB = "scrape";
const PROXY_TAB = "proxy";
const ENHANCED_TAB = "enhanced";
const BACKUP_TAB = "backup";
const tabs = computed(() => getAdminPageTabs("tools").filter((tab) => props.showStrmScrape || tab.key !== SCRAPE_TAB));

const settingsDrawerOpen = ref(false);
const enhancedSearchOpen = ref(false);
const enhancedSearchQuery = ref("");
const enhancedSearchInputEl = ref<HTMLInputElement | null>(null);
const enhancedSearchDockEl = ref<HTMLElement | null>(null);
const scrapeSettingsVisited = ref(false);
const scrapeSettingsRef = ref<SettingsPanelExpose | null>(null);
const scrapePanelDirty = ref(false);

watchEffect(() => {
  scrapePanelDirty.value = (scrapeSettingsRef.value as SettingsPanelExpose | null)?.isDirty?.() ?? false;
});

const settingsPageDirty = computed(() => settingsDrawerOpen.value && scrapePanelDirty.value);

function revertDrawerSettings() {
  scrapeSettingsRef.value?.revert?.();
}

const { confirmDiscardChanges } = useSettingsPageDirty(settingsPageDirty, revertDrawerSettings);

const route = useRoute();
const initialTab = String(route.query.tab ?? "") === PROXY_TAB ? ENHANCED_TAB : SCRAPE_TAB;
const { activeTab: requestedTab, setActiveTab } = useSectionTabRoute(
  initialTab,
  [SCRAPE_TAB, ENHANCED_TAB, BACKUP_TAB],
  {
    beforeTabChange: async () => {
      if (!settingsDrawerOpen.value) return true;
      const ok = await confirmDiscardChanges(() => scrapePanelDirty.value);
      if (!ok) return false;
      settingsDrawerOpen.value = false;
      return true;
    },
  },
);

const activeTab = computed(() =>
  !props.showStrmScrape && requestedTab.value === SCRAPE_TAB ? ENHANCED_TAB : requestedTab.value,
);
const toolPanel = useAdminPageLoader("tools", activeTab);
const StrmScrapePanel = toolPanel(() => import("@/components/admin/StrmScrapePanel.vue"));
const CloudToolsPanel = toolPanel(() => import("@/components/admin/CloudToolsPanel.vue"));
const BackupRestorePanel = toolPanel(() => import("@/components/admin/BackupRestorePanel.vue"));

// 重面板首次访问时才挂载，之后只隐藏不销毁，保留已加载状态。
// 但增强工具的搜索筛选不能跟着留下来：离开这个标签页就清掉，回来看到的是全部卡片。
const tabsVisited = reactive<Record<string, boolean>>({});
watch(
  activeTab,
  (tab) => {
    tabsVisited[tab] = true;
    if (tab !== ENHANCED_TAB) {
      enhancedSearchOpen.value = false;
      enhancedSearchQuery.value = "";
    }
  },
  { immediate: true },
);

const drawerSaving = computed(() => readPanelSaving(scrapeSettingsRef.value?.saving));
const isScrapeTab = computed(() => activeTab.value === SCRAPE_TAB);
const isEnhancedTab = computed(() => activeTab.value === ENHANCED_TAB);
const isBackupTab = computed(() => activeTab.value === BACKUP_TAB);

async function openEnhancedSearch() {
  enhancedSearchOpen.value = true;
  await nextTick();
  enhancedSearchInputEl.value?.focus();
}

async function clearEnhancedSearch() {
  enhancedSearchQuery.value = "";
  await nextTick();
  enhancedSearchInputEl.value?.focus();
}

function closeEnhancedSearch() {
  enhancedSearchOpen.value = false;
  enhancedSearchQuery.value = "";
}

function handleEnhancedSearchOutside(event: PointerEvent) {
  if (!enhancedSearchOpen.value) return;
  const target = event.target;
  if (target instanceof Node && enhancedSearchDockEl.value?.contains(target)) return;
  closeEnhancedSearch();
}

function handleEnhancedSearchFocusOut(event: FocusEvent) {
  if (!enhancedSearchOpen.value) return;
  const next = event.relatedTarget;
  if (next instanceof Node && enhancedSearchDockEl.value?.contains(next)) return;
  closeEnhancedSearch();
}

async function openScrapeSettings() {
  scrapeSettingsVisited.value = true;
  settingsDrawerOpen.value = true;
  await nextTick();
  if (scrapeSettingsRef.value && !scrapeSettingsRef.value.isDirty?.()) {
    await scrapeSettingsRef.value.reload?.();
  }
}

async function closeSettingsDrawer() {
  if (!(await confirmDiscardChanges(() => scrapePanelDirty.value))) return;
  settingsDrawerOpen.value = false;
}

onDeactivated(() => {
  enhancedSearchOpen.value = false;
  enhancedSearchQuery.value = "";
  if (!settingsDrawerOpen.value) return;
  if (scrapePanelDirty.value) revertDrawerSettings();
  settingsDrawerOpen.value = false;
});

onMounted(() => document.addEventListener("pointerdown", handleEnhancedSearchOutside, true));
onUnmounted(() => document.removeEventListener("pointerdown", handleEnhancedSearchOutside, true));

async function handleDrawerSave() {
  await scrapeSettingsRef.value?.save?.();
}
</script>

<template>
  <div class="settings">
    <AppTabBar :model-value="activeTab" :tabs="tabs" @update:model-value="setActiveTab">
      <template v-if="isEnhancedTab" #actions>
        <div
          ref="enhancedSearchDockEl"
          class="tool-search-dock"
          :class="{ 'tool-search-dock--open': enhancedSearchOpen }"
        >
          <button
            v-if="!enhancedSearchOpen"
            type="button"
            class="tool-search-dock__trigger"
            aria-label="搜索工具"
            title="搜索工具"
            @click="openEnhancedSearch"
          >
            <span class="tool-search-dock__glyph"><SvgIcon name="magnifying-glass" :size="15" /></span>
            <span class="tool-search-dock__label">搜索工具</span>
          </button>
          <div
            v-else
            class="tool-search-dock__field"
            role="search"
            @focusout="handleEnhancedSearchFocusOut"
          >
            <SvgIcon name="magnifying-glass" :size="16" />
            <input
              ref="enhancedSearchInputEl"
              v-model="enhancedSearchQuery"
              type="search"
              autocomplete="off"
              spellcheck="false"
              placeholder="搜索工具或插件…"
              aria-label="搜索工具或插件"
              @keydown.esc.stop.prevent="closeEnhancedSearch"
            />
            <button
              v-if="enhancedSearchQuery"
              type="button"
              class="tool-search-dock__clear"
              aria-label="清空搜索"
              @click="clearEnhancedSearch"
            >
              <SvgIcon name="xmark" :size="12" />
            </button>
            <button
              type="button"
              class="tool-search-dock__close"
              aria-label="收起搜索"
              @click="closeEnhancedSearch"
            >
              Esc
            </button>
          </div>
        </div>
      </template>
    </AppTabBar>

    <StrmScrapePanel
      v-if="showStrmScrape && tabsVisited[SCRAPE_TAB]"
      v-show="isScrapeTab"
      :active="isScrapeTab && route.query.page === 'tools'"
      @open-settings="openScrapeSettings"
    />
    <CloudToolsPanel
      v-if="tabsVisited[ENHANCED_TAB]"
      v-show="isEnhancedTab"
      :search-query="enhancedSearchQuery"
    />
    <BackupRestorePanel v-if="tabsVisited[BACKUP_TAB]" v-show="isBackupTab" />

    <AdminSettingsDrawer
      :open="settingsDrawerOpen"
      title="STRM 刮削设置"
      :saving="drawerSaving"
      :can-save="scrapePanelDirty"
      @close="closeSettingsDrawer"
      @cancel="closeSettingsDrawer"
      @save="handleDrawerSave"
    >
      <StrmScrapeSettings v-if="scrapeSettingsVisited" ref="scrapeSettingsRef" />
    </AdminSettingsDrawer>
  </div>
</template>

<style scoped>
.tool-search-dock {
  display: flex;
  align-items: center;
  flex: 0 0 auto;
  width: 116px;
  height: 36px;
  overflow: hidden;
  border: 1px solid color-mix(in srgb, var(--text-muted) 26%, transparent);
  border-radius: 999px;
  background: color-mix(in srgb, var(--text-muted) 4%, var(--bg));
  transition:
    width 0.3s cubic-bezier(0.22, 0.8, 0.22, 1),
    border-color 0.2s ease,
    background 0.2s ease;
}

.tool-search-dock:not(.tool-search-dock--open):hover {
  border-color: color-mix(in srgb, var(--text-muted) 40%, transparent);
  background: var(--surface-sunken);
}

.tool-search-dock--open {
  width: clamp(220px, 28vw, 328px);
  border-color: color-mix(in srgb, var(--text-muted) 38%, transparent);
  background: var(--bg);
}

.tool-search-dock--open:focus-within {
  border-color: color-mix(in srgb, var(--text-muted) 55%, transparent);
}

.tool-search-dock__trigger {
  display: flex;
  align-items: center;
  justify-content: center;
  gap: 7px;
  width: 100%;
  height: 100%;
  padding: 0 11px 0 7px;
  border: 0;
  border-radius: inherit;
  background: transparent;
  color: var(--text-muted);
  font: inherit;
  cursor: pointer;
}

.tool-search-dock__trigger:hover {
  color: var(--brand);
}

.tool-search-dock__glyph {
  display: grid;
  place-items: center;
  flex: none;
  width: 26px;
  height: 26px;
  border-radius: 50%;
  color: var(--brand);
  background: color-mix(in srgb, var(--brand) 12%, transparent);
}

.tool-search-dock__label {
  font-size: 13px;
  font-weight: 550;
  letter-spacing: 0.01em;
  white-space: nowrap;
}

.tool-search-dock__field {
  display: flex;
  align-items: center;
  gap: 8px;
  width: 100%;
  height: 100%;
  padding: 0 6px 0 12px;
  color: var(--text-muted);
  animation: tool-search-field-in 0.2s ease-out both;
}

.tool-search-dock__field > :deep(.lp-svg-icon) {
  flex: none;
  color: var(--brand);
}

.tool-search-dock__field input {
  flex: 1;
  min-width: 0;
  height: 100%;
  padding: 0;
  border: 0;
  outline: 0;
  background: transparent;
  color: var(--text);
  font: inherit;
  font-size: 13px;
}

.tool-search-dock__field input::placeholder {
  color: color-mix(in srgb, var(--text-muted) 82%, transparent);
}

.tool-search-dock__field input::-webkit-search-cancel-button,
.tool-search-dock__field input::-webkit-search-decoration {
  display: none;
}

.tool-search-dock__clear {
  display: grid;
  place-items: center;
  flex: none;
  width: 22px;
  height: 22px;
  padding: 0;
  border: 0;
  border-radius: 50%;
  background: var(--surface-sunken);
  color: var(--text-muted);
  cursor: pointer;
}

.tool-search-dock__clear:hover {
  background: var(--border-soft);
  color: var(--text);
}

.tool-search-dock__close {
  flex: none;
  height: 24px;
  padding: 0 7px;
  border: 1px solid var(--border-soft);
  border-radius: 7px;
  background: var(--surface-sunken);
  color: var(--text-muted);
  font: inherit;
  font-size: 10px;
  font-weight: 600;
  line-height: 1;
  cursor: pointer;
}

.tool-search-dock__close:hover {
  border-color: var(--border);
  color: var(--text);
}

.tool-search-dock__trigger:focus-visible,
.tool-search-dock__clear:focus-visible,
.tool-search-dock__close:focus-visible {
  outline: 2px solid var(--brand);
  outline-offset: 1px;
}

@keyframes tool-search-field-in {
  from {
    opacity: 0;
    transform: translateX(7px);
  }
  to {
    opacity: 1;
    transform: translateX(0);
  }
}

@media (prefers-reduced-motion: reduce) {
  .tool-search-dock {
    transition: none;
  }

  .tool-search-dock__field {
    animation: none;
  }
}

/* 小屏 topmenu 只保留 tabs；搜索入口在手机屏幕内隐藏。 */
@media (max-width: 768px) {
  .tool-search-dock {
    display: none;
  }
}
</style>
