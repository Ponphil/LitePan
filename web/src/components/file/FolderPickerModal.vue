<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from "vue";
import { filesApi } from "@/api/files";
import type { Account, BrowserFavoriteItem, FileItem } from "@/api/types";
import type { Crumb } from "@/stores/browser";
import AppModal from "@/components/base/AppModal.vue";
import DriverIcon from "@/components/driver/DriverIcon.vue";
import SvgIcon from "@/components/icons/SvgIcon.vue";
import FolderSelector from "./FolderSelector.vue";
import type { FolderSelection } from "./FolderSelector.vue";

const props = withDefaults(
  defineProps<{
    open: boolean;
    // 叠在另一层弹窗上时启用（例如插件界面里的文件选择）。
    nested?: boolean;
    title?: string;
    confirmText?: string;
    // 是否在左侧显示账号选择面板（跨盘场景）；关闭时使用固定 accountId。
    selectableAccount?: boolean;
    accountId?: number | null;
    accounts?: Account[];
    excludedFolderIds?: string[];
    allowCreateFolder?: boolean;
    showRefresh?: boolean;
    // 初始定位面包屑，仅对初始 accountId 生效。
    initialBreadcrumb?: Crumb[];
    initialPath?: string;
    rootAnchor?: { parentId: string; path: string; label?: string };
    multiSelect?: boolean;
    initialSelections?: FolderSelection[];
    initialLocationMode?: "preserve" | "root";
    selectionRestoreMode?: "preserve" | "reset";
    selectFile?: boolean;
    fileFilter?: "media" | "";
    // 供外部界面按账号加载目录；不传时沿用管理员文件 API。
    loader?: (accountId: number, parentId: string, opts?: { forceRefresh?: boolean }) => Promise<FileItem[]>;
  }>(),
  {
    nested: false,
    title: "选择目录",
    confirmText: "选择当前目录",
    selectableAccount: false,
    accountId: null,
    accounts: () => [],
    excludedFolderIds: () => [],
    allowCreateFolder: false,
    showRefresh: true,
    initialBreadcrumb: () => [],
    initialPath: "",
    rootAnchor: undefined,
    multiSelect: false,
    initialSelections: () => [],
    initialLocationMode: "preserve",
    selectionRestoreMode: "preserve",
    selectFile: false,
    fileFilter: "",
  },
);

const emit = defineEmits<{
  close: [];
  resolve: [payload: {
    accountId: number;
    accountName: string;
    parentId: string;
    path: string;
    dirs?: string[];
    selections?: FolderSelection[];
  }];
  "select-file": [payload: { accountId: number; accountName: string; file: FileItem; parentId: string; path: string }];
}>();

const selAccount = ref<number | null>(props.accountId);
const selectedItems = ref<FolderSelection[]>([]);
const favorites = ref<BrowserFavoriteItem[]>([]);
const favoritesLoading = ref(false);
const accountListRef = ref<HTMLElement | null>(null);
const accountListScrollable = ref(false);
const accountListAtTop = ref(true);
const accountListAtBottom = ref(true);
const compactAccountsQuery = window.matchMedia("(max-width: 640px)");
const compactAccounts = ref(compactAccountsQuery.matches);
let favoritesSeq = 0;
let accountScrollDelay: ReturnType<typeof setTimeout> | null = null;
let accountScrollRepeat: ReturnType<typeof setInterval> | null = null;

function revealSelectedAccount() {
  const list = accountListRef.value;
  const selected = list?.querySelector(".folder-picker__account.active");
  if (!compactAccounts.value || !list || !selected) return;
  const bounds = list.getBoundingClientRect();
  const item = selected.getBoundingClientRect();
  if (item.left >= bounds.left && item.right <= bounds.right) return;
  list.scrollTo({ left: list.scrollLeft + item.left - bounds.left, behavior: "instant" });
}

