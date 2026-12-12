<script setup lang="ts">
import { computed, nextTick, onDeactivated, onMounted, onUnmounted, ref, watch } from "vue";
import { useRoute, useRouter } from "vue-router";
import { getApiErrorMessage } from "@/api/client";
import {
  searchMediaOrganizeTmdb,
  type MediaOrganizeTmdbSearchHit,
} from "@/api/mediaOrganize";
import { fetchStrmTasks, type StrmTask } from "@/api/strm";
import {
  fetchStrmScrapeItems,
  fetchStrmScrapeFeatured,
  fetchStrmScrapeWorkDetail,
  fetchStrmScrapeScope,
  fetchStrmScrapeProgress,
  refreshStrmScrapeIndex,
  rematchStrmScrapeItem,
  rescrapeStrmScrapeItem,
  markStrmScrapeNormal,
  runStrmScrape,
  saveStrmScrapeScope,
  stopStrmScrape,
  type StrmScrapeItem,
  type StrmScrapeFeaturedWork,
  type StrmScrapeWorkDetail,
  type StrmScrapeItemListQuery,
  type StrmScrapeItemListResult,
  type StrmScrapeItemListSort,
  type StrmScrapeItemListStats,
  type StrmScrapeItemStatus,
  type StrmScrapeProgress,
} from "@/api/strmScrape";
import AdminEmptyState from "@/components/admin/AdminEmptyState.vue";
import AdminSettingsDrawer from "@/components/admin/AdminSettingsDrawer.vue";
import StrmScrapeScopePicker from "@/components/admin/StrmScrapeScopePicker.vue";
import StrmScrapeWorkDetailView from "@/components/admin/StrmScrapeWorkDetail.vue";
import ScrapeNamingTips from "@/components/admin/ScrapeNamingTips.vue";
import AppButton from "@/components/base/AppButton.vue";
import AppDropdown from "@/components/base/AppDropdown.vue";
import AppInput from "@/components/base/AppInput.vue";
import AppModal from "@/components/base/AppModal.vue";
import AppSelect from "@/components/base/AppSelect.vue";
import BusySpinner from "@/components/base/BusySpinner.vue";
import { useAdminPageLoading } from "@/composables/useAdminLoadingBar";
import { useConditionalPolling } from "@/composables/useConditionalPolling";
import { confirm } from "@/composables/useConfirm";
import { useVirtualPosterWall } from "@/composables/useVirtualPosterWall";
import { toast } from "@/composables/useToast";
import {
  hitId,
  hitKey,
  hitMediaType,
  hitPosterURL,
  hitTitle,
  hitTypeLabel,
  hitYear,
} from "@/utils/tmdbHit";
import SvgIcon from "@/components/icons/SvgIcon.vue";

const props = defineProps<{ active: boolean }>();
const emit = defineEmits<{ "open-settings": []; "detail-change": [open: boolean] }>();

const route = useRoute();
const router = useRouter();

type FilterKey = "all" | StrmScrapeItemStatus;
type TypeFilter = "all" | "movie" | "tv";
type SortKey = StrmScrapeItemListSort;

const SORT_STORAGE_KEY = "litepan:strm-scrape:sort";
const SORT_KEYS: SortKey[] = ["title_asc", "year_desc", "year_asc", "added_desc", "added_asc"];
const PAGE_LIMIT = 120;
const MAX_RELOAD_LIMIT = 200;

function emptyStats(): StrmScrapeItemListStats {
  return { total: 0, ok: 0, miss: 0, doubt: 0 };
}

function loadSavedSortKey(): SortKey {
  try {
    const raw = localStorage.getItem(SORT_STORAGE_KEY);
    if (raw && (SORT_KEYS as string[]).includes(raw)) return raw as SortKey;
  } catch {}
  return "added_desc";
}

function saveSortKey(key: SortKey) {
  try {
    localStorage.setItem(SORT_STORAGE_KEY, key);
  } catch {}
}

const tasks = ref<StrmTask[]>([]);
const selectedTaskId = ref<number | null>(null);
const scopeOpen = ref(false);
const scopeLoading = ref(false);
const excludedScopeDirs = ref<string[]>([]);
const items = ref<StrmScrapeItem[]>([]);
const stats = ref<StrmScrapeItemListStats>(emptyStats());
const totalMatched = ref(0);
const hasMore = ref(false);
let loadItemsSeq = 0;
let loadMoreObserver: IntersectionObserver | null = null;
const loading = ref(false);
useAdminPageLoading("tools", loading);
const refreshing = ref(false);
const loadingMore = ref(false);
const booted = ref(false);
const filter = ref<FilterKey>("all");
const typeFilter = ref<TypeFilter>("all");
const updatingOnly = ref(false);
const sortKey = ref<SortKey>(loadSavedSortKey());
const keyword = ref("");
const featured = ref<StrmScrapeFeaturedWork[]>([]);
const featuredLoading = ref(false);
const featuredIndex = ref(0);
const currentFeatured = computed(() => featured.value[featuredIndex.value]);
let loadedFeaturedTaskId: number | null = null;
let featuredRequest = 0;
const detailItem = ref<StrmScrapeItem | null>(null);
const detail = ref<StrmScrapeWorkDetail | null>(null);
const detailOpen = ref(false);
const detailPushedEntry = ref(false);
const restoreFocusOnRouteClose = ref(false);
let pendingWorkId = "";
watch(detailOpen, (open) => emit("detail-change", open));
const detailView = ref<InstanceType<typeof StrmScrapeWorkDetailView> | null>(null);
const detailLoading = ref(false);
const detailError = ref("");
let detailRequest = 0;
let opener: HTMLElement | null = null;
const progress = ref<StrmScrapeProgress | null>(null);
const loadMoreSentinelEl = ref<HTMLElement | null>(null);

const matchOpen = ref(false);
const matchItem = ref<StrmScrapeItem | null>(null);
const matchQuery = ref("");
const matchSearchType = ref<"auto" | "movie" | "tv">("auto");
const matchSearching = ref(false);
const matchApplying = ref(false);
const candidates = ref<MediaOrganizeTmdbSearchHit[]>([]);
const selectedCandidateKey = ref("");
const previewPosterURL = ref("");
const previewPosterTitle = ref("");

const taskOptions = computed(() =>
  tasks.value.map((t) => ({
    value: String(t.id),
    label: t.name || `任务 #${t.id}`,
  })),
);
const selectedTask = computed(() =>
  tasks.value.find((t) => Number(t.id) === Number(selectedTaskId.value)) || null,
);
const scopeLabel = computed(() =>
  excludedScopeDirs.value.length ? `目录 · 排除 ${excludedScopeDirs.value.length}` : "全部目录",
);

async function loadScope() {
  const taskId = selectedTaskId.value;
  excludedScopeDirs.value = [];
  if (!taskId) return;
  try {
    const data = await fetchStrmScrapeScope(taskId);
    if (selectedTaskId.value === taskId) excludedScopeDirs.value = data.excluded_dirs ?? [];
  } catch (e) {
    toast.error(getApiErrorMessage(e, "读取刮削范围失败"));
  }
}

async function saveScope(dirs: string[]) {
  const taskId = selectedTaskId.value;
  if (!taskId || scopeLoading.value) return;
  scopeLoading.value = true;
  try {
    const data = await saveStrmScrapeScope(taskId, dirs);
    excludedScopeDirs.value = data.excluded_dirs ?? [];
    scopeOpen.value = false;
    await loadItems({ reloadFeatured: true });
    toast.success("刮削范围已保存");
  } catch (e) {
    toast.error(getApiErrorMessage(e, "保存刮削范围失败"));
  } finally {
    scopeLoading.value = false;
  }
}

const sortOptions: { value: SortKey; label: string }[] = [
  { value: "added_desc", label: "添加时间 · 新→旧" },
  { value: "added_asc", label: "添加时间 · 旧→新" },
  { value: "year_desc", label: "上映年份 · 新→旧" },
  { value: "year_asc", label: "上映年份 · 旧→新" },
  { value: "title_asc", label: "标题 A→Z" },
];

const matchTypeOptions = [
  { value: "auto", label: "全部" },
  { value: "movie", label: "电影" },
  { value: "tv", label: "剧集" },
];

const sortMenuOpen = ref(false);
const namingTipOpen = ref(false);
const mobileFilterOpen = ref(false);
const mobileMoreOpen = ref(false);
const mobileNamingTipOpen = ref(false);
const searchOpen = ref(false);
const searchInputEl = ref<HTMLInputElement | null>(null);
const currentSortLabel = computed(
  () => sortOptions.find((o) => o.value === sortKey.value)?.label ?? "排序",
);
const mobileFilterActive = computed(
  () => typeFilter.value !== "all" || filter.value !== "all" || updatingOnly.value,
);
const currentListQuery = computed<StrmScrapeItemListQuery>(() => ({
  keyword: keyword.value.trim(),
  status: filter.value === "all" ? "" : filter.value,
  media_type: typeFilter.value === "all" ? "" : typeFilter.value,
  tv_state: updatingOnly.value ? "updating" : "",
  sort: sortKey.value,
}));
const currentListQueryKey = computed(() =>
  JSON.stringify({
    task_id: selectedTaskId.value ?? 0,
    ...currentListQuery.value,
  }),
);
const hasActiveFilters = computed(
  () =>
    Boolean(
      currentListQuery.value.keyword ||
        currentListQuery.value.status ||
        currentListQuery.value.media_type ||
        currentListQuery.value.tv_state,
    ),
);