function updateAccountScrollState() {
  const el = accountListRef.value;
  if (!el) {
    accountListScrollable.value = false;
    accountListAtTop.value = true;
    accountListAtBottom.value = true;
    return;
  }
  const horizontal = compactAccounts.value;
  const maxScroll = horizontal
    ? Math.max(0, el.scrollWidth - el.clientWidth)
    : Math.max(0, el.scrollHeight - el.clientHeight);
  const offset = horizontal ? el.scrollLeft : el.scrollTop;
  accountListScrollable.value = maxScroll > 2;
  accountListAtTop.value = offset <= 2;
  accountListAtBottom.value = offset >= maxScroll - 2;
}

function scrollAccountList(direction: -1 | 1, smooth = true) {
  const el = accountListRef.value;
  if (!el) return;
  const horizontal = compactAccounts.value;
  el.scrollBy({
    ...(horizontal ? { left: direction * 180 } : { top: direction * 64 }),
    behavior: smooth ? "smooth" : "auto",
  });
}

function stopAccountScroll() {
  if (accountScrollDelay) clearTimeout(accountScrollDelay);
  if (accountScrollRepeat) clearInterval(accountScrollRepeat);
  accountScrollDelay = null;
  accountScrollRepeat = null;
}

function startAccountScroll(direction: -1 | 1) {
  stopAccountScroll();
  accountScrollDelay = setTimeout(() => {
    accountScrollRepeat = setInterval(() => {
      if ((direction < 0 && accountListAtTop.value) || (direction > 0 && accountListAtBottom.value)) {
        stopAccountScroll();
        return;
      }
      scrollAccountList(direction, false);
    }, 90);
  }, 360);
}

function initAccount() {
  if (props.accountId != null) {
    selAccount.value = props.accountId;
    return;
  }
  selAccount.value = props.accounts[0]?.id ?? null;
}

function initSelections() {
  selectedItems.value = props.multiSelect && props.selectionRestoreMode === "preserve"
    ? props.initialSelections.map((item) => ({
      ...item,
      ancestorIds: [...(item.ancestorIds ?? [])],
    }))
    : [];
}

function resetFavorites() {
  favorites.value = [];
  favoritesLoading.value = false;
}

const effectiveInitialBreadcrumb = computed(() =>
  props.initialLocationMode === "root" ? [] : props.initialBreadcrumb,
);

const effectiveInitialPath = computed(() =>
  props.initialLocationMode === "root" ? "" : props.initialPath,
);

const effectiveRootAnchor = computed(() =>
  props.initialLocationMode === "root" ? undefined : props.rootAnchor,
);

watch(
  () => props.open,
  (open) => {
    if (open) {
      initAccount();
      initSelections();
      void nextTick(() => {
        revealSelectedAccount();
        updateAccountScrollState();
      });
      return;
    }
    favoritesSeq += 1;
    resetFavorites();
  },
  { immediate: true },
);

watch(
  () => props.accounts.length,
  () => void nextTick(updateAccountScrollState),
);

function syncCompactAccounts() {
  compactAccounts.value = compactAccountsQuery.matches;
  updateAccountScrollState();
}

onMounted(() => {
  syncCompactAccounts();
  window.addEventListener("resize", syncCompactAccounts);
  compactAccountsQuery.addEventListener("change", syncCompactAccounts);
});
onBeforeUnmount(() => {
  stopAccountScroll();
  window.removeEventListener("resize", syncCompactAccounts);
  compactAccountsQuery.removeEventListener("change", syncCompactAccounts);
});

watch(
  () => [props.open, selAccount.value] as const,
  ([open, accountId]) => {
    if (!open) return;
    void loadFavorites(accountId);
  },
  { immediate: true },
);

const accountName = computed(
  () => props.accounts.find((a) => a.id === selAccount.value)?.name ?? "账号",
);

function accountDriverLabel(account: Account) {
  return account.driver_card_name?.trim() || account.driver_type;
}

function selectAccount(accountId: number) {
  if (selAccount.value === accountId) return;
  selAccount.value = accountId;
  selectedItems.value = [];
}