function applySort(key: SortKey) {
  sortKey.value = key;
  saveSortKey(key);
  sortMenuOpen.value = false;
}

async function toggleSearch() {
  searchOpen.value = !searchOpen.value;
  if (searchOpen.value) {
    await nextTick();
    searchInputEl.value?.focus();
  } else {
    keyword.value = "";
  }
}

const statusOptions = [
  { value: "all", label: "全部状态" },
  { value: "ok", label: "已刮削" },
  { value: "doubt", label: "匹配存疑" },
  { value: "miss", label: "待刮削" },
] satisfies { value: FilterKey; label: string }[];

const typeOptions = [
  { value: "all", label: "全部类型" },
  { value: "movie", label: "电影" },
  { value: "tv", label: "剧集" },
] as const;

function applyType(value: TypeFilter) {
  updatingOnly.value = false;
  typeFilter.value = value;
}

function toggleUpdating() {
  typeFilter.value = "tv";
  updatingOnly.value = !updatingOnly.value;
}

function selectTask(value: string | number | boolean) {
  const id = Number(value) || null;
  selectedTaskId.value = id;
  const query = { ...route.query };
  if (id) query.scrape_task = String(id);
  else delete query.scrape_task;
  delete query.work;
  void router.replace({ query });
}

function selectType(value: string | number | boolean) {
  applyType(String(value) as TypeFilter);
}

function selectStatus(value: string | number | boolean) {
  filter.value = String(value) as FilterKey;
}

async function loadFeatured(taskId: number, preferLatest = false) {
  const seq = ++featuredRequest;
  featuredLoading.value = true;
  if (stats.value.ok === 0) {
    featured.value = [];
    featuredIndex.value = 0;
    loadedFeaturedTaskId = taskId;
    featuredLoading.value = false;
    return;
  }
  try {
    const result = await fetchStrmScrapeFeatured(taskId);
    if (seq !== featuredRequest || selectedTaskId.value !== taskId) return;
    const previousId = preferLatest ? null : currentFeatured.value?.item.id;
    featured.value = result;
    // 刮削完成/重建索引时回到最新一项，避免保留旧作品导致看不到“最近入库”变化。
    featuredIndex.value = preferLatest
      ? 0
      : Math.max(0, result.findIndex(({ item }) => item.id === previousId));
    loadedFeaturedTaskId = taskId;
  } catch {
    if (seq !== featuredRequest || selectedTaskId.value !== taskId) return;
    featured.value = [];
    featuredIndex.value = 0;
  } finally {
    if (seq === featuredRequest) featuredLoading.value = false;
  }
}

function moveFeatured(step: number) {
  const count = featured.value.length;
  if (count > 1) featuredIndex.value = (featuredIndex.value + step + count) % count;
}

async function loadWorkDetail(season?: number) {
  const taskId = selectedTaskId.value;
  const itemId = detailItem.value?.id;
  if (!detailOpen.value || !taskId || !itemId) return;
  const seq = ++detailRequest;
  detailLoading.value = true;
  detailError.value = "";
  try {
    const result = await fetchStrmScrapeWorkDetail(taskId, itemId, season);
    if (seq === detailRequest) detail.value = result;
  } catch (err) {
    if (seq === detailRequest) detailError.value = getApiErrorMessage(err, "读取作品资料失败");
  } finally {
    if (seq === detailRequest) detailLoading.value = false;
  }
}

function showWorkLocal(item: StrmScrapeItem) {
  detail.value = null;
  detailItem.value = item;
  detailOpen.value = true;
  void loadWorkDetail();
  void nextTick(() => detailView.value?.focusTitle());
}

function openWork(item: StrmScrapeItem, event: MouseEvent) {
  opener = event.currentTarget instanceof HTMLElement ? event.currentTarget : null;
  showWorkLocal(item);
  const taskId = selectedTaskId.value;
  if (!taskId) return;
  detailPushedEntry.value = true;
  void router.push({
    query: {
      ...route.query,
      scrape_task: String(taskId),
      work: String(item.id),
    },
  });
}

function closeWorkLocal(restoreFocus = true) {
  if (!detailOpen.value) return;
  detailRequest += 1;
  detailOpen.value = false;
  closeRematch();
  const focusTarget = opener;
  opener = null;
  if (restoreFocus && focusTarget) {
    void nextTick(() => {
      if (!detailOpen.value) focusTarget.focus({ preventScroll: true });
    });
  }
}

function queryWithoutWork() {
  const query = { ...route.query };
  delete query.work;
  return query;
}

async function clearWorkQuery() {
  if (!route.query.work) return;
  await router.replace({ query: queryWithoutWork() });
}

async function requestCloseWork(restoreFocus = true) {
  if (!detailOpen.value) return;
  const workId = String(route.query.work ?? "");
  if (workId && detailPushedEntry.value) {
    restoreFocusOnRouteClose.value = restoreFocus;
    detailPushedEntry.value = false;
    await router.back();
    return;
  }
  closeWorkLocal(restoreFocus);
  await clearWorkQuery();
}

async function applyWorkFromRoute() {
  const workId = String(route.query.work ?? "");
  if (!workId) {
    if (detailOpen.value) closeWorkLocal(restoreFocusOnRouteClose.value);
    restoreFocusOnRouteClose.value = false;
    detailPushedEntry.value = false;
    pendingWorkId = "";
    return;
  }

  const routeTaskId = Number(route.query.scrape_task ?? 0);
  if (routeTaskId && selectedTaskId.value !== routeTaskId) {
    if (tasks.value.some((task) => Number(task.id) === routeTaskId)) {
      pendingWorkId = workId;
      selectedTaskId.value = routeTaskId;
    } else {
      pendingWorkId = "";
      await clearWorkQuery();
    }
    return;
  }

  const item = items.value.find((entry) => String(entry.id) === workId);
  if (!item) {
    if (loading.value) {
      pendingWorkId = workId;
      return;
    }
    if (selectedTaskId.value && !items.value.length) {
      pendingWorkId = workId;
      const loaded = await loadItems();
      if (!loaded) return;
      pendingWorkId = "";
      await applyWorkFromRoute();
      return;
    }
    pendingWorkId = "";
    toast.error("作品不在当前海报墙中，已返回");
    await clearWorkQuery();
    return;
  }

  pendingWorkId = "";
  if (detailOpen.value && detailItem.value?.id === item.id) return;
  showWorkLocal(item);
}

function clearClosedWork() {
  if (detailOpen.value) return;
  detailItem.value = null;
  detail.value = null;
}

function hideBrokenImage(event: Event) {
  (event.target as HTMLImageElement).hidden = true;
}

const totalCount = computed(() => stats.value.total);
const loadedCount = computed(() => items.value.length);
const running = computed(() => Boolean(progress.value?.running));
const markingNormalId = ref("");
const rescrapingId = ref("");

const {
  rootEl: wallRootEl,
  measure: measureWall,
  resetScroll: resetWallScroll,
  totalHeight: wallTotalHeight,
  offsetY: wallOffsetY,
  visibleItems: wallVisibleItems,
  gridStyle: wallGridStyle,
} = useVirtualPosterWall(items);

function setWallRootEl(el: unknown) {
  wallRootEl.value = el instanceof HTMLElement ? el : null;
}

function clearItemList() {
  items.value = [];
  stats.value = emptyStats();
  totalMatched.value = 0;
  hasMore.value = false;
}

function currentFetchLimit(preserveLoaded = false) {
  if (!preserveLoaded) return PAGE_LIMIT;
  return Math.min(Math.max(items.value.length || PAGE_LIMIT, PAGE_LIMIT), MAX_RELOAD_LIMIT);
}

function buildListQuery(offset: number, limit: number): StrmScrapeItemListQuery {
  return {
    ...currentListQuery.value,
    offset,
    limit,
  };
}

function applyListResult(data: StrmScrapeItemListResult, append: boolean) {
  const nextItems = Array.isArray(data.items) ? data.items : [];
  items.value = append ? items.value.concat(nextItems) : nextItems;
  totalMatched.value = Number(data.total || 0);
  hasMore.value = Boolean(data.has_more);
  stats.value = data.stats ? { ...emptyStats(), ...data.stats } : emptyStats();
}

function replaceItem(updated: StrmScrapeItem) {
  if (detailItem.value?.id === updated.id) {
    detailItem.value = updated;
    void loadWorkDetail(detail.value?.season);
  }
  featured.value = featured.value.map((work) => work.item.id === updated.id ? { ...work, item: updated } : work);
  const idx = items.value.findIndex((item) => item.id === updated.id);
  if (idx < 0) return false;
  const next = items.value.slice();
  next[idx] = updated;
  items.value = next;
  void nextTick(() => measureWall());
  return true;
}

async function requestItems(
  taskId: number,
  query: StrmScrapeItemListQuery,
  refreshIndex = false,
) {
  return refreshIndex ? refreshStrmScrapeIndex(taskId, query) : fetchStrmScrapeItems(taskId, query);
}

function disconnectLoadMoreObserver() {
  loadMoreObserver?.disconnect();
  loadMoreObserver = null;
}

function setupLoadMoreObserver() {
  disconnectLoadMoreObserver();
  if (typeof IntersectionObserver === "undefined") return;
  if (!hasMore.value || !loadMoreSentinelEl.value) return;
  loadMoreObserver = new IntersectionObserver(
    (entries) => {
      if (!entries.some((entry) => entry.isIntersecting)) return;
      void loadItems({ append: true, silent: true });
    },
    { root: null, rootMargin: "320px 0px" },
  );
  loadMoreObserver.observe(loadMoreSentinelEl.value);
}

async function loadItems(opts?: {
  append?: boolean;
  silent?: boolean;
  preserveLoaded?: boolean;
  refreshIndex?: boolean;
  reloadFeatured?: boolean;
}) {
  const taskId = selectedTaskId.value;
  if (!taskId) {
    clearItemList();
    return false;
  }
  const append = Boolean(opts?.append);
  if (append && (!hasMore.value || loadingMore.value || loading.value || refreshing.value)) {
    return false;
  }
  const seq = ++loadItemsSeq;
  const limit = append ? PAGE_LIMIT : currentFetchLimit(Boolean(opts?.preserveLoaded));
  const offset = append ? items.value.length : 0;
  if (append) {
    loadingMore.value = true;
  } else if (opts?.silent || opts?.refreshIndex) {
    refreshing.value = true;
  } else {
    loading.value = true;
    clearItemList();
  }
  try {
    const data = await requestItems(taskId, buildListQuery(offset, limit), Boolean(opts?.refreshIndex));
    if (seq !== loadItemsSeq || selectedTaskId.value !== taskId) return false;
    applyListResult(data, append);
    if (!append && (loadedFeaturedTaskId !== taskId || opts?.refreshIndex || opts?.reloadFeatured)) {
      void loadFeatured(taskId, Boolean(opts?.refreshIndex || opts?.reloadFeatured));
    }
    await nextTick();
    if (!append) {
      resetWallScroll();
    }
    measureWall();
    setupLoadMoreObserver();
    if (!append && (pendingWorkId || route.query.work)) {
      void applyWorkFromRoute();
    }
    return true;
  } catch (e) {
    if (seq !== loadItemsSeq || selectedTaskId.value !== taskId) return false;
    const fallback = append
      ? "加载更多失败"
      : opts?.refreshIndex
        ? "重建索引失败"
        : "加载海报墙失败";
    toast.error(getApiErrorMessage(e, fallback));
    return false;
  } finally {
    if (append) {
      loadingMore.value = false;
    } else {
      if (seq === loadItemsSeq) {
        loading.value = false;
      }
      refreshing.value = false;
    }
  }
}

const progressPolling = useConditionalPolling({
  intervalMs: 1200,
  tickWhen: () => running.value,
  onTick: () => syncProgress(),
  shouldPoll: () => running.value,
});

async function loadTasks() {
  const list = await fetchStrmTasks();
  tasks.value = Array.isArray(list) ? list : [];
  const routeTaskId = Number(route.query.scrape_task ?? 0);
  if (routeTaskId && tasks.value.some((task) => Number(task.id) === routeTaskId)) {
    selectedTaskId.value = routeTaskId;
  } else if (!selectedTaskId.value && tasks.value.length) {
    selectedTaskId.value = Number(tasks.value[0].id);
  } else if (selectedTaskId.value && !tasks.value.some((t) => Number(t.id) === Number(selectedTaskId.value))) {
    selectedTaskId.value = tasks.value.length ? Number(tasks.value[0].id) : null;
  }
}

async function syncProgress() {
  try {
    const p = await fetchStrmScrapeProgress();
    const previous = progress.value;
    const wasRunning = previous?.running;
    const sameTask = Number(p.strm_task_id) === Number(selectedTaskId.value);
    const previousRevision =
      Number(previous?.strm_task_id) === Number(p.strm_task_id)
        ? Number(previous?.item_revision || 0)
        : 0;
    progress.value = p;
    if (sameTask && p.running && Number(p.item_revision || 0) > previousRevision) {
      const revisionDelta = Number(p.item_revision || 0) - previousRevision;
      if (revisionDelta !== 1 || !p.updated_item || !replaceItem(p.updated_item)) {
        await loadItems({ silent: true, preserveLoaded: true });
      }
    }
    if (wasRunning && !p.running) {
      progressPolling.sync();
      if (sameTask && p.updated_item) replaceItem(p.updated_item);
      await loadItems({ silent: true, preserveLoaded: true, reloadFeatured: true });
      if (p.error) toast.error(p.error);
      else if (p.failed > 0) toast.warning(`刮削完成，失败 ${p.failed} 项，请在通知中查看详情`);
      else if (p.message) toast.success(p.message);
    }
  } catch {}
}

async function startScrape() {
  if (!selectedTaskId.value) {
    toast.error("请先选择 STRM 任务");
    return;
  }
  if (running.value) return;
  try {
    const p = await runStrmScrape(selectedTaskId.value);
    progress.value = p;
    progressPolling.sync();
    toast.success("已开始刮削");
  } catch (e) {
    toast.error(getApiErrorMessage(e, "启动刮削失败"));
  }
}

async function stopScrape() {
  try {
    const p = await stopStrmScrape();
    progress.value = p;
    toast.success("已请求停止");
  } catch (e) {
    toast.error(getApiErrorMessage(e, "停止失败"));
  }
}

async function refreshAll() {
  await loadTasks();
  if (!selectedTaskId.value) {
    clearItemList();
    await syncProgress();
    return;
  }
  const ok = await loadItems({ refreshIndex: true });
  if (ok) toast.success("索引已重建");
  await syncProgress();
}

function statusTitle(status: StrmScrapeItemStatus) {
  if (status === "doubt") return "自动匹配结果需要确认；正确可点「确认」，不正确可点「匹配」";
  if (status === "miss") return "待刮削：根目录缺 nfo/海报，或未收录作品可「完成」";
  return "根目录 nfo / 海报已齐备";
}

function episodeProgressText(item: StrmScrapeItem) {
  if (item.media_type !== "tv") {
    return item.file_count > 1 ? `${item.file_count} 个文件` : "";
  }
  const local = Number(item.ep_local || 0);
  const tmdb = Number(item.ep_tmdb || 0);
  if (item.tv_state === "ended") return "完结";
  if (item.tv_state === "updating") {
    if (tmdb > 0) return `${local || 0}/${tmdb}集`;
    return local > 0 ? `${local}集 · 更新中` : "更新中";
  }
  if (item.has_pending && tmdb > 0 && local > tmdb) return `${local}/${tmdb}集`;
  if (tmdb > 0) return `${local}/${tmdb}集`;
  if (local > 0) return `${local}集`;
  return item.file_count > 1 ? `${item.file_count} 集` : "";
}

function canMarkEnded(item: StrmScrapeItem) {
  return Boolean(
    item.status !== "doubt" &&
      (item.has_pending || item.status === "miss"),
  );
}

function markActionLabel(item: StrmScrapeItem) {
  return item.has_nfo && item.has_poster ? "完结" : "完成";
}

function canConfirmDoubt(item: StrmScrapeItem) {
  return Boolean(item.status === "doubt" && item.has_nfo && item.has_poster);
}

function canRescrape(item: StrmScrapeItem) {
  return Boolean(
    !item.has_pending &&
      item.status === "ok" &&
      (item.manual_done || (item.has_nfo && item.has_poster && String(item.tmdb_id || "").trim())),
  );
}

const detailAction = computed(() => {
  const item = detailItem.value;
  if (!item) return;
  if (canConfirmDoubt(item)) return { type: "confirm", label: "确认当前匹配" } as const;
  if (canMarkEnded(item)) {
    return { type: "complete", label: markActionLabel(item) === "完成" ? "标记完成" : "设为完结" } as const;
  }
  if (canRescrape(item)) return { type: "rescrape", label: "重新刮削" } as const;
});

function runDetailAction() {
  const item = detailItem.value;
  if (!item || running.value || markingNormalId.value || rescrapingId.value) return;
  switch (detailAction.value?.type) {
    case "confirm": void confirmDoubt(item); break;
    case "complete": void markEnded(item); break;
    case "rescrape": void rescrapeItem(item); break;
  }
}

function statusLabel(item: StrmScrapeItem) {
  if (item.manual_done) return "已完成";
  if (item.status === "doubt") return "匹配存疑";
  return item.status === "ok" ? "已刮削" : "待刮削";
}

function isItemBusy(item: StrmScrapeItem) {
  if (rescrapingId.value && rescrapingId.value === item.id) return true;
  if (!running.value) return false;
  if (Number(progress.value?.strm_task_id) !== Number(selectedTaskId.value)) return false;
  return String(progress.value?.current_item_id || "") === item.id;
}

function statusMarkTitle(item: StrmScrapeItem) {
  if (item.manual_done) return "已手动完成";
  if (item.status === "doubt") return statusTitle(item.status);
  if (item.tv_state === "updating") return "已刮削 · 追更中";
  return statusTitle(item.status);
}

function trimSlashes(input: string) {
  return String(input || "").replace(/^\/+|\/+$/g, "");
}

const rematchSourceDir = computed(() => {
  const item = matchItem.value;
  if (!item) return "";
  const taskBase = trimSlashes(
    [selectedTask.value?.group_dir || "", selectedTask.value?.output_folder || ""].filter(Boolean).join("/"),
  );
  const relDir = trimSlashes(item.rel_dir || "");
  const parts = [taskBase, relDir].filter(Boolean);
  return parts.length ? `/${parts.join("/")}` : "/";
});