async function loadFavorites(accountId: number | null) {
  const requestSeq = ++favoritesSeq;
  if (accountId == null) {
    resetFavorites();
    return;
  }
  favoritesLoading.value = true;
  try {
    const data = await filesApi.getFavorites(accountId);
    if (requestSeq !== favoritesSeq || !props.open || selAccount.value !== accountId) return;
    favorites.value = data.items;
  } catch {
    if (requestSeq !== favoritesSeq || !props.open || selAccount.value !== accountId) return;
    favorites.value = [];
  } finally {
    if (requestSeq === favoritesSeq) {
      favoritesLoading.value = false;
    }
  }
}

function onResolve(folder: {
  accountId: number;
  parentId: string;
  path: string;
  dirs?: string[];
  selections?: FolderSelection[];
}) {
  emit("resolve", { ...folder, accountName: accountName.value });
}

function onSelectFile(payload: { accountId: number; file: FileItem; parentId: string; path: string }) {
  emit("select-file", { ...payload, accountName: accountName.value });
}

const selectorLoader = computed(() => {
  const loader = props.loader;
  if (!loader) return undefined;
  return (parentId: string, opts?: { forceRefresh?: boolean }) => {
    if (selAccount.value == null) return Promise.resolve([]);
    return loader(selAccount.value, parentId, opts);
  };
});
</script>

<template>
  <AppModal :open="open" bare :nested="nested" @close="emit('close')">
    <div class="folder-picker" :class="{ 'folder-picker--accounts': selectableAccount }">
      <button
        v-if="selectableAccount && compactAccounts"
        type="button"
        class="folder-picker__close"
        title="关闭"
        aria-label="关闭"
        @click="emit('close')"
      >
        <SvgIcon name="xmark" :size="14" />
      </button>
      <aside v-if="selectableAccount" class="folder-picker__accounts">
        <div class="folder-picker__accounts-head">
          <div class="folder-picker__accounts-title">选择账号</div>
          <div v-if="accountListScrollable" class="folder-picker__accounts-scroll-actions" aria-label="滚动账号列表">
            <button
              type="button"
              class="folder-picker__accounts-scroll-btn folder-picker__accounts-scroll-btn--up"
              aria-label="上一个账号"
              :disabled="accountListAtTop"
              @click="scrollAccountList(-1)"
              @pointerdown="startAccountScroll(-1)"
              @pointerup="stopAccountScroll"
              @pointercancel="stopAccountScroll"
              @pointerleave="stopAccountScroll"
            >
              <svg viewBox="0 0 24 24" aria-hidden="true">
                <path d="m6 9 6 6 6-6" />
              </svg>
            </button>
            <button
              type="button"
              class="folder-picker__accounts-scroll-btn folder-picker__accounts-scroll-btn--down"
              aria-label="下一个账号"
              :disabled="accountListAtBottom"
              @click="scrollAccountList(1)"
              @pointerdown="startAccountScroll(1)"
              @pointerup="stopAccountScroll"
              @pointercancel="stopAccountScroll"
              @pointerleave="stopAccountScroll"
            >
              <svg viewBox="0 0 24 24" aria-hidden="true">
                <path d="m6 9 6 6 6-6" />
              </svg>
            </button>
          </div>
        </div>
        <div
          ref="accountListRef"
          class="folder-picker__accounts-list"
          :class="{ 'is-scrollable': accountListScrollable }"
          @scroll.passive="updateAccountScrollState"
        >
          <div v-if="!accounts.length" class="folder-picker__accounts-empty">
            没有可用账号<br />请先到「存储管理」添加
          </div>
          <button
            v-for="a in accounts"
            :key="a.id"
            type="button"
            class="folder-picker__account"
            :class="{ active: a.id === selAccount }"
            @click="selectAccount(a.id)"
          >
            <DriverIcon
              :name="accountDriverLabel(a)"
              :color="a.driver_card_color"
              :logo="a.driver_card_logo"
              :size="26"
            />
            <span class="folder-picker__account-body">
              <span class="folder-picker__account-name">{{ a.name }}</span>
              <span class="folder-picker__account-sub">{{ accountDriverLabel(a) }}</span>
            </span>
          </button>
        </div>
      </aside>

      <div class="folder-picker__main">
        <FolderSelector
          v-if="selAccount != null"
          :key="selAccount"
          :account-id="selAccount"
          :title="title"
          :confirm-text="confirmText"
          :show-close="!selectableAccount || !compactAccounts"
          :excluded-folder-ids="excludedFolderIds"
          :allow-create-folder="allowCreateFolder"
          :show-refresh="showRefresh"
          :initial-breadcrumb="selAccount === accountId ? effectiveInitialBreadcrumb : []"
          :initial-path="selAccount === accountId ? effectiveInitialPath : ''"
          :root-anchor="selAccount === accountId ? effectiveRootAnchor : undefined"
          :multi-select="multiSelect"
          :selected-items="multiSelect ? selectedItems : undefined"
          :favorites="favorites"
          :favorites-loading="favoritesLoading"
          :select-file="selectFile"
          :file-filter="fileFilter"
          :loader="selectorLoader"
          @update:selected-items="selectedItems = $event"
          @resolve="onResolve"
          @select-file="onSelectFile"
          @cancel="emit('close')"
        />
        <div v-else class="folder-picker__placeholder">请选择左侧账号</div>
      </div>
    </div>
  </AppModal>