function openRematch(item: StrmScrapeItem) {
  matchItem.value = item;
  matchQuery.value = item.title || item.folder_name || item.strm_name?.replace(/\.strm$/i, "") || "";
  matchSearchType.value = item.media_type === "tv" || item.media_type === "movie" ? item.media_type : "auto";
  candidates.value = [];
  selectedCandidateKey.value = "";
  matchOpen.value = true;
}

function closeRematch() {
  matchOpen.value = false;
  matchItem.value = null;
  closePosterPreview();
}

function openPosterPreview(hit: MediaOrganizeTmdbSearchHit, ev?: Event) {
  ev?.stopPropagation();
  const url = hitPosterURL(hit, "w500");
  if (!url) return;
  selectedCandidateKey.value = hitKey(hit);
  previewPosterURL.value = url;
  previewPosterTitle.value = hitTitle(hit);
  void nextTick(() => {
    const el = document.querySelector(".scrape-poster-preview") as HTMLElement | null;
    el?.focus();
  });
}

function closePosterPreview() {
  previewPosterURL.value = "";
  previewPosterTitle.value = "";
}

function onPosterPreviewKeydown(ev: KeyboardEvent) {
  if (ev.key === "Escape" && previewPosterURL.value) {
    ev.preventDefault();
    ev.stopPropagation();
    ev.stopImmediatePropagation();
    closePosterPreview();
  }
}

async function searchCandidates() {
  const q = matchQuery.value.trim();
  if (!q) {
    toast.error("请输入片名或 TMDB ID");
    return;
  }
  matchSearching.value = true;
  try {
    const results = await searchMediaOrganizeTmdb({
      query: q,
      media_type: matchSearchType.value,
    });
    candidates.value = Array.isArray(results) ? results.slice(0, 20) : [];
    selectedCandidateKey.value = candidates.value[0] ? hitKey(candidates.value[0]) : "";
    if (!candidates.value.length) toast.error("没有找到候选");
  } catch (e) {
    toast.error(getApiErrorMessage(e, "搜索失败"));
  } finally {
    matchSearching.value = false;
  }
}

async function applyMatch() {
  if (!matchItem.value || !selectedTaskId.value || !selectedCandidateKey.value) return;
  const hit = candidates.value.find((c) => hitKey(c) === selectedCandidateKey.value);
  if (!hit) return;
  matchApplying.value = true;
  try {
    const year = hitYear(hit);
    const result = await rematchStrmScrapeItem({
      strm_task_id: selectedTaskId.value,
      item_id: matchItem.value.id,
      tmdb_id: hitId(hit),
      media_type: hitMediaType(hit),
      title: hitTitle(hit),
      year,
    });
    if (result.started) {
      progress.value = result.progress;
      progressPolling.sync();
      toast.success("已开始后台重新匹配");
      closeRematch();
      return;
    }
    if (!replaceItem(result.item)) await loadItems({ silent: true, preserveLoaded: true });
    toast.success("已确认当前匹配");
    closeRematch();
  } catch (e) {
    toast.error(getApiErrorMessage(e, "应用匹配失败"));
  } finally {
    matchApplying.value = false;
  }
}

async function clearMatchAndComplete() {
  const item = matchItem.value;
  if (!item || !selectedTaskId.value || matchApplying.value) return;
  try {
    await confirm({
      title: "取消错误匹配",
      message: `确认「${item.title}」在 TMDB 中没有对应影片？将清理由 STRM 刮削生成的匹配元数据并标记完成，网盘文件和 STRM 文件不受影响。`,
      icon: "warning",
      confirmText: "取消匹配并完成",
      danger: true,
    });
  } catch {
    return;
  }
  matchApplying.value = true;
  try {
    const mediaType = matchSearchType.value === "auto" ? item.media_type : matchSearchType.value;
    const updated = await markStrmScrapeNormal({
      strm_task_id: selectedTaskId.value,
      item_id: item.id,
      media_type: mediaType,
      clear_match: true,
    });
    if (!replaceItem(updated)) await loadItems({ silent: true, preserveLoaded: true });
    toast.success("已取消匹配并标记完成");
    closeRematch();
  } catch (e) {
    toast.error(getApiErrorMessage(e, "取消匹配失败"));
  } finally {
    matchApplying.value = false;
  }
}

async function markEnded(item: StrmScrapeItem) {
  if (!selectedTaskId.value || !canMarkEnded(item)) return;
  const title = (item.title || item.folder_name || "该影片").trim();
  const manual = markActionLabel(item) === "完成";
  try {
    await confirm({
      title: manual ? "标记完成" : "设为完结",
      message: manual
        ? `将「${title}」标记为完成：该作品将不再自动匹配 TMDB，需要时可用「重新刮削」恢复。确定继续？`
        : `将「${title}」标记为完结：之后即使 TMDB 或本地有新集，刮削也不会再处理该目录。需要时可用「重新刮削」。确定继续？`,
      icon: "warning",
      confirmText: manual ? "标记完成" : "设为完结",
      danger: false,
    });
  } catch {
    return;
  }
  markingNormalId.value = item.id;
  try {
    await applyNormalState(item);
    toast.success(manual ? "已标记完成" : "已设为完结");
  } catch (e) {
    toast.error(getApiErrorMessage(e, manual ? "标记完成失败" : "设为完结失败"));
  } finally {
    markingNormalId.value = "";
  }
}

async function confirmDoubt(item: StrmScrapeItem) {
  if (!selectedTaskId.value || !canConfirmDoubt(item)) return;
  markingNormalId.value = item.id;
  try {
    await applyNormalState(item);
    toast.success("已确认当前匹配");
  } catch (e) {
    toast.error(getApiErrorMessage(e, "确认匹配失败"));
  } finally {
    markingNormalId.value = "";
  }
}

async function applyNormalState(item: StrmScrapeItem) {
  if (!selectedTaskId.value) return;
  const updated = await markStrmScrapeNormal({
    strm_task_id: selectedTaskId.value,
    item_id: item.id,
    media_type: item.media_type,
  });
  if (!replaceItem(updated)) {
    await loadItems({ silent: true, preserveLoaded: true });
  }
}

async function rescrapeItem(item: StrmScrapeItem) {
  if (!selectedTaskId.value || !canRescrape(item) || running.value) return;
  rescrapingId.value = item.id;
  try {
    const result = await rescrapeStrmScrapeItem({
      strm_task_id: selectedTaskId.value,
      item_id: item.id,
    });
    if (result.started) {
      progress.value = result.progress;
      progressPolling.sync();
      toast.success("已开始后台重新刮削");
      return;
    }
    if (!replaceItem(result.item)) await loadItems({ silent: true, preserveLoaded: true });
    toast.success(item.manual_done ? "已恢复待刮削" : "已重新刮削");
  } catch (e) {
    toast.error(getApiErrorMessage(e, "重新刮削失败"));
  } finally {
    rescrapingId.value = "";
  }
}

watch(selectedTaskId, () => {
  featuredRequest += 1;
  loadedFeaturedTaskId = null;
  featured.value = [];
  featuredIndex.value = 0;
  closeWorkLocal(false);
  if (!route.query.work) pendingWorkId = "";
  void loadScope();
  if (!booted.value) return;
  filter.value = "all";
  typeFilter.value = "all";
  updatingOnly.value = false;
  keyword.value = "";
});

watch(currentListQueryKey, () => {
  if (!booted.value) return;
  if (!selectedTaskId.value) {
    clearItemList();
    return;
  }
  void loadItems();
});

watch([loadMoreSentinelEl, hasMore], () => {
  void nextTick(() => setupLoadMoreObserver());
});

watch(() => props.active, (active) => {
  if (!active) {
    closeWorkLocal(false);
    void clearWorkQuery();
  }
});

onDeactivated(() => {
  closeWorkLocal(false);
  void clearWorkQuery();
});

watch(
  () => [String(route.query.scrape_task ?? ""), String(route.query.work ?? "")] as const,
  () => {
    void applyWorkFromRoute();
  },
);

onMounted(async () => {
  window.addEventListener("keydown", onPosterPreviewKeydown, true);
  loading.value = true;
  try {
    await loadTasks();
    await syncProgress();
    if (selectedTaskId.value) {
      await loadItems();
    } else {
      clearItemList();
    }
    await applyWorkFromRoute();
    booted.value = true;
    progressPolling.sync();
  } finally {
    loading.value = false;
  }
});

onUnmounted(() => {
  emit("detail-change", false);
  disconnectLoadMoreObserver();
  detailRequest += 1;
  featuredRequest += 1;
  window.removeEventListener("keydown", onPosterPreviewKeydown, true);
  progressPolling.stop?.();
});

defineExpose({
  startScrape,
  stopScrape,
  refresh: refreshAll,
  refreshing,
  running,
  totalCount,
});
</script>

<template>
  <div class="scrape-panel">
    <div class="scrape-catalog" :inert="detailOpen">
      <section
        class="scrape-feature"
        :class="{ 'scrape-feature--populated': currentFeatured, 'scrape-feature--reserved': !currentFeatured && Boolean(selectedTaskId) && (loading || featuredLoading) }"
        aria-labelledby="scrape-wall-title"
      >
        <img
          v-if="currentFeatured?.backdrop_url"
          :key="currentFeatured.backdrop_url"
          class="scrape-feature__art"
          :src="currentFeatured.backdrop_url"
          alt=""
          @error="hideBrokenImage"
        />
        <div class="scrape-panel__head">
          <div class="scrape-panel__head-left">
            <h2 id="scrape-wall-title">海报墙</h2>
            <div v-if="taskOptions.length" class="scrape-head-select scrape-head-select--task">
              <AppSelect
                :model-value="selectedTaskId != null ? String(selectedTaskId) : ''"
                :options="taskOptions"
                aria-label="STRM 任务"
                @update:model-value="selectTask"
              />
            </div>
            <button
              v-if="selectedTaskId"
              type="button"
              class="scrape-scope-button"
              aria-label="刮削范围"
              :disabled="running || scopeLoading"
              @click="scopeOpen = true"
            >
              {{ scopeLabel }}
            </button>
          </div>
          <div class="scrape-types" role="group" aria-label="作品类型">
            <button
              v-for="option in typeOptions"
              :key="option.value"
              type="button"
              class="scrape-filter"
              :aria-pressed="typeFilter === option.value"
              @click="applyType(option.value)"
            >{{ option.value === "all" ? "全部" : option.label }}</button>
          </div>
          <div class="scrape-head-select scrape-head-select--type">
            <AppSelect
              :model-value="typeFilter"
              :options="typeOptions"
              aria-label="作品类型"
              @update:model-value="selectType"
            />
          </div>
          <button
            type="button"
            class="scrape-filter scrape-filter--live"
            :aria-pressed="updatingOnly"
            @click="toggleUpdating"
          >追更中</button>
          <div class="scrape-head-select scrape-head-select--status">
            <AppSelect
              :model-value="filter"
              :options="statusOptions"
              aria-label="刮削状态"
              @update:model-value="selectStatus"
            />
          </div>
          <div class="scrape-panel__head-actions">
            <span v-if="totalMatched > 0" class="scrape-toolbar__count" :title="`已加载 ${loadedCount} / ${totalMatched} 项`">{{ totalMatched }} 部</span>
            <AppDropdown v-model:open="mobileFilterOpen" trigger="click" align="right" :min-width="250">
              <template #trigger="{ open, toggle }">
                <button
                  type="button"
                  class="scrape-icon-btn scrape-mobile-filter"
                  :class="{ 'scrape-icon-btn--active': mobileFilterActive }"
                  :aria-expanded="open"
                  aria-label="筛选刮削内容"
                  title="筛选"
                  @click.stop="toggle"
                >
                  <svg viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.5" width="16" height="16" aria-hidden="true">
                    <path d="M3 4h10M5 8h6M7 12h2" stroke-linecap="round" />
                  </svg>
                  <span v-if="mobileFilterActive" class="scrape-mobile-dot" aria-hidden="true" />
                </button>
              </template>
              <template #panel="{ close }">
                <div class="scrape-mobile-menu">
                  <div class="scrape-mobile-menu__title">筛选</div>
                  <div class="scrape-mobile-menu__section">类型</div>
                  <div class="scrape-mobile-menu__grid">
                    <button
                      v-for="option in typeOptions"
                      :key="option.value"
                      type="button"
                      class="scrape-mobile-menu__choice"
                      :class="{ 'is-active': typeFilter === option.value && !updatingOnly }"
                      @click="applyType(option.value); close()"
                    >{{ option.label }}</button>
                  </div>
                  <div class="scrape-mobile-menu__section">状态</div>
                  <div class="scrape-mobile-menu__grid">
                    <button
                      v-for="option in statusOptions"
                      :key="option.value"
                      type="button"
                      class="scrape-mobile-menu__choice"
                      :class="{ 'is-active': filter === option.value }"
                      @click="filter = option.value; close()"
                    >{{ option.label }}</button>
                  </div>
                  <button
                    type="button"
                    class="scrape-mobile-menu__choice scrape-mobile-menu__choice--wide"
                    :class="{ 'is-active': updatingOnly }"
                    :aria-pressed="updatingOnly"
                    @click="toggleUpdating(); close()"
                  >追更中</button>
                </div>
              </template>
            </AppDropdown>
            <button
              type="button"
              class="scrape-icon-btn"
              :class="{ 'scrape-icon-btn--active': searchOpen || Boolean(keyword) }"
              :aria-label="searchOpen ? '收起搜索' : '搜索片名'"
              :aria-expanded="searchOpen"
              @click="toggleSearch"
            ><SvgIcon name="magnifying-glass" :size="16" /></button>
            <AppDropdown v-model:open="sortMenuOpen" trigger="click" align="right" class="scrape-desktop-only">
              <template #trigger="{ open, toggle }">
                <button type="button" class="scrape-icon-btn" :aria-expanded="open" aria-label="排序" :title="currentSortLabel" @click.stop="toggle">
                  <svg viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.4" width="16" height="16" aria-hidden="true">
                    <path d="M2 4h10M2 8h8M2 12h6m4-2 2 2 2-2" />
                  </svg>
                </button>
              </template>
              <template #panel>
                <div class="scrape-sort-menu">
                  <button v-for="opt in sortOptions" :key="opt.value" type="button" class="scrape-sort-menu__item"
                    :class="{ 'scrape-sort-menu__item--active': sortKey === opt.value }" @click="applySort(opt.value)"
                  >{{ opt.label }}</button>
                </div>
              </template>
            </AppDropdown>
            <button type="button" class="scrape-icon-btn scrape-desktop-only" aria-label="刷新索引" title="重建刮削索引" :disabled="refreshing" @click="refreshAll">
              <SvgIcon name="hand-sync-alt" :size="16" />
            </button>
            <button type="button" class="scrape-icon-btn scrape-desktop-only" aria-label="STRM 刮削设置" title="STRM 刮削设置" @click="emit('open-settings')">
              <SvgIcon name="hand-settings" :size="16" />
            </button>
            <AppDropdown v-model:open="namingTipOpen" trigger="click" align="right" :min-width="340" class="scrape-desktop-only">
              <template #trigger="{ open, toggle }">
                <button
                  type="button"
                  class="scrape-icon-btn scrape-naming-tip"
                  aria-label="命名提示"
                  :class="{ 'scrape-naming-tip--open': open }"
                  :aria-expanded="open"
                  @click.stop="toggle"
                >
                  <span class="scrape-naming-tip__mark" aria-hidden="true">i</span>
                </button>
              </template>
              <template #panel>
                <ScrapeNamingTips />
              </template>
            </AppDropdown>
            <AppDropdown v-model:open="mobileMoreOpen" trigger="click" align="right" :min-width="210">
              <template #trigger="{ open, toggle }">
                <button
                  type="button"
                  class="scrape-icon-btn scrape-mobile-more"
                  :aria-expanded="open"
                  aria-label="更多操作"
                  title="更多"
                  @click.stop="toggle"
                ><span aria-hidden="true">···</span></button>
              </template>
              <template #panel="{ close }">
                <div class="scrape-mobile-menu">
                  <div class="scrape-mobile-menu__title">更多</div>
                  <div class="scrape-mobile-menu__section">排序</div>
                  <div class="scrape-mobile-menu__grid scrape-mobile-menu__grid--one">
                    <button
                      v-for="opt in sortOptions"
                      :key="opt.value"
                      type="button"
                      class="scrape-mobile-menu__choice"
                      :class="{ 'is-active': sortKey === opt.value }"
                      @click="applySort(opt.value); close()"
                    >{{ opt.label }}</button>
                  </div>
                  <div class="scrape-mobile-menu__tools">
                    <button
                      type="button"
                      class="scrape-mobile-menu__tool"
                      title="刷新索引"
                      aria-label="刷新索引"
                      :disabled="refreshing"
                      @click="refreshAll(); close()"
                    >
                      <SvgIcon name="hand-sync-alt" :size="16" />
                    </button>
                    <button
                      type="button"
                      class="scrape-mobile-menu__tool"
                      title="STRM 刮削设置"
                      aria-label="STRM 刮削设置"
                      @click="emit('open-settings'); close()"
                    >
                      <SvgIcon name="hand-settings" :size="16" />
                    </button>
                    <button
                      type="button"
                      class="scrape-mobile-menu__tool"
                      title="命名提示"
                      aria-label="命名提示"
                      @click="close(); mobileNamingTipOpen = true"
                    >
                      <SvgIcon name="circle-info" :size="16" />
                    </button>
                  </div>
                </div>
              </template>
            </AppDropdown>
          </div>
        </div>
        <div v-if="searchOpen" class="scrape-feature__search">
          <input ref="searchInputEl" v-model="keyword" type="search" placeholder="搜索片名" aria-label="搜索片名"
            @keydown.escape.stop.prevent="toggleSearch"
          />
        </div>
        <div v-if="currentFeatured" class="scrape-feature__focus">
          <div class="scrape-feature__work">
            <span class="scrape-feature__caption">最近入库</span>
            <h3>
              <span :class="{ 'scrape-title-fallback': currentFeatured.logo_url }">{{ currentFeatured.item.title }}</span>
              <img v-if="currentFeatured.logo_url" :key="currentFeatured.logo_url" :src="currentFeatured.logo_url" alt=""
                @error="hideBrokenImage"
              />
            </h3>
            <AppButton class="scrape-feature__cta" variant="secondary" size="sm" @click="openWork(currentFeatured.item, $event)">查看详情</AppButton>
          </div>
          <div v-if="featured.length > 1" class="scrape-feature__switch">
            <button type="button" class="scrape-icon-btn" aria-label="上一部" @click="moveFeatured(-1)">‹</button>
            <span aria-live="polite">{{ featuredIndex + 1 }} / {{ featured.length }}</span>
            <button type="button" class="scrape-icon-btn" aria-label="下一部" @click="moveFeatured(1)">›</button>
          </div>
        </div>
      </section>

      <div v-if="running && progress" class="scrape-progress">
        <span class="scrape-progress__msg">{{ progress.message || "刮削进行中…" }}</span>
        <span class="scrape-progress__nums">{{ progress.done }}/{{ progress.total }}</span>
      </div>

      <AdminEmptyState
        v-if="!loading && !tasks.length"
        icon="hand-play"
        title="还没有 STRM 任务"
        description="请先在「STRM 任务」里创建任务，再回来刮削其输出目录。"
      />

      <template v-else-if="!loading">
        <AdminEmptyState
          v-if="!items.length"
          icon="image"
          :title="totalCount === 0 && !hasActiveFilters ? '这个库还没有刮削结果' : '没有符合筛选的条目'"
          :description="
            totalCount === 0 && !hasActiveFilters
              ? '点击右上角「开始刮削」，系统会扫描该 STRM 输出目录并写入 nfo / 海报。'
              : '试试切换筛选或清空搜索。'
          "
        >
          <AppButton
            v-if="totalCount === 0 && !hasActiveFilters && !running"
            type="button"
            variant="primary"
            @click="startScrape"
          >
            开始刮削
          </AppButton>
        </AdminEmptyState>

        <div v-else :ref="setWallRootEl" class="scrape-wall-root">
          <div class="scrape-wall-phantom" :style="{ height: `${wallTotalHeight}px` }">
            <div
              class="scrape-wall"
              :style="{ ...wallGridStyle, transform: `translateY(${wallOffsetY}px)` }"
            >
              <button
                v-for="item in wallVisibleItems"
                :key="item.id"
                type="button"
                class="scrape-card"
                :aria-label="`查看《${item.title}》详情`"
                :aria-description="statusMarkTitle(item)"
                @click="openWork(item, $event)"
              >
                <span class="scrape-card__poster">
                  <img v-if="item.poster_url" :src="item.poster_url" alt="" loading="lazy" decoding="async" />
                  <span v-else class="scrape-card__placeholder">{{ item.title.slice(0, 1) }}</span>
                  <span class="scrape-card__mark" :class="`scrape-card__mark--${item.status}`" :title="statusMarkTitle(item)">
                    {{ statusLabel(item) }}
                  </span>
                  <span v-if="item.tv_state === 'updating'" class="scrape-card__updating">追更</span>
                  <span v-if="isItemBusy(item)" class="scrape-card__busy">
                    <BusySpinner :size="20" color="#fff" />
                    刮削中
                  </span>
                </span>
                <span class="scrape-card__meta">
                  <span class="scrape-card__title" :title="item.title">{{ item.title }}</span>
                  <span class="scrape-card__sub">
                    {{ item.media_type === "tv" ? "剧集" : "电影" }}
                    <span v-if="item.year && item.tv_state !== 'updating'"> · {{ item.year }}</span>
                    <span v-if="episodeProgressText(item)"> · {{ episodeProgressText(item) }}</span>
                  </span>
                </span>
              </button>
            </div>
          </div>
          <div class="scrape-wall-foot">
            <span v-if="loadingMore" class="scrape-wall-foot__hint">正在加载更多…</span>
            <span
              v-else-if="hasMore"
              ref="loadMoreSentinelEl"
              class="scrape-wall-foot__hint scrape-wall-foot__hint--more"
            >
              继续下滑加载更多（{{ loadedCount }} / {{ totalMatched }}）
            </span>
            <span v-else-if="totalMatched > 0" class="scrape-wall-foot__hint">已加载全部 {{ totalMatched }} 项</span>
          </div>
        </div>
      </template>
    </div>

    <AdminSettingsDrawer
      :open="detailOpen"
      :title="detailItem?.title || '作品详情'"
      variant="detail"
      @close="requestCloseWork"
      @closed="clearClosedWork"
    >
      <StrmScrapeWorkDetailView
        v-if="detailItem"
        :key="detailItem.id"
        ref="detailView"
        :item="detailItem"
        :detail="detail"
        :loading="detailLoading"
        :error="detailError"
        :busy="running || Boolean(markingNormalId) || Boolean(rescrapingId)"
        :action="detailAction"
        :status-label="statusLabel(detailItem)"
        @retry="loadWorkDetail(detail?.season)"
        @season="loadWorkDetail"
        @action="runDetailAction"
        @match="openRematch(detailItem)"
      />
    </AdminSettingsDrawer>

    <StrmScrapeScopePicker
      v-if="selectedTaskId"
      :open="scopeOpen"
      :task-id="selectedTaskId"
      :task-name="selectedTask?.name"
      :excluded-dirs="excludedScopeDirs"
      @close="scopeOpen = false"
      @save="saveScope"
    />

    <AppModal
      :open="mobileNamingTipOpen"
      bare
      @close="mobileNamingTipOpen = false"
    >
      <div class="scrape-naming-modal">
        <button
          type="button"
          class="scrape-naming-modal__close"
          aria-label="关闭命名提示"
          @click="mobileNamingTipOpen = false"
        >
          ×
        </button>
        <ScrapeNamingTips />
      </div>
    </AppModal>

    <AppModal :open="matchOpen" title="重新匹配元数据" size="account" @close="closeRematch">
      <div v-if="matchItem" class="scrape-match">
        <div v-if="rematchSourceDir" class="scrape-match__source">
          <div class="scrape-match__source-label">作品目录</div>
          <div class="scrape-match__source-path" :title="rematchSourceDir">{{ rematchSourceDir }}</div>
        </div>
        <div class="scrape-match__row">
          <div class="scrape-match__type">
            <AppSelect v-model="matchSearchType" :options="matchTypeOptions" />
          </div>
          <div class="scrape-match__query">
            <AppInput
              v-model="matchQuery"
              placeholder="片名或 TMDB ID"
              @keydown.enter.prevent="searchCandidates"
            />
          </div>
          <AppButton type="button" variant="secondary" :disabled="matchSearching" @click="searchCandidates">
            {{ matchSearching ? "搜索中…" : "搜索" }}
          </AppButton>
        </div>
        <div class="scrape-match__grid">
          <button
            v-for="hit in candidates"
            :key="hitKey(hit)"
            type="button"
            class="scrape-match__card"
            :class="{ 'scrape-match__card--active': selectedCandidateKey === hitKey(hit) }"
            @click="selectedCandidateKey = hitKey(hit)"
          >
            <div
              class="scrape-match__card-poster"
              :class="{ 'scrape-match__card-poster--zoomable': Boolean(hitPosterURL(hit)) }"
              :title="hitPosterURL(hit) ? '点击放大' : undefined"
              @click="openPosterPreview(hit, $event)"
            >
              <img v-if="hitPosterURL(hit)" :src="hitPosterURL(hit)" :alt="hitTitle(hit)" loading="lazy" />
              <span v-else class="scrape-match__card-ph">无图</span>
            </div>
            <div class="scrape-match__card-body">
              <div class="scrape-match__card-title" :title="hitTitle(hit)">{{ hitTitle(hit) }}</div>
              <div class="scrape-match__card-sub">
                <span class="scrape-match__hit-type" :data-type="hitMediaType(hit)">{{ hitTypeLabel(hit) }}</span>
                <span v-if="hitYear(hit)">{{ hitYear(hit) }}</span>
                <span class="scrape-match__card-id">TMDB {{ hitId(hit) }}</span>
              </div>
            </div>
          </button>
          <p v-if="!candidates.length && !matchSearching" class="scrape-match__empty">
            填写片名或 TMDB ID 后点击「搜索」，可凭海报和类型选择
          </p>
        </div>
        <div class="scrape-match__foot">
          <AppButton
            v-if="String(matchItem.tmdb_id || '').trim()"
            class="scrape-match__clear"
            type="button"
            variant="danger"
            :disabled="matchApplying"
            @click="clearMatchAndComplete"
          >
            无匹配
          </AppButton>
          <AppButton
            type="button"
            variant="primary"
            :disabled="!selectedCandidateKey || matchApplying"
            @click="applyMatch"
          >
            {{ matchApplying ? "应用中…" : "应用匹配" }}
          </AppButton>
        </div>
      </div>
    </AppModal>

    <Teleport to="body">
      <div
        v-if="previewPosterURL"
        class="scrape-poster-preview"
        role="dialog"
        aria-modal="true"
        tabindex="-1"
        :aria-label="previewPosterTitle || '海报预览'"
        @click="closePosterPreview"
        @keydown.escape.prevent="closePosterPreview"
      >
        <img
          class="scrape-poster-preview__img"
          :src="previewPosterURL"
          :alt="previewPosterTitle"
          @click.stop
        />
      </div>
    </Teleport>
  </div>