</template>

<style scoped>
.folder-picker {
  display: flex;
  width: min(90vw, 680px);
  height: min(86vh, 570px);
  min-height: 0;
  position: relative;
}
.folder-picker--accounts {
  width: min(94vw, 900px);
}

.folder-picker__close {
  position: absolute;
  top: 14px;
  right: 14px;
  z-index: 4;
  width: 30px;
  height: 30px;
  display: grid;
  place-items: center;
  padding: 0;
  border: 0;
  border-radius: var(--radius-sm);
  background: transparent;
  color: var(--text-muted);
  cursor: pointer;
}
.folder-picker__close:hover {
  background: var(--surface-sunken);
  color: var(--text);
}

.folder-picker__accounts {
  width: 220px;
  flex: 0 0 auto;
  display: flex;
  flex-direction: column;
  min-height: 0;
  padding: 18px 12px 18px 18px;
  border-right: 1px solid var(--border);
}
.folder-picker__accounts-head {
  min-height: 30px;
  padding: 0 6px 8px;
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
}
.folder-picker__accounts-title {
  font-size: 13px;
  font-weight: 600;
  color: var(--text-muted);
}
.folder-picker__accounts-scroll-actions {
  display: inline-flex;
  align-items: center;
  gap: 1px;
}
.folder-picker__accounts-scroll-btn {
  width: 20px;
  height: 20px;
  padding: 0;
  border: none;
  border-radius: var(--radius-xs);
  background: transparent;
  color: var(--text-muted);
  display: inline-grid;
  place-items: center;
  cursor: pointer;
  transition: color 0.15s ease, background 0.15s ease;
  user-select: none;
  -webkit-user-select: none;
  touch-action: none;
}
.folder-picker__accounts-scroll-btn svg {
  width: 13px;
  height: 13px;
  fill: none;
  stroke: currentColor;
  stroke-width: 2;
  stroke-linecap: round;
  stroke-linejoin: round;
}
.folder-picker__accounts-scroll-btn--up svg {
  transform: rotate(180deg);
}
.folder-picker__accounts-scroll-btn:hover:not(:disabled) {
  background: var(--surface-hover);
  color: var(--brand);
}
.folder-picker__accounts-scroll-btn:disabled {
  opacity: 0.28;
  cursor: default;
}
.folder-picker__accounts-list {
  flex: 1;
  min-height: 0;
  overflow-x: hidden;
  overflow-y: auto;
  display: flex;
  flex-direction: column;
  gap: 4px;
  padding: 6px 0;
  scrollbar-width: none;
  -ms-overflow-style: none;
}
.folder-picker__accounts-list.is-scrollable {
  -webkit-mask-image: linear-gradient(
    to bottom,
    transparent 0,
    #000 8px,
    #000 calc(100% - 8px),
    transparent 100%
  );
  mask-image: linear-gradient(
    to bottom,
    transparent 0,
    #000 8px,
    #000 calc(100% - 8px),
    transparent 100%
  );
}
.folder-picker__accounts-list::-webkit-scrollbar {
  display: none;
}
.folder-picker__account {
  width: 100%;
  display: flex;
  flex-direction: row;
  align-items: center;
  gap: 10px;
  padding: 10px 12px;
  border: 1px solid transparent;
  border-radius: var(--radius-md);
  background: transparent;
  cursor: pointer;
  text-align: left;
  transition: background 0.15s ease, border-color 0.15s ease;
}
.folder-picker__account-body {
  min-width: 0;
  flex: 1;
  display: flex;
  flex-direction: column;
  gap: 2px;
}
.folder-picker__account:hover {
  background: var(--surface-sunken);
}
.folder-picker__account.active {
  background: var(--info-soft);
  border-color: transparent;
  box-shadow: none;
}
.folder-picker__account-name {
  font-weight: 600;
  color: var(--text);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.folder-picker__account.active .folder-picker__account-name {
  color: var(--brand);
}
.folder-picker__account-sub {
  font-size: 12px;
  color: var(--text-muted);
}
.folder-picker__accounts-empty {
  padding: 22px 14px;
  text-align: center;
  color: var(--text-muted);
  font-size: 13px;
  line-height: 1.7;
}

.folder-picker__main {
  flex: 1;
  min-width: 0;
  display: flex;
  flex-direction: column;
  min-height: 0;
}
.folder-picker__placeholder {
  margin: auto;
  color: var(--text-muted);
  font-size: 13px;
}

@media (max-width: 640px) {
  .folder-picker,
  .folder-picker--accounts {
    flex-direction: column;
    width: 94vw;
  }
  .folder-picker__accounts {
    width: 100%;
    border-right: none;
    border-bottom: 1px solid var(--border);
    max-height: none;
    padding: 10px 12px 8px;
  }
  .folder-picker__accounts-head {
    display: grid;
    grid-template-columns: 1fr auto 1fr;
    align-items: center;
    gap: 8px;
    padding: 0 42px 6px 4px;
  }
  .folder-picker__accounts-title { width: auto; text-align: left; }
  .folder-picker__accounts-scroll-actions {
    grid-column: 2;
    gap: 10px;
    margin: 0 auto;
  }
  .folder-picker__accounts-scroll-btn {
    width: 32px;
    height: 32px;
  }
  .folder-picker__accounts-scroll-btn svg {
    width: 14px;
    height: 14px;
  }
  .folder-picker__close {
    width: 28px;
    height: 28px;
  }
  .folder-picker__accounts-scroll-btn--up svg { transform: rotate(90deg); }
  .folder-picker__accounts-scroll-btn--down svg { transform: rotate(-90deg); }
  .folder-picker__accounts-list {
    min-height: 54px;
    flex-direction: row;
    overflow-x: auto;
    overflow-y: hidden;
    gap: 6px;
    padding: 2px 2px 4px;
    scroll-snap-type: x proximity;
    scroll-behavior: smooth;
    overscroll-behavior-x: contain;
    touch-action: pan-x;
    -webkit-overflow-scrolling: touch;
  }
  .folder-picker__accounts-list.is-scrollable {
    /* 横向账号条不需要桌面端的上下渐隐，否则选中卡片边缘会像被虚化。 */
    -webkit-mask-image: none;
    mask-image: none;
  }
  .folder-picker__account {
    width: auto;
    min-width: 168px;
    max-width: 250px;
    flex: 0 0 auto;
    padding: 8px 11px;
    scroll-snap-align: start;
  }
  .folder-picker__close { top: 9px; right: 9px; }
}
</style>