</template>

<style scoped>
.scrape-panel { min-width: 0; }
.scrape-catalog { display: flow-root; }
.scrape-feature {
  position: relative;
  isolation: isolate;
  border-radius: var(--radius-md);
  background: #121c2c;
  color: #fff;
}
.scrape-feature--populated,
.scrape-feature--reserved {
  display: flex;
  flex-direction: column;
  height: clamp(300px, 24vw, 460px);
  overflow: hidden;
}
.scrape-feature__art {
  position: absolute;
  inset: 0;
  z-index: -2;
  width: 100%;
  height: 100%;
  border-radius: inherit;
  object-fit: cover;
  object-position: center 38%;
}
.scrape-feature::after {
  position: absolute;
  inset: 0;
  z-index: -1;
  border-radius: inherit;
  content: "";
  background: linear-gradient(90deg, #101a2af5 0%, #101a2acc 28%, #101a2a52 65%, #101a2a12);
  pointer-events: none;
}
.scrape-panel__head {
  display: flex;
  align-items: center;
  gap: 8px;
  flex: 0 0 auto;
  min-height: 46px;
  padding: 7px 12px;
  overflow-x: auto;
  scrollbar-width: thin;
  border-radius: inherit;
  color-scheme: dark;
  white-space: nowrap;
  color: #f2f6ff;
  background: linear-gradient(180deg, #080c14c7, #080c144d 72%, #080c1400);
}
.scrape-feature--populated .scrape-panel__head {
  border-radius: var(--radius-md) var(--radius-md) 0 0;
}
.scrape-panel__head-left, .scrape-panel__head-actions, .scrape-types {
  display: flex;
  align-items: center;
  gap: 5px;
  flex: 0 0 auto;
}
.scrape-panel__head h2 { margin: 0 4px 0 0; font-size: 14px; font-weight: 750; }
.scrape-panel__head-actions { margin-left: auto; }
.scrape-types { padding-inline: 2px; }
.scrape-scope-button, .scrape-icon-btn, .scrape-filter {
  min-height: 29px;
  padding: 4px 7px;
  border: 1px solid #ffffff36;
  border-radius: 5px;
  background: #101c30ab;
  color: inherit;
  font-size: 12px;
}
.scrape-head-select { min-width: 0; flex: 0 0 auto; }
.scrape-head-select--task { width: 132px; }
.scrape-head-select--status { width: 108px; }
.scrape-head-select--type { display: none; width: 104px; }
.scrape-head-select :deep(.select) { width: 100%; }
.scrape-head-select :deep(.select__trigger) {
  height: 29px;
  min-height: 29px;
  padding: 0 8px;
  border-color: #ffffff36;
  border-radius: 5px;
  background: #101c30ab;
  color: #f2f6ff;
  font-size: 12px;
}
.scrape-head-select :deep(.select__trigger:hover:not(:disabled)) { border-color: #ffffff66; }
.scrape-head-select :deep(.select__arrow) { color: #d8e3f5; font-size: 11px; }
.scrape-head-select :deep(.select__trigger > span:first-child) {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.scrape-filter { border-color: transparent; background: transparent; }
.scrape-filter--live { display: inline-flex; align-items: center; gap: 5px; flex: 0 0 auto; }
.scrape-filter--live::before { content: ""; width: 6px; height: 6px; border-radius: 50%; background: #4ade80; animation: scrape-live-pulse 1.8s ease-in-out infinite; }
@keyframes scrape-live-pulse { 0%, 100% { opacity: 1; } 50% { opacity: .3; } }
.scrape-filter:hover, .scrape-filter[aria-pressed="true"],
.scrape-scope-button:hover:not(:disabled), .scrape-icon-btn:hover:not(:disabled), .scrape-icon-btn--active {
  background: #ffffff2b;
  color: #fff;
}
.scrape-scope-button:disabled, .scrape-icon-btn:disabled { opacity: .52; cursor: default; }
.scrape-icon-btn { display: grid; place-items: center; width: 30px; padding: 0; }
.scrape-toolbar__count { padding-inline: 3px; font-size: 12px; color: #d8e3f5; }
.scrape-naming-tip__mark { font-family: Georgia, serif; font-weight: 800; }
.scrape-feature__search {
  position: absolute;
  top: 48px;
  right: 12px;
  z-index: 3;
  padding: 6px;
  border: 1px solid var(--border);
  background: var(--surface);
  box-shadow: var(--shadow-card);
  border-radius: var(--radius-sm);
}
.scrape-feature__search input {
  width: min(215px, 69vw);
  padding: 7px 9px;
  border: 1px solid var(--border);
  border-radius: var(--radius-sm);
  background: var(--surface);
  color: var(--text);
}
.scrape-feature__focus { position: relative; display: flex; flex: 1 1 auto; align-items: center; justify-content: space-between; min-height: 0; overflow: hidden; }
.scrape-feature__work {
  display: flex;
  flex-direction: column;
  justify-content: flex-end;
  align-self: stretch;
  min-width: 0;
  padding: 19px clamp(15px, 3vw, 34px);
}
.scrape-feature__caption {
  margin-bottom: 6px;
  color: #c9dbf2;
  font-size: 12px;
  font-weight: 650;
}
.scrape-feature__cta {
  align-self: flex-start;
  flex: 0 0 auto;
  width: 96px;
  justify-content: center;
}
.scrape-feature h3 {
  display: flex;
  align-items: flex-start;
  flex: 0 1 auto;
  height: 96px;
  margin: 0 0 14px;
  font-size: clamp(30px, 3.4vw, 52px);
  line-height: 1.14;
  font-weight: 800;
  overflow: hidden;
}
.scrape-feature h3 > span {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.scrape-feature h3 img { display: block; max-width: min(420px, 100%); max-height: 96px; object-fit: contain; }
.scrape-feature h3:has(img:not([hidden])) .scrape-title-fallback { position: absolute; width: 1px; height: 1px; clip-path: inset(50%); overflow: hidden; }
.scrape-feature__switch { display: flex; align-self: flex-end; align-items: center; flex-shrink: 0; gap: 6px; padding: 0 12px 12px 0; font-size: 12px; }
.scrape-feature__switch .scrape-icon-btn { border-radius: 50%; font-size: 18px; }
.scrape-progress { display: flex; justify-content: space-between; gap: 10px; margin: 10px 0 0; padding: 8px 10px; background: var(--accent-soft); color: var(--brand); border-radius: var(--radius-sm); }
.scrape-progress__msg { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.scrape-progress__nums { flex: 0 0 auto; font-variant-numeric: tabular-nums; }
.scrape-wall-root { position: relative; }
.scrape-wall-phantom { position: relative; }
.scrape-wall { position: absolute; inset: 0 0 auto; display: grid; gap: 14px; }
.scrape-wall-foot { text-align: center; margin: 6px 12px 14px; }
.scrape-wall-foot__hint { display: inline-block; color: var(--text-muted); font-size: 12px; }
.scrape-card { display: block; width: 100%; text-align: left; min-width: 0; padding: 0; border: 0; background: transparent; color: var(--text); border-radius: var(--radius-md); cursor: pointer; }
.scrape-card:focus-visible { outline: 2px solid var(--brand); outline-offset: 3px; }
.scrape-card__poster { display: block; position: relative; overflow: hidden; aspect-ratio: 2 / 3; border-radius: var(--radius-md); background: var(--surface-sunken); }
.scrape-card__poster img { display: block; width: 100%; height: 100%; object-fit: cover; transition: transform .2s ease; }
.scrape-card:hover .scrape-card__poster img { transform: scale(1.04); }
.scrape-card__placeholder { display: grid; width: 100%; height: 100%; place-items: center; color: var(--text-muted); font-size: 34px; font-weight: 750; }
.scrape-card__mark, .scrape-card__updating { position: absolute; top: 7px; display: inline-flex; align-items: center; gap: 4px; border-radius: 5px; font-size: 10px; font-weight: 720; line-height: 1; padding: 4px 6px; }
.scrape-card__mark { left: 7px; background: #e8edf4; color: #35455b; }
.scrape-card__mark::before { content: ""; width: 5px; height: 5px; border-radius: 50%; background: currentColor; }
.scrape-card__mark--ok { background: #dff5e9; color: #145738; }
.scrape-card__mark--doubt { background: #f8e9cf; color: #714717; }
.scrape-card__updating { right: 7px; background: #e6f1fe; color: #174877; }
.scrape-card__busy { position: absolute; inset: 0; display: flex; flex-direction: column; align-items: center; justify-content: center; gap: 7px; background: #101c2ba8; color: #fff; font-size: 12px; }
.scrape-card__meta { display: block; height: 49px; padding-top: 7px; }
.scrape-card__title, .scrape-card__sub { display: block; overflow: hidden; white-space: nowrap; text-overflow: ellipsis; }
.scrape-card__title { font-weight: 700; font-size: 13px; }
.scrape-card__sub { margin-top: 2px; color: var(--text-muted); font-size: 12px; }
@media (max-width: 1250px) {
  .scrape-types { display: none; }
  .scrape-head-select--type { display: block; }
}
.scrape-naming-modal {
  position: relative;
  width: min(92vw, 390px);
  overflow: hidden;
  border: 1px solid var(--border);
  border-radius: var(--radius-md);
  background: var(--surface);
  box-shadow: var(--shadow-pop);
}
.scrape-naming-modal :deep(.scrape-naming-panel) {
  max-width: none;
  padding: 34px 20px 18px;
}
.scrape-naming-modal__close {
  position: absolute;
  top: 7px;
  right: 9px;
  width: 26px;
  height: 26px;
  padding: 0;
  border: 0;
  border-radius: var(--radius-xs);
  background: transparent;
  color: var(--text-muted);
  font-size: 17px;
  line-height: 1;
  cursor: pointer;
}
.scrape-naming-modal__close:hover {
  background: var(--surface-sunken);
  color: var(--text);
}

.scrape-mobile-filter, .scrape-mobile-more { display: none; }

@media (max-width: 768px) {
  .scrape-panel__head { gap: 5px; padding-inline: 6px; overflow-x: hidden; }
  .scrape-panel__head-left, .scrape-panel__head-actions { gap: 4px; }
  .scrape-panel__head h2, .scrape-toolbar__count { display: none; }
  .scrape-head-select--task { width: 86px; }
  .scrape-head-select--type, .scrape-head-select--status, .scrape-filter--live { display: none; }
  .scrape-desktop-only { display: none !important; }
  .scrape-scope-button { max-width: 72px; overflow: hidden; text-overflow: ellipsis; }
  .scrape-mobile-filter, .scrape-mobile-more { display: grid; }
  .scrape-mobile-filter { position: relative; }
  .scrape-mobile-dot { position: absolute; top: 4px; right: 4px; width: 5px; height: 5px; border-radius: 50%; background: #4ade80; }
  .scrape-feature__switch { padding-right: 8px; }
  .scrape-card__mark, .scrape-card__updating { top: 5px; padding-inline: 4px; font-size: 9px; }
  .scrape-card__mark { left: 5px; }
  .scrape-card__updating { right: 5px; }
}
@media (prefers-reduced-motion: reduce) {
  .scrape-card__poster img { transition: none; }
  .scrape-filter--live::before { animation: none; }
}
.scrape-mobile-menu {
  min-width: 230px;
  max-height: min(68vh, 520px);
  overflow-y: auto;
  padding: 4px;
  background: var(--surface);
  border: 1px solid var(--border);
  border-radius: var(--radius-sm);
  box-shadow: var(--shadow-pop);
}
.scrape-mobile-menu__title {
  padding: 4px 8px 7px;
  color: var(--text);
  font-size: 12px;
  font-weight: 700;
}
.scrape-mobile-menu__section {
  padding: 8px 8px 5px;
  color: var(--text-muted);
  font-size: 10px;
  font-weight: 650;
}
.scrape-mobile-menu__grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 4px;
}
.scrape-mobile-menu__grid--one { grid-template-columns: 1fr; }
.scrape-mobile-menu__choice {
  min-height: 34px;
  padding: 0 9px;
  border: 1px solid transparent;
  border-radius: var(--radius-xs);
  background: transparent;
  color: var(--text);
  font-size: 11px;
  text-align: left;
  cursor: pointer;
}
.scrape-mobile-menu__choice:hover { background: var(--border-soft); }
.scrape-mobile-menu__choice.is-active { color: var(--brand); border-color: color-mix(in srgb, var(--brand) 24%, transparent); background: var(--accent-soft); font-weight: 650; }
.scrape-mobile-menu__choice--wide { width: 100%; margin-top: 8px; }
.scrape-mobile-menu__tools {
  display: flex;
  justify-content: space-around;
  gap: 6px;
  margin-top: 8px;
  padding: 8px 4px 3px;
  border-top: 1px solid var(--border-soft);
}
.scrape-mobile-menu__tool {
  width: 34px;
  height: 32px;
  padding: 0;
  display: grid;
  place-items: center;
  border: 1px solid var(--border-soft);
  border-radius: var(--radius-xs);
  background: var(--surface);
  color: var(--text-muted);
  cursor: pointer;
}
.scrape-mobile-menu__tool:hover:not(:disabled) { color: var(--brand); border-color: color-mix(in srgb, var(--brand) 32%, var(--border)); background: color-mix(in srgb, var(--brand) 6%, var(--surface)); }
.scrape-mobile-menu__tool:disabled { opacity: .5; cursor: default; }
.scrape-sort-menu {
  min-width: 180px;
  padding: 4px;
  background: var(--surface);
  border: 1px solid var(--border);
  border-radius: var(--radius-sm);
  box-shadow: var(--shadow-pop);
}
.scrape-sort-menu__item {
  display: block;
  width: 100%;
  text-align: left;
  padding: 8px 10px;
  border: none;
  border-radius: var(--radius-xs);
  background: transparent;
  color: var(--text);
  cursor: pointer;
  font-size: 13px;
}
.scrape-sort-menu__item:hover {
  background: var(--border-soft);
}
.scrape-sort-menu__item--active {
  color: var(--brand);
  font-weight: 600;
  background: var(--accent-soft);
}
.scrape-match {
  display: flex;
  flex-direction: column;
  gap: 14px;
}
.scrape-match__source {
  display: flex;
  flex-direction: column;
  gap: 6px;
  padding: 10px 12px;
  border: 1px solid var(--border-soft);
  border-radius: var(--radius-md);
  background: linear-gradient(
    180deg,
    var(--tab-active-bg) 0%,
    color-mix(in srgb, var(--surface) 88%, var(--brand) 12%) 100%
  );
}
.scrape-match__source-label {
  font-size: 12px;
  font-weight: 700;
  color: var(--text-muted);
  letter-spacing: 0.02em;
}
.scrape-match__source-path {
  font-size: 13px;
  line-height: 1.55;
  color: var(--text);
  word-break: break-all;
}
.scrape-match__row {
  display: flex;
  align-items: center;
  gap: 8px;
  min-width: 0;
}
.scrape-match__type {
  width: 96px;
  flex: 0 0 96px;
}
.scrape-match__query {
  flex: 1 1 auto;
  min-width: 0;
}
.scrape-match__grid {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: 10px;
  max-height: calc(3 * 116px + 2 * 10px);
  overflow: auto;
  padding: 2px;
}
.scrape-match__card {
  display: flex;
  flex-direction: row;
  align-items: center;
  gap: 10px;
  text-align: left;
  padding: 8px;
  border-radius: var(--radius-sm);
  border: 1px solid var(--border);
  background: var(--surface);
  color: var(--text);
  cursor: pointer;
  overflow: hidden;
  min-width: 0;
  min-height: 0;
  height: 116px;
  box-sizing: border-box;
}
.scrape-match__card:hover {
  border-color: var(--tab-active-border);
}
.scrape-match__card--active {
  border-color: var(--brand);
  background: var(--tab-active-bg);
  box-shadow: none;
}
.scrape-match__card-poster {
  width: 66px;
  flex: 0 0 66px;
  height: 99px;
  border-radius: var(--radius-xs);
  background: var(--surface-sunken);
  overflow: hidden;
}
.scrape-match__card-poster--zoomable {
  cursor: zoom-in;
}
.scrape-match__card-poster--zoomable:hover {
  outline: 2px solid var(--brand);
  outline-offset: 1px;
}
.scrape-match__card-poster img {
  width: 100%;
  height: 100%;
  object-fit: cover;
  display: block;
}
.scrape-match__card-ph {
  width: 100%;
  height: 100%;
  display: grid;
  place-items: center;
  font-size: 10px;
  color: var(--text-muted);
}
.scrape-match__card-body {
  padding: 0;
  display: flex;
  flex-direction: column;
  justify-content: center;
  gap: 4px;
  min-width: 0;
  min-height: 0;
  flex: 1 1 auto;
}
.scrape-match__card-title {
  font-size: 12px;
  font-weight: 700;
  color: var(--text);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
  line-height: 1.2;
}
.scrape-match__card-sub {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 4px 6px;
  font-size: 11px;
  color: var(--text-muted);
  min-width: 0;
}
.scrape-match__card-id {
  font-variant-numeric: tabular-nums;
  color: var(--text-muted);
}
.scrape-match__hit-type {
  display: inline-flex;
  align-items: center;
  padding: 1px 6px;
  border-radius: var(--radius-pill);
  font-size: 11px;
  font-weight: 700;
  background: var(--surface-sunken);
  color: var(--text-regular);
}
.scrape-match__hit-type[data-type="tv"] {
  background: color-mix(in srgb, var(--brand) 18%, var(--surface));
  color: var(--brand-strong);
}
.scrape-match__hit-type[data-type="movie"] {
  background: color-mix(in srgb, var(--warning) 22%, var(--surface));
  color: color-mix(in srgb, var(--warning) 72%, var(--text));
}
.scrape-match__empty {
  grid-column: 1 / -1;
  margin: 16px 0;
  text-align: center;
  color: var(--text-muted);
  font-size: 13px;
}
.scrape-match__foot {
  display: flex;
  justify-content: flex-end;
  gap: 8px;
}
.scrape-match__clear {
  margin-right: auto;
}
@media (max-width: 560px) {
  .scrape-match__grid {
    grid-template-columns: repeat(2, minmax(0, 1fr));
    max-height: calc(4 * 116px + 3 * 10px);
  }
  .scrape-match__type {
    width: 84px;
    flex-basis: 84px;
  }
}
.scrape-poster-preview {
  position: fixed;
  inset: 0;
  z-index: calc(var(--z-modal) + 20);
  display: grid;
  place-items: center;
  padding: 24px;
  background: rgba(15, 23, 42, 0.72);
  cursor: zoom-out;
}
.scrape-poster-preview__img {
  max-width: min(420px, 92vw);
  max-height: 88vh;
  width: auto;
  height: auto;
  object-fit: contain;
  border-radius: var(--radius-control);
  box-shadow: 0 20px 50px rgba(0, 0, 0, 0.45);
  cursor: default;
}
</style>
