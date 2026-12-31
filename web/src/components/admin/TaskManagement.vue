<script setup lang="ts">
import {
  computed,
  defineAsyncComponent,
  nextTick,
  onActivated,
  onDeactivated,
  onMounted,
  onUnmounted,
  reactive,
  ref,
  useId,
  watch,
  watchEffect,
} from "vue";
import { storeToRefs } from "pinia";
import { getApiErrorMessage } from "@/api/client";
import {
  SCAN_MODES,
  createStrmBranch,
  createStrmTask,
  deleteStrmBranch,
  deleteStrmTask,
  fetchStrmBranches,
  fetchStrmStartupRemaining,
  fetchStrmTasks,
  forceStopStrmTask,
  precheckStrmAccountRepair,
  repairStrmAccountReferences,
  runStrmTaskNow,
  toggleStrmTask,
  updateStrmBranch,
  updateStrmTask,
  type StrmBranch,
  type StrmAccountRepairPrecheck,
  type StrmRunMode,
  type StrmSettings,
  type StrmTask,
  type StrmTaskInput,
} from "@/api/strm";
import AppButton from "@/components/base/AppButton.vue";
import AppModal from "@/components/base/AppModal.vue";
import TaskTileDialog from "@/components/admin/TaskTileDialog.vue";
import TaskSourceTile from "@/components/admin/TaskSourceTile.vue";
import TaskPanelHeader from "@/components/admin/TaskPanelHeader.vue";
import AdminList from "@/components/admin/AdminList.vue";
import type { AdminListColumn } from "@/components/admin/adminList";
import SettingsHelpTooltip from "@/components/admin/SettingsHelpTooltip.vue";
import BusySpinner from "@/components/base/BusySpinner.vue";
import AppSelect from "@/components/base/AppSelect.vue";
import AppStateBlock from "@/components/base/AppStateBlock.vue";
import TimeWindowField from "@/components/base/TimeWindowField.vue";
import SettingsSegment from "@/components/admin/SettingsSegment.vue";
import StrmSignalBand from "@/components/admin/StrmSignalBand.vue";
import OrganizeSignalBand from "@/components/admin/OrganizeSignalBand.vue";
import AutomationSignalBand from "@/components/admin/AutomationSignalBand.vue";
import { emptyAutomationSignalStats } from "@/components/admin/automationSignal";
// StrmSettingsPanel 保持常驻挂载：新建 STRM 任务的默认扫描间隔依赖它加载的设置。
import StrmSettingsPanel from "@/components/admin/StrmSettingsPanel.vue";
import AdminEmptyState from "@/components/admin/AdminEmptyState.vue";
import AdminEnableToggle from "@/components/admin/AdminEnableToggle.vue";
import AccountFolderField from "@/components/admin/AccountFolderField.vue";
import AdminRunReport from "@/components/admin/AdminRunReport.vue";
import AdminRunActivity from "@/components/admin/AdminRunActivity.vue";
import AdminStartupBanner from "@/components/admin/AdminStartupBanner.vue";
import AdminStateBadge from "@/components/admin/AdminStateBadge.vue";
import type { AdminRunStatusVariant } from "@/components/admin/adminRunStatus";
import AdminTableActionBtn from "@/components/admin/AdminTableActionBtn.vue";
import AdminRowActions from "@/components/admin/AdminRowActions.vue";
import StrmRunHistoryDialog from "@/components/admin/StrmRunHistoryDialog.vue";
import AppTabBar from "@/components/base/AppTabBar.vue";
import BandMenuButton from "@/components/admin/band/BandMenuButton.vue";
import BandGuideOverlay from "@/components/admin/BandGuideOverlay.vue";
import FolderPickerModal from "@/components/file/FolderPickerModal.vue";
  // 重面板仅在对应 Tab 或抽屉首次打开时加载。
import type CacheRetentionPanelComponent from "@/components/admin/CacheRetentionPanel.vue";
import type MediaOrganizePanelComponent from "@/components/admin/MediaOrganizePanel.vue";
const CacheRetentionPanel = defineAsyncComponent(() => import("@/components/admin/CacheRetentionPanel.vue"));
const CacheSettingsPanel = defineAsyncComponent(() => import("@/components/admin/CacheSettingsPanel.vue"));
const AutomationPanel = defineAsyncComponent(() => import("@/components/admin/AutomationPanel.vue"));
const MediaOrganizePanel = defineAsyncComponent(() => import("@/components/admin/MediaOrganizePanel.vue"));
const MediaOrganizeSettings = defineAsyncComponent(() => import("@/components/admin/MediaOrganizeSettings.vue"));
import CacheSignalBand from "@/components/admin/CacheSignalBand.vue";
import AdminSettingsDrawer from "@/components/admin/AdminSettingsDrawer.vue";
import { useAdminPageLoading } from "@/composables/useAdminLoadingBar";
import { isStrmTaskEnabled, isStrmTaskScanning } from "@/composables/useStrmScanPlan";
import { useBandGuide, useBandVisible } from "@/composables/useBandVisible";
import { collapseBand, expandBand } from "@/utils/bandTransition";
import { useConditionalPolling } from "@/composables/useConditionalPolling";
import { useAccountPathLabel } from "@/composables/useAccountPathLabel";
import { findDustTarget, useDustRemoval } from "@/composables/useDustRemoval";
import { liveElapsedMs, useLiveElapsedClock } from "@/composables/useLiveElapsedClock";
import {
  applyTimeWindowFromTask,
  timeWindowPayload,
  useTimeWindowSchedule,
  type ScheduleMode,
} from "@/composables/useTimeWindowSchedule";
import { useSectionTabRoute } from "@/composables/useSectionTabRoute";
import { getAdminPageTabs } from "@/config/adminMenu";
import { useSettingsPageDirty } from "@/composables/useSettingsPageDirty";
import { readPanelSaving, type SettingsPanelExpose } from "@/composables/useSettingsForm";
import { useStartupCountdown } from "@/composables/useStartupCountdown";
import { confirm, showConfirm } from "@/composables/useConfirm";
import { toast } from "@/composables/useToast";
import { useAccountsStore } from "@/stores/accounts";
import { formatElapsedMs, formatTime } from "@/utils/format";
import "@/styles/admin-shared.css";
import "@/styles/admin-table.css";

const CACHE_TAB = "cache";
const STRM_TAB = "strm";
const ORGANIZE_TAB = "organize";
const AUTOMATION_TAB = "automation";
const DEFAULT_STRM_SCAN_INTERVAL_MINUTES = 6 * 60;
const tabs = getAdminPageTabs("tasks");

type DrawerKind = "strm" | "organize" | "cache";

const settingsDrawerOpen = ref(false);
const drawerKind = ref<DrawerKind>("strm");
// 抽屉内设置面板按 kind 首次打开才挂载，之后保持挂载（保留已加载数据与脏状态语义）。
const drawerKindsVisited = reactive<Record<DrawerKind, boolean>>({
  strm: false,
  organize: false,
  cache: false,
});

const retentionPanelRef = ref<InstanceType<typeof CacheRetentionPanelComponent> | null>(null);
const cacheBandRef = ref<InstanceType<typeof CacheSignalBand> | null>(null);
// 缓存页顶部仪表带的任务统计，由 CacheRetentionPanel 上报。
const cacheTaskStats = ref({ total: 0, enabled: 0, error: 0 });
const cacheStartupRemaining = ref(0);
const cacheSettingsRef = ref<SettingsPanelExpose | null>(null);
const strmSettingsRef = ref<SettingsPanelExpose | null>(null);
const organizePanelRef = ref<InstanceType<typeof MediaOrganizePanelComponent> | null>(null);
const automationPanelRef = ref<{
  openCreate: () => void;
  openRuns: () => void;
  canOpenBuilder: boolean;
} | null>(null);
const organizeSettingsRef = ref<SettingsPanelExpose | null>(null);

const accountsStore = useAccountsStore();
const { accounts } = storeToRefs(accountsStore);

const tasks = ref<StrmTask[]>([]);
const historyOpen = ref(false);
const historyTasks = computed(() => tasks.value.flatMap((task) => {
  if (!task.id) return [];
  return [{
    value: task.id,
    label: task.name,
    lastScan: task.last_scan,
    scanning: isStrmTaskScanning(task),
  }];
}));
const refreshing = ref(false);
const strmListReady = ref(false);
const strmTaskList = ref<HTMLElement | null>(null);

const strmColumns: AdminListColumn[] = [
  { key: "task", label: "任务", width: "20%", mobileWidth: "42%", truncate: true },
  { key: "path", label: "目录", width: "24%", hideOnMobile: true },
  { key: "last-scan", label: "最后扫描", width: "34%", minWidth: "280px", mobileWidth: "auto", mobileMinWidth: "160px" },
  { key: "actions", label: "操作", width: "22%" },
];

function setStrmTaskList(el: HTMLElement | null) {
  strmTaskList.value = el;
}

const { removeWithDust } = useDustRemoval();
const { remainingDisplay: startupRemainingDisplay, applyStartupRemaining } = useStartupCountdown();

const strmPanelDirty = ref(false);
const cachePanelDirty = ref(false);
const organizePanelDirty = ref(false);

watchEffect(() => {
  strmPanelDirty.value = (strmSettingsRef.value as SettingsPanelExpose | null)?.isDirty?.() ?? false;
});

watchEffect(() => {
  cachePanelDirty.value = (cacheSettingsRef.value as SettingsPanelExpose | null)?.isDirty?.() ?? false;
});

watchEffect(() => {
  organizePanelDirty.value = (organizeSettingsRef.value as SettingsPanelExpose | null)?.isDirty?.() ?? false;
});

const drawerDirty = computed(() => {
  if (drawerKind.value === "strm") return strmPanelDirty.value;
  if (drawerKind.value === "cache") return cachePanelDirty.value;
  return organizePanelDirty.value;
});

const settingsPageDirty = computed(() => settingsDrawerOpen.value && drawerDirty.value);

function revertDrawerSettings() {
  if (drawerKind.value === "strm") strmSettingsRef.value?.revert?.();
  else if (drawerKind.value === "cache") cacheSettingsRef.value?.revert?.();
  else organizeSettingsRef.value?.revert?.();
}

const { confirmDiscardChanges } = useSettingsPageDirty(settingsPageDirty, revertDrawerSettings);

const { activeTab, setActiveTab } = useSectionTabRoute(
  STRM_TAB,
  [STRM_TAB, CACHE_TAB, ORGANIZE_TAB, AUTOMATION_TAB],
  {
  beforeTabChange: async (_from, _to) => {
    if (!settingsDrawerOpen.value) return true;
    const ok = await confirmDiscardChanges(() => drawerDirty.value);
    if (!ok) return false;
    settingsDrawerOpen.value = false;
    return true;
  },
});
useAdminPageLoading(
  "tasks",
  computed(() => activeTab.value === STRM_TAB && (!strmListReady.value || refreshing.value) && !tasks.value.length),
);

  // 面板首次激活后保持挂载，避免初次进入时并发加载全部接口。
const tabsVisited = reactive<Record<string, boolean>>({});
watch(activeTab, (tab) => {
  tabsVisited[tab] = true;
}, { immediate: true });

const dialogOpen = ref(false);
const editingId = ref<number | null>(null);
const submitting = ref(false);
type StrmRepairPhase = "idle" | "prompt" | "loading" | "result";
const STRM_REPAIR_MIN_LOADING_MS = 3000;
const strmRepairPhase = ref<StrmRepairPhase>("idle");
const strmRepairLoadingTitle = ref("正在检测并关联…");
const strmRepairPrecheck = ref<StrmAccountRepairPrecheck | null>(null);
const strmRepairResult = ref<{ ok: boolean; updated?: number; message: string } | null>(null);
const pendingCreateBody = ref<StrmTaskInput | null>(null);
const showAdvanced = ref(false);
const pickerOpen = ref(false);

const branchDialogOpen = ref(false);
const branchLoading = ref(false);
const branchTask = ref<StrmTask | null>(null);
const branches = ref<StrmBranch[]>([]);
const branchPickerOpen = ref(false);
const branchForm = reactive({
  parent_id: "",
  path: "",
  branch_type: "base" as "base" | "temporary",
  recursive: true,
  retention_days: 30,
});

const branchRootAnchor = computed(() => {
  const task = branchTask.value;
  if (!task) return undefined;
  const path = (task.path || "/").replace(/\/+$/, "") || "/";
  const segs = path.split("/").filter(Boolean);
  return {
    parentId: task.parent_id || "0",
    path,
    label: segs[segs.length - 1] || "任务目录",
  };
});
const temporaryRetentionOptions = [
  { value: 10, label: "10天" },
  { value: 30, label: "30天" },
  { value: 90, label: "90天" },
  { value: 365, label: "1年" },
  { value: 0, label: "永久" },
];

type TaskForm = Omit<StrmTaskInput, "sync_metadata" | "schedule_mode"> & {
  time_window_mode: "always" | "custom";
  sync_metadata: string;
  schedule_mode: ScheduleMode;
};

const emptyForm = (): TaskForm => ({
  name: "",
  account_id: 0,
  parent_id: "0",
  path: "",
  recursive: true,
  scan_interval: DEFAULT_STRM_SCAN_INTERVAL_MINUTES,
  scan_mode: "incremental_update",
  extensions: "",
  output_folder: "",
  group_dir: "",
  api_interval: 200,
  exclude_dir_keywords: "",
  exclude_file_keywords: "",
  sync_metadata: "false",
  branch_check_enabled: false,
  time_window_enabled: false,
  time_start: "00:00",
  time_end: "23:59",
  schedule_mode: "window",
  time_window_mode: "always",
});

const form = reactive(emptyForm());
const groupDirId = useId();

const activeAccounts = computed(() => accounts.value.filter((a) => a.is_active));

// 信息面板（仪表带）显示/隐藏：按页签持久化；隐藏后可从 tab 栏的 ☰ 菜单叫回来。
const { hidden: bandHidden, hide: hideBand, show: showBand, mobile: bandIsMobile } = useBandVisible(activeTab);
const {
  ready: bandGuideReady,
  seen: bandGuideSeen,
  saving: bandGuideSaving,
  acknowledge: acknowledgeBandGuide,
} = useBandGuide();
const bandGuideOpen = ref(false);
const bandGuideTarget = ref<HTMLElement[] | null>(null);
let bandGuideFrame = 0;

// 隐藏时把面板「收进」tab 栏右侧的 ☰ 位置；再点 ☰ 反向展开。
function visibleBandElement(): HTMLElement | null {
  const list = Array.from(document.querySelectorAll<HTMLElement>(".signal-band"));
  return list.find((el) => el.offsetParent !== null) ?? list[0] ?? null;
}

function findBandGuideTargets(): HTMLElement[] | null {
  if (bandHidden.value) {
    const button = Array.from(document.querySelectorAll<HTMLElement>(".band-menu-btn"))
      .find((element) => element.getClientRects().length);
    return button ? [button] : null;
  }
  const band = visibleBandElement();
  if (!band) return null;
  const tools = band.querySelector<HTMLElement>(".signal-band__tools");
  if (!tools?.getClientRects().length) return null;
  const buttons = Array.from(tools.querySelectorAll<HTMLElement>("button"))
    .filter((button) => button.getClientRects().length);
  return buttons.length ? buttons : null;
}

function scheduleBandGuide() {
  if (bandIsMobile.value || !pageActive || bandGuideOpen.value || bandGuideFrame) return;
  if (!bandGuideReady.value || bandGuideSeen.value) return;
  bandGuideFrame = requestAnimationFrame(() => {
    bandGuideFrame = requestAnimationFrame(() => {
      bandGuideFrame = 0;
      if (bandIsMobile.value || !pageActive || bandGuideOpen.value || !bandGuideReady.value || bandGuideSeen.value) return;
      const targets = findBandGuideTargets();
      if (!targets) return;
      bandGuideTarget.value = targets;
      bandGuideOpen.value = true;
    });
  });
}

async function dismissBandGuide() {
  if (await acknowledgeBandGuide()) {
    bandGuideOpen.value = false;
    bandGuideTarget.value = null;
  }
}

async function handleHideBand(event?: MouseEvent) {
  const host = (event?.currentTarget as HTMLElement | undefined)?.closest<HTMLElement>(".signal-band") ?? visibleBandElement();
  await collapseBand(host);
  hideBand();
  toast.info("已隐藏信息面板，可从 ☰ 恢复");
}

async function handleShowBand() {
  showBand();
  await nextTick();
  await expandBand(visibleBandElement());
}

const strmSettingsSummary = ref<StrmSettings | null>(null);
const strmSettingsSummaryLoading = ref(false);

// 目录整理页仪表带的统计与产出，由 MediaOrganizePanel 上报。
const organizeTaskStats = ref({
  total: 0,
  running: 0,
  error: 0,
  organized: 0,
  skipped: 0,
  lastRunLabel: "尚未执行",
  successRate: null as number | null,
});
const organizeBandRef = ref<InstanceType<typeof OrganizeSignalBand> | null>(null);
const automationSignalStats = ref(emptyAutomationSignalStats());

const drawerTitle = computed(() => {
  if (drawerKind.value === "organize") return "整理设置";
  if (drawerKind.value === "cache") return "缓存设置";
  return "STRM 设置";
});
const drawerSaving = computed(() => {
  if (drawerKind.value === "strm") return readPanelSaving(strmSettingsRef.value?.saving);
  if (drawerKind.value === "cache") return readPanelSaving(cacheSettingsRef.value?.saving);
  return readPanelSaving(organizeSettingsRef.value?.saving);
});
const drawerCanSave = drawerDirty;

const metadataSyncOptions = [
  { value: "false", label: "关闭", description: "不读取或写入媒体元数据" },
  { value: "true", label: "开启", description: "同步标题、简介等媒体元数据" },
];

const STRM_TASKS_POLL_MS = 3000;

const tasksPolling = useConditionalPolling({
  intervalMs: STRM_TASKS_POLL_MS,
  tickWhen: () => activeTab.value === STRM_TAB,
  onTick: () => loadTasks(true),
  shouldPoll: () => activeTab.value === STRM_TAB && hasScanningTasks(),
});

const elapsedClock = useLiveElapsedClock();

watchEffect(() => {
  elapsedClock.sync(activeTab.value === STRM_TAB && hasScanningTasks());
});

const baseBranches = computed(() => branches.value.filter((b) => (b.branch_type || "temporary") === "base"));
const temporaryBranches = computed(() => branches.value.filter((b) => (b.branch_type || "temporary") !== "base"));

const branchDialogTitle = computed(() => {
  const name = branchTask.value?.name?.trim();
  return name ? `分支编辑 · ${name}` : "分支编辑";
});

const branchTypeTip = computed(() =>
  branchForm.branch_type === "base"
    ? "只扫描当前层，适合电影库等常新增内容的入口"
    : "递归扫描子目录，适合连载剧集；可设自动过期",
);

const hoveredTemporaryBranchId = ref<number | null>(null);
const hoveredTemporaryBranch = computed(
  () => temporaryBranches.value.find((b) => Number(b.id) === Number(hoveredTemporaryBranchId.value)) ?? null,
);

function branchDisplayPath(branch: StrmBranch): string {
  const rel = (branch.relative_path || "").trim().replace(/^\/+|\/+$/g, "");
  if (rel) return rel;
  const taskPath = (branchTask.value?.path || "/").replace(/\/+$/, "") || "/";
  const full = (branch.path || "").replace(/\/+$/, "");
  if (!full || taskPath === "/" || !full.startsWith(taskPath)) return full || "/";
  const suffix = full.slice(taskPath.length).replace(/^\//, "");
  return suffix || "（任务目录）";
}

function retentionSummaryLabel(branch: StrmBranch): string {
  const days = Number(branch.retention_days ?? 30);
  if (days <= 0) return "永久保留";
  return `保留 ${days} 天`;
}

function setHoveredTemporaryBranch(branch: StrmBranch) {
  hoveredTemporaryBranchId.value = branch.id ?? null;
}

function clearHoveredTemporaryBranch(branch: StrmBranch) {
  if (Number(hoveredTemporaryBranchId.value) === Number(branch.id)) {
    hoveredTemporaryBranchId.value = null;
  }
}

const scanModeOptions = SCAN_MODES.map((m) => ({
  value: m.value,
  label: m.label,
  description:
    m.value === "incremental_update"
      ? "写入新增或变化项，按规则清理失效 STRM"
      : m.value === "incremental_missing"
        ? "补齐缺失的 STRM 文件"
        : "重新生成全部，按规则清理失效 STRM",
}));
const { display: strmSourceDisplay } = useAccountPathLabel({
  accounts: () => accounts.value,
  accountId: () => form.account_id,
  path: () => form.path,
  showLeafOnly: true,
});
const strmRailFacts = computed(() => [
  { label: "数据来源", value: strmSourceDisplay.value || "未选择" },
  {
    label: "扫描方式",
    value: scanModeOptions.find((option) => option.value === form.scan_mode)?.label ?? "未设置",
  },
]);
const retentionSelectOptions = temporaryRetentionOptions.map((o) => ({ value: String(o.value), label: o.label }));

function defaultScanInterval(): number {
  return strmSettingsRef.value?.getDefaultScanInterval?.() ?? DEFAULT_STRM_SCAN_INTERVAL_MINUTES;
}

async function openSettingsDrawer(kind?: DrawerKind) {
  drawerKind.value =
    kind ??
    (activeTab.value === ORGANIZE_TAB
      ? "organize"
      : activeTab.value === CACHE_TAB
        ? "cache"
        : "strm");
  drawerKindsVisited[drawerKind.value] = true;
  settingsDrawerOpen.value = true;
  if (drawerKind.value === "organize") {
    await nextTick();
    if (organizeSettingsRef.value && !organizeSettingsRef.value.isDirty?.()) {
      await organizeSettingsRef.value.reload?.();
    }
  } else if (drawerKind.value === "cache") {
    await nextTick();
    if (cacheSettingsRef.value && !cacheSettingsRef.value.isDirty?.()) {
      await cacheSettingsRef.value.reload?.();
    }
  } else {
    await nextTick();
    if (strmSettingsRef.value && !strmSettingsRef.value.isDirty?.()) {
      await strmSettingsRef.value.reload?.();
    }
  }
}

const bandSettingsLabel = computed(() =>
  activeTab.value === CACHE_TAB ? "打开缓存设置" : activeTab.value === ORGANIZE_TAB ? "打开整理设置" : "打开STRM设置",
);

async function closeSettingsDrawer() {
  if (!(await confirmDiscardChanges(() => drawerDirty.value))) return;
  settingsDrawerOpen.value = false;
  if (drawerKind.value === "cache") void cacheBandRef.value?.reloadSettings?.();
  if (drawerKind.value === "organize") void organizeBandRef.value?.reloadSettings?.();
}

async function handleDrawerSave() {
  if (drawerKind.value === "strm") await strmSettingsRef.value?.save?.();
  else if (drawerKind.value === "cache") await cacheSettingsRef.value?.save?.();
  else await organizeSettingsRef.value?.save?.();
  if (drawerKind.value === "cache") void cacheBandRef.value?.reloadSettings?.();
  if (drawerKind.value === "organize") void organizeBandRef.value?.reloadSettings?.();
}

const { timeWindowDisplay, timePickerMode, onTimeWheelConfirm } = useTimeWindowSchedule(form, {
  allowManual: true,
});

const editingTask = computed(() => {
  if (!editingId.value) return null;
  return tasks.value.find((t) => t.id === editingId.value) ?? null;
});

const strmScheduleLockedReason = computed(() => {
  if (!editingTask.value?.automation_managed) return "";
  return "该 STRM 任务当前正被自动联动接管，不能直接改回全天或时间段；如需恢复定时，请先从相关自动联动中移除后再调整。";
});

function formatFileCount(count: number): string {
  if (!count) return "0";
  return count.toLocaleString();
}

function scanPhasePrimaryText(task: StrmTask): string {
  switch (task.scan_phase) {
    case "comparing_metadata":
      return "正在比对元数据";
    case "syncing_metadata":
      return "正在下载元数据";
    case "uploading_metadata":
      return "正在上传元数据";
    case "cleaning_metadata":
      return "正在清理本地元数据";
    default:
      return "正在扫描并生成 STRM";
  }
}

function isMetadataScanPhase(task: StrmTask): boolean {
  return task.scan_phase !== undefined && task.scan_phase !== "scanning";
}

function scanElapsedText(task: StrmTask): string {
  if (!isStrmTaskScanning(task)) return "";
  void elapsedClock.tick.value;
  const fromStart = liveElapsedMs(task.started_at, elapsedClock.tick.value);
  if (fromStart > 0) return formatElapsedMs(fromStart);
  const fallback = Number(task.current_duration_ms || 0);
  if (fallback > 0) return formatElapsedMs(fallback);
  return formatElapsedMs(1000);
}

function formatLastScan(value?: string): string {
  if (!value) return "未执行";
  const formatted = formatTime(value);
  return formatted === "-" ? "未执行" : formatted;
}

function scanStatusVariant(task: StrmTask): AdminRunStatusVariant {
  if (isStrmTaskScanning(task)) return "running";
  if (task.last_scan_status === "ok" || task.last_scan_status === "success") return "success";
  if (task.last_scan_status === "partial") return "warning";
  if (task.last_scan_status === "failed" || task.last_scan_status === "error" || task.last_scan_status === "protected") return "error";
  return "pending";
}

function lastScanPrimaryText(task: StrmTask): string {
  if (isStrmTaskScanning(task)) {
    const phase = scanPhasePrimaryText(task);
    const label = task.current_label?.trim();
    if (label) return `${phase} — ${label}`;
    return `${phase}…`;
  }
  return formatLastScan(task.last_scan);
}

function lastScanSummary(task: StrmTask): string {
  if (isStrmTaskScanning(task)) {
    const parts: string[] = [];
    if (isMetadataScanPhase(task)) {
      const total = Number(task.metadata_total || 0);
      const done = Number(task.metadata_done || 0);
      if (total > 0) {
        parts.push(`${done} / ${total}`);
      }
    } else {
      const dirs = Number(task.scanned_dirs || 0);
      const files = Number(task.scanned_files || 0);
      if (dirs > 0 || files > 0) {
        parts.push(`已扫 ${dirs} 目录 / ${formatFileCount(files)} 文件`);
      }
    }
    const elapsed = scanElapsedText(task);
    if (elapsed) parts.push(elapsed);
    return parts.length ? parts.join(" · ") : "处理中…";
  }
  if (!task.last_scan) return "";
  if (task.last_scan_status === "failed" || task.last_scan_status === "error") {
    return task.error_message?.trim() || "执行失败";
  }
  if (task.last_scan_status === "protected") {
    return task.error_message?.trim() || "安全保护阻止清理";
  }
  if (task.last_scan_status === "stopped") return "执行已停止";
  const parts: string[] = [];
  if (task.last_scan_status === "partial") parts.push(task.error_message?.trim() || "部分失败");
  const created = Number(task.generated_count || 0);
  const updated = Number(task.updated_count || 0);
  const deleted = Number(task.removed_count || 0);
  if (created > 0) parts.push(`新增 ${created}`);
  if (updated > 0) parts.push(`改写 ${updated}`);
  if (deleted > 0) parts.push(`删除 ${deleted}`);
  return parts.join(" · ") || "本地无变更";
}

function lastScanResultLabel(task: StrmTask): string {
  if (isStrmTaskScanning(task)) return "扫描中";
  if (!task.last_scan) return "未执行";
  switch (task.last_scan_status) {
    case "ok":
    case "success":
      return "成功";
    case "partial":
      return "部分失败";
    case "failed":
    case "error":
      return "失败";
    case "protected":
      return "未清理";
    case "stopped":
      return "已停止";
    default:
      return "已完成";
  }
}

function lastScanReportSummary(task: StrmTask): string {
  if (isStrmTaskScanning(task)) return "";
  const result = lastScanResultLabel(task);
  const summary = lastScanSummary(task).trim();
  if (!summary || summary === result) return "";
  if (summary.startsWith(result)) {
    return summary.slice(result.length).replace(/^[\s·—-]+/, "").trim();
  }
  if (result === "已停止" && summary === "执行已停止") return "";
  return summary;
}

function hasScanningTasks(): boolean {
  return tasks.value.some((t) => isStrmTaskScanning(t));
}

async function loadTasks(quiet = false) {
  if (!quiet) refreshing.value = true;
  try {
    tasks.value = await fetchStrmTasks();
    void loadStartupRemaining();
    tasksPolling.sync();
  } catch (e) {
    if (!quiet) toast.error(getApiErrorMessage(e, "加载 STRM 任务失败"));
  } finally {
    if (!quiet) refreshing.value = false;
    strmListReady.value = true;
  }
}

async function loadStartupRemaining() {
  try {
    const startup = await fetchStrmStartupRemaining();
    applyStartupRemaining(startup.startup_remaining ?? 0);
  } catch {
    /* 启动退避提示失败不阻断任务列表 */
  }
}

async function refreshAll() {
  await Promise.all([loadTasks(), accountsStore.loadAccounts()]);
}

function resetForm() {
  Object.assign(form, emptyForm());
  form.scan_interval = defaultScanInterval();
  showAdvanced.value = false;
}

function resetStrmRepairFlow() {
  strmRepairPhase.value = "idle";
  strmRepairLoadingTitle.value = "正在检测并关联…";
  strmRepairPrecheck.value = null;
  strmRepairResult.value = null;
  pendingCreateBody.value = null;
}

function sleep(ms: number) {
  return new Promise<void>((resolve) => {
    window.setTimeout(resolve, ms);
  });
}

function closeTaskDialog() {
  if (strmRepairPhase.value === "loading") return;
  dialogOpen.value = false;
  resetStrmRepairFlow();
}

function openCreate() {
  editingId.value = null;
  resetForm();
  resetStrmRepairFlow();
  dialogOpen.value = true;
}

function openEdit(task: StrmTask) {
  if (isStrmTaskScanning(task)) {
    toast.info("当前任务正在进行，请停止后再修改设置");
    return;
  }
  editingId.value = task.id ?? null;
  form.name = task.name;
  form.account_id = task.account_id;
  form.parent_id = task.parent_id;
  form.path = task.path;
  form.recursive = task.recursive;
  form.scan_interval = task.scan_interval || defaultScanInterval();
  form.scan_mode = task.scan_mode;
  form.extensions = task.extensions ?? "";
  form.output_folder = task.output_folder ?? "";
  form.group_dir = task.group_dir ?? "";
  form.api_interval = task.api_interval ?? 200;
  form.exclude_dir_keywords = task.exclude_dir_keywords ?? "";
  form.exclude_file_keywords = task.exclude_file_keywords ?? "";
  form.sync_metadata = task.sync_metadata ? "true" : "false";
  form.branch_check_enabled = !!task.branch_check_enabled;
  applyTimeWindowFromTask(form, task);
  showAdvanced.value = false;
  dialogOpen.value = true;
}

function onFolderPicked(payload: { accountId: number; parentId: string; path: string }) {
  form.account_id = payload.accountId;
  form.parent_id = payload.parentId;
  form.path = payload.path || "/";
  pickerOpen.value = false;
}

function buildTaskPayload(): StrmTaskInput {
  const name = form.name.trim();
  return {
    name,
    account_id: form.account_id,
    parent_id: form.parent_id,
    path: form.path,
    recursive: form.recursive,
    scan_interval: form.scan_interval,
    scan_mode: form.scan_mode,
    extensions: form.extensions,
    output_folder: form.output_folder.trim() || name,
    group_dir: form.group_dir.trim(),
    api_interval: Number(form.api_interval) || 0,
    exclude_dir_keywords: form.exclude_dir_keywords.trim(),
    exclude_file_keywords: form.exclude_file_keywords.trim(),
    sync_metadata: form.sync_metadata === "true",
    branch_check_enabled: form.branch_check_enabled,
    ...timeWindowPayload(form),
    schedule_mode: form.schedule_mode,
  };
}

async function finishCreateTask(body: StrmTaskInput) {
  await createStrmTask(body);
  dialogOpen.value = false;
  resetStrmRepairFlow();
  await loadTasks();
  toast.success("任务已创建");
}

async function runStrmRepairCheck() {
  const body = pendingCreateBody.value;
  const pre = strmRepairPrecheck.value;
  if (!body || !pre) return;

  const oldID = pre.old_account_id ?? 0;
  if (oldID <= 0) {
    strmRepairResult.value = {
      ok: false,
      message: "无法与当前账号关联。",
    };
    strmRepairPhase.value = "result";
    return;
  }

  strmRepairLoadingTitle.value = "正在检测并关联…";
  strmRepairPhase.value = "loading";
  try {
    const [repaired] = await Promise.all([
      repairStrmAccountReferences({
        account_id: body.account_id,
        old_account_id: oldID,
        parent_id: body.parent_id,
        recursive: body.recursive,
        output_folder: body.group_dir ? `${body.group_dir}/${body.output_folder}` : body.output_folder,
      }),
      sleep(STRM_REPAIR_MIN_LOADING_MS),
    ]);
    if (repaired.updated > 0) {
      strmRepairResult.value = {
        ok: true,
        updated: repaired.updated,
        message: `已成功关联并修复 ${repaired.updated} 个 STRM 文件。`,
      };
    } else {
      strmRepairResult.value = {
        ok: false,
        message: "未能修复 STRM 文件，请检查输出目录或稍后再试。",
      };
    }
    strmRepairPhase.value = "result";
  } catch (e) {
    strmRepairResult.value = {
      ok: false,
      message: getApiErrorMessage(e, "无法与当前账号关联"),
    };
    strmRepairPhase.value = "result";
  }
}

async function finishPendingTaskCreate() {
  const body = pendingCreateBody.value;
  if (!body) return;
  submitting.value = true;
  try {
    await finishCreateTask(body);
  } catch (e) {
    resetStrmRepairFlow();
    toast.error(getApiErrorMessage(e, "创建任务失败"));
  } finally {
    submitting.value = false;
  }
}

async function submitTask() {
  const name = form.name.trim();
  if (!name) {
    toast.error("请填写任务名称");
    return;
  }
  if (!form.account_id) {
    toast.error("请选择账号及目录");
    return;
  }
  if (!form.path.trim()) {
    toast.error("请选择源目录");
    return;
  }
  if (strmRepairPhase.value !== "idle") return;
  submitting.value = true;
  try {
    const body = buildTaskPayload();
    if (editingId.value) {
      await updateStrmTask(editingId.value, body);
      toast.success("任务已更新");
      dialogOpen.value = false;
      await loadTasks();
      return;
    }
    pendingCreateBody.value = body;
    strmRepairLoadingTitle.value = "正在检查输出目录…";
    strmRepairPhase.value = "loading";
    const pre = await precheckStrmAccountRepair({
      account_id: body.account_id,
      parent_id: body.parent_id,
      recursive: body.recursive,
      output_folder: body.group_dir ? `${body.group_dir}/${body.output_folder}` : body.output_folder,
    });
    if (!pre.needs_prompt) {
      await finishCreateTask(body);
      return;
    }
    strmRepairPrecheck.value = pre;
    strmRepairResult.value = null;
    strmRepairPhase.value = "prompt";
  } catch (e) {
    resetStrmRepairFlow();
    toast.error(getApiErrorMessage(e, "保存任务失败"));
  } finally {
    submitting.value = false;
  }
}

async function setTaskEnabled(task: StrmTask, enabled: boolean) {
  if (!task.id) return;
  if (enabled === isStrmTaskEnabled(task)) return;
  try {
    const updated = await toggleStrmTask(task.id);
    const idx = tasks.value.findIndex((t) => t.id === task.id);
    if (idx >= 0) tasks.value[idx] = updated;
    toast.success(updated.status === "paused" ? "任务已禁用" : "任务已启用");
  } catch (e) {
    toast.error(getApiErrorMessage(e, "切换状态失败"));
  }
}

function handleRunButtonClick(task: StrmTask) {
  if (task.branch_check_enabled) return;
  void handleRun(task, "full");
}

async function handleRun(task: StrmTask, mode: StrmRunMode = "auto") {
  if (!task.id) return;
  try {
    await runStrmTaskNow(task.id, mode);
    toast.success("已触发执行");
    await loadTasks(true);
    if (activeTab.value === STRM_TAB) tasksPolling.start();
  } catch (e) {
    const msg = getApiErrorMessage(e, "执行失败");
    if (msg.includes("已加入执行队列") || msg.includes("启动退避")) {
      toast.info(msg);
      await loadTasks(true);
      return;
    }
    toast.error(msg);
  }
}

async function handleForceStop(task: StrmTask) {
  if (!task.id) return;
  tasksPolling.stop();
  try {
    await forceStopStrmTask(task.id);
    toast.success("任务已强制停止，下次调度不受影响");
    await loadTasks(true);
  } catch (e) {
    toast.error(getApiErrorMessage(e, "强制停止失败"));
    tasksPolling.sync();
  }
}

async function handleDelete(task: StrmTask) {
  if (!task.id) return;
  const taskID = task.id;
  const result = await showConfirm({
    title: "删除 STRM 任务",
    message: `确定删除任务「${task.name}」及其同步账单吗？`,
    hint: "如需同时删除本地 STRM 文件，请勾选下方选项。",
    checkboxLabel: "同时删除本地 STRM 文件",
    icon: "trash",
    confirmText: "删除",
    danger: true,
  }).catch(() => null);
  if (!result || result.action !== "confirm") return;
  const deleteStrmFiles = !!result.checked;
  try {
    await removeWithDust({
      target: findDustTarget(strmTaskList.value, `strm-task-${taskID}`),
      container: strmTaskList.value,
      remove: async () => {
        await deleteStrmTask(taskID, deleteStrmFiles);
        tasks.value = tasks.value.filter((t) => t.id !== taskID);
      },
    });
    tasksPolling.sync();
    toast.success(deleteStrmFiles ? "任务和 STRM 文件已删除" : "任务已删除");
  } catch (e) {
    toast.error(getApiErrorMessage(e, "删除失败"));
  }
}

function resetBranchForm() {
  Object.assign(branchForm, {
    parent_id: "",
    path: "",
    branch_type: "base",
    recursive: true,
    retention_days: 30,
  });
}

const branchTypeOptions = [
  { value: "base", label: "入口分支" },
  { value: "temporary", label: "监控分支" },
];

function setBranchType(type: "base" | "temporary") {
  branchForm.branch_type = type;
  if (type === "base") {
    branchForm.recursive = false;
  } else {
    branchForm.recursive = true;
    branchForm.retention_days = branchForm.retention_days ?? 30;
  }
}

async function loadBranches() {
  if (!branchTask.value?.id) return;
  branchLoading.value = true;
  try {
    branches.value = await fetchStrmBranches(branchTask.value.id);
  } catch (e) {
    toast.error(getApiErrorMessage(e, "加载分支失败"));
  } finally {
    branchLoading.value = false;
  }
}

async function openBranchDialog() {
  if (!editingId.value) return;
  const task = tasks.value.find((t) => t.id === editingId.value);
  if (!task) return;
  branchTask.value = task;
  resetBranchForm();
  branchDialogOpen.value = true;
  await loadBranches();
}

function closeBranchDialog() {
  branchDialogOpen.value = false;
  branchTask.value = null;
  branches.value = [];
  hoveredTemporaryBranchId.value = null;
  resetBranchForm();
}

async function onBranchFolderPicked(payload: { accountId: number; parentId: string; path: string; dirs?: string[] }) {
  if (!branchTask.value?.id) return;
  const taskPath = (branchTask.value.path || "").replace(/\/+$/, "");
  const picked = (payload.path || "/").replace(/\/+$/, "") || "/";
  if (picked !== taskPath && !picked.startsWith(`${taskPath}/`)) {
    toast.error("分支目录必须在任务源目录下");
    branchPickerOpen.value = false;
    return;
  }
  branchPickerOpen.value = false;
  const branchType = branchForm.branch_type;
  try {
    await createStrmBranch(branchTask.value.id, {
      account_id: branchTask.value.account_id,
      parent_id: payload.parentId,
      path: picked,
      relative_dirs: payload.dirs ?? [],
      branch_type: branchType,
      recursive: branchType === "temporary",
      retention_days: branchType === "temporary" ? 30 : 0,
    });
    toast.success("分支已添加");
    await loadBranches();
  } catch (e) {
    toast.error(getApiErrorMessage(e, "添加分支失败"));
  }
}

async function updateBranchRetention(branch: StrmBranch) {
  if (!branchTask.value?.id || !branch.id) return;
  try {
    await updateStrmBranch(branchTask.value.id, branch.id, {
      retention_days: Number(branch.retention_days ?? 30),
    });
  } catch (e) {
    toast.error(getApiErrorMessage(e, "更新分支失败"));
    await loadBranches();
  }
}

async function removeBranch(branch: StrmBranch) {
  if (!branchTask.value?.id || !branch.id) return;
  try {
    await confirm({
      title: "删除分支",
      message: `确定删除分支「${branch.path}」吗？`,
      icon: "trash",
      confirmText: "删除",
      danger: true,
    });
  } catch {
    return;
  }
  try {
    await deleteStrmBranch(branchTask.value.id, branch.id);
    toast.success("分支已删除");
    await loadBranches();
  } catch (e) {
    toast.error(getApiErrorMessage(e, "删除分支失败"));
  }
}

let pageActive = false;
let activatedOnce = false;

function activatePage() {
  pageActive = true;
  document.addEventListener("visibilitychange", onVisibilityChange);
  if (activatedOnce && activeTab.value === STRM_TAB && strmListReady.value) void loadTasks(true);
  activatedOnce = true;
  if (activeTab.value === STRM_TAB) tasksPolling.sync();
  scheduleBandGuide();
}

function deactivatePage() {
  pageActive = false;
  tasksPolling.stop();
  document.removeEventListener("visibilitychange", onVisibilityChange);
  if (bandGuideFrame) cancelAnimationFrame(bandGuideFrame);
  bandGuideFrame = 0;
  bandGuideOpen.value = false;
  bandGuideTarget.value = null;
    // 离开 KeepAlive 任务页时收回 Teleport 抽屉，避免覆盖新页面。
  if (settingsDrawerOpen.value) {
    if (drawerDirty.value) revertDrawerSettings();
    settingsDrawerOpen.value = false;
  }
}

onMounted(async () => {
  await refreshAll();
  if (pageActive && activeTab.value === STRM_TAB) tasksPolling.sync();
  scheduleBandGuide();
});

onActivated(activatePage);
onDeactivated(deactivatePage);
onUnmounted(deactivatePage);

function onVisibilityChange() {
  if (pageActive && !document.hidden && activeTab.value === STRM_TAB) {
    void loadTasks(true);
    tasksPolling.sync();
  }
}

watch(activeTab, (tab) => {
  if (!pageActive) return;
  if (tab === STRM_TAB) {
    if (!refreshing.value) void loadTasks(true);
    tasksPolling.sync();
  } else {
    tasksPolling.stop();
  }
});

watch([bandGuideReady, bandGuideSeen, bandHidden, activeTab, bandIsMobile], () => {
  if (bandGuideOpen.value) {
    bandGuideOpen.value = false;
    bandGuideTarget.value = null;
  }
  scheduleBandGuide();
});
</script>

<template>
  <div class="settings strm-page">
    <AppTabBar :model-value="activeTab" :tabs="tabs" @update:model-value="setActiveTab" />

    <div v-if="tabsVisited[CACHE_TAB]" v-show="activeTab === CACHE_TAB">
      <div class="cache-task-panel">
        <CacheSignalBand
          v-if="!bandHidden"
          ref="cacheBandRef"
          :task-total="cacheTaskStats.total"
          :task-enabled="cacheTaskStats.enabled"
          :task-error="cacheTaskStats.error"
          @open-settings="openSettingsDrawer('cache')"
          @dismiss="handleHideBand"
        />
        <AdminStartupBanner :seconds="cacheStartupRemaining" />
        <section class="task-panel-card">
          <TaskPanelHeader
            title="缓存任务"
            description="定期预热目录列表缓存，减少浏览时的 API 请求。"
            watermark="CACHE"
            :count="cacheTaskStats.total"
          >
            <template #actions>
              <BandMenuButton
                :panel-hidden="bandHidden"
                :settings-label="bandSettingsLabel"
                @show-panel="handleShowBand"
                @open-settings="openSettingsDrawer()"
              />
              <AppButton
                class="task-panel-primary-action"
                type="button"
                variant="primary"
                @click="retentionPanelRef?.openCreate()"
              >
                添加任务
              </AppButton>
            </template>
          </TaskPanelHeader>
          <KeepAlive>
            <CacheRetentionPanel
              v-if="activeTab === CACHE_TAB"
              ref="retentionPanelRef"
              @stats="cacheTaskStats = $event"
              @startup="cacheStartupRemaining = $event"
            />
          </KeepAlive>
        </section>
      </div>
    </div>

    <div v-show="activeTab === STRM_TAB" class="strm-task-panel">
      <StrmSignalBand
        v-if="!bandHidden"
        :tasks="tasks"
        :settings="strmSettingsSummary"
        :settings-loading="strmSettingsSummaryLoading"
        @open-settings="openSettingsDrawer('strm')"
        @dismiss="handleHideBand"
      />
      <AdminStartupBanner :seconds="startupRemainingDisplay" />

      <section class="task-panel-card">
        <TaskPanelHeader
          title="STRM 任务"
          description="添加任务后，系统会定期扫描网盘目录并生成本地 .strm 播放链接文件。"
          watermark="STRM"
          :count="tasks.length"
        >
          <template #actions>
            <BandMenuButton
              :panel-hidden="bandHidden"
              :settings-label="bandSettingsLabel"
              @show-panel="handleShowBand"
              @open-settings="openSettingsDrawer()"
            />
            <AppButton class="task-panel-primary-action" type="button" variant="primary" @click="openCreate">添加任务</AppButton>
          </template>
        </TaskPanelHeader>

        <AdminEmptyState
          v-if="strmListReady && !refreshing && !tasks.length"
          icon="hand-play"
          title="还没有 STRM 任务"
        />

        <AdminList
          v-else-if="tasks.length"
          :columns="strmColumns"
          :rows="tasks"
          row-key="id"
          :row-detail="isStrmTaskScanning"
          :row-attrs="task => ({ 'data-dust-key': `strm-task-${task.id}` })"
          :body-ref="setStrmTaskList"
        >
          <template #head-last-scan>
            <div class="strm-scan-heading">
              <span>最后扫描</span>
              <AdminTableActionBtn icon="log" title="查看同步账单" @click="historyOpen = true" />
            </div>
          </template>
          <template #cell-task="{ row: task }">
            <div class="task-tile-main">
              <div class="strm-task-name">
                <span class="strm-task-name__text">{{ task.name }}</span>
                <AdminStateBadge
                  :tone="isStrmTaskEnabled(task) ? 'success' : 'muted'"
                  text-only
                  :aria-label="isStrmTaskEnabled(task) ? '已启用' : '已禁用'"
                >
                  {{ isStrmTaskEnabled(task) ? "ON" : "OFF" }}
                </AdminStateBadge>
              </div>
            </div>
          </template>
          <template #cell-path="{ row: task }">
            <div class="strm-task-path">{{ task.path }}</div>
          </template>
          <template #cell-last-scan="{ row: task }">
            <AdminRunReport
              :variant="scanStatusVariant(task)"
              :label="lastScanResultLabel(task)"
              :summary="lastScanReportSummary(task)"
            />
          </template>
          <template #row-detail="{ row: task }">
            <AdminRunActivity
              :variant="scanStatusVariant(task)"
              :primary="lastScanPrimaryText(task)"
              :summary="lastScanSummary(task)"
            />
          </template>
          <template #cell-actions="{ row: task }">
            <AdminRowActions>
              <div class="strm-task-actions">
                <AdminEnableToggle
                  :enabled="isStrmTaskEnabled(task)"
                  aria-label="任务启用切换"
                  @enable="setTaskEnabled(task, $event)"
                />
                <AdminTableActionBtn
                  v-if="isStrmTaskScanning(task)"
                  icon="stop"
                  title="强制停止"
                  danger
                  @click="handleForceStop(task)"
                />
                <div v-else class="strm-run-menu-wrap">
                  <AdminTableActionBtn
                    icon="play"
                    title="立即执行"
                    :no-tip="task.branch_check_enabled"
                    @click="handleRunButtonClick(task)"
                  />
                  <div v-if="task.branch_check_enabled" class="strm-run-menu">
                    <button type="button" @click="handleRun(task, 'full')">全部执行</button>
                    <button type="button" @click="handleRun(task, 'branch')">分支执行</button>
                  </div>
                </div>
                <AdminTableActionBtn icon="edit" title="修改" @click="openEdit(task)" />
                <AdminTableActionBtn icon="delete" title="删除" danger @click="handleDelete(task)" />
              </div>
              <template #menu>
                <button
                  type="button"
                  class="admin-row-actions__item"
                  @click="setTaskEnabled(task, !isStrmTaskEnabled(task))"
                >
                  {{ isStrmTaskEnabled(task) ? "禁用任务" : "启用任务" }}
                </button>
                <button
                  v-if="isStrmTaskScanning(task)"
                  type="button"
                  class="admin-row-actions__item admin-row-actions__item--danger"
                  @click="handleForceStop(task)"
                >
                  强制停止
                </button>
                <template v-else-if="task.branch_check_enabled">
                  <button type="button" class="admin-row-actions__item" @click="handleRun(task, 'full')">
                    全部执行
                  </button>
                  <button type="button" class="admin-row-actions__item" @click="handleRun(task, 'branch')">
                    分支执行
                  </button>
                </template>
                <button v-else type="button" class="admin-row-actions__item" @click="handleRun(task, 'full')">
                  立即执行
                </button>
                <button type="button" class="admin-row-actions__item" @click="openEdit(task)">修改</button>
                <button
                  type="button"
                  class="admin-row-actions__item admin-row-actions__item--danger"
                  @click="handleDelete(task)"
                >
                  删除
                </button>
              </template>
            </AdminRowActions>
          </template>
        </AdminList>
      </section>
    </div>

    <StrmRunHistoryDialog
      v-if="historyOpen"
      :tasks="historyTasks"
      @close="historyOpen = false"
    />

    <div v-if="tabsVisited[ORGANIZE_TAB]" v-show="activeTab === ORGANIZE_TAB">
      <div class="organize-task-panel">
        <OrganizeSignalBand
          v-if="!bandHidden"
          ref="organizeBandRef"
          :task-total="organizeTaskStats.total"
          :task-running="organizeTaskStats.running"
          :task-error="organizeTaskStats.error"
          :organized-count="organizeTaskStats.organized"
          :skipped-count="organizeTaskStats.skipped"
          :last-run-at="organizeTaskStats.lastRunLabel"
          :success-rate="organizeTaskStats.successRate"
          :refresh-pending="organizePanelRef?.refreshing ?? false"
          @refresh="organizePanelRef?.loadTasks()"
          @open-settings="openSettingsDrawer('organize')"
          @dismiss="handleHideBand"
        />
        <section class="task-panel-card">
          <TaskPanelHeader
            title="目录整理"
            description="添加整理任务后，可以预览整理目标，并在确认无误后手动执行。"
            watermark="ORGANIZE"
            :count="organizeTaskStats.total"
          >
            <template #actions>
              <BandMenuButton
                :panel-hidden="bandHidden"
                :settings-label="bandSettingsLabel"
                @show-panel="handleShowBand"
                @open-settings="openSettingsDrawer()"
              />
              <AppButton
                class="task-panel-primary-action"
                type="button"
                variant="primary"
                @click="organizePanelRef?.openCreate()"
              >
                添加任务
              </AppButton>
            </template>
          </TaskPanelHeader>
          <KeepAlive>
            <MediaOrganizePanel v-if="activeTab === ORGANIZE_TAB" ref="organizePanelRef" @stats="organizeTaskStats = $event" />
          </KeepAlive>
        </section>
      </div>
    </div>

    <div v-if="tabsVisited[AUTOMATION_TAB]" v-show="activeTab === AUTOMATION_TAB">
      <div class="automation-task-panel">
        <AutomationSignalBand
          v-if="!bandHidden"
          :stats="automationSignalStats"
          @open-runs="automationPanelRef?.openRuns()"
          @dismiss="handleHideBand"
        />
        <KeepAlive>
          <AutomationPanel
            v-if="activeTab === AUTOMATION_TAB"
            ref="automationPanelRef"
            @signal-stats="automationSignalStats = $event"
          >
            <template #head-actions>
              <BandMenuButton
                :panel-hidden="bandHidden"
                :show-settings="false"
                @show-panel="handleShowBand"
              />
              <AppButton
                v-if="automationPanelRef?.canOpenBuilder"
                class="task-panel-primary-action"
                type="button"
                variant="primary"
                @click="automationPanelRef?.openCreate()"
              >
                新增联动
              </AppButton>
            </template>
          </AutomationPanel>
        </KeepAlive>
      </div>
    </div>

    <AdminSettingsDrawer
      :open="settingsDrawerOpen"
      :title="drawerTitle"
      :saving="drawerSaving"
      :can-save="drawerCanSave"
      @close="closeSettingsDrawer"
      @cancel="closeSettingsDrawer"
      @save="handleDrawerSave"
    >
      <StrmSettingsPanel
        v-show="drawerKind === 'strm'"
        ref="strmSettingsRef"
        @updated="strmSettingsSummary = $event"
        @loading="strmSettingsSummaryLoading = $event"
      />
      <CacheSettingsPanel v-if="drawerKindsVisited.cache" v-show="drawerKind === 'cache'" ref="cacheSettingsRef" />
      <MediaOrganizeSettings v-if="drawerKindsVisited.organize" v-show="drawerKind === 'organize'" ref="organizeSettingsRef" />
    </AdminSettingsDrawer>

    <TaskTileDialog
      :open="dialogOpen"
      :title="editingId ? '编辑 STRM 任务' : '添加 STRM 任务'"
      banner-title="STRM任务"
      banner-sub="MEDIA SYNC"
      description="把网盘目录，变成 Emby 能识别的片库。"
      mark="STRM"
      :facts="strmRailFacts"
      @close="closeTaskDialog"
    >
      <form
        class="task-tile-form"
        autocomplete="off"
        :class="{ 'strm-form--repair-active': strmRepairPhase !== 'idle' }"
        @submit.prevent
      >
        <TaskSourceTile :account-id="form.account_id" :path="form.path" show-leaf-only @pick="pickerOpen = true" />

        <label class="task-tile">
          <span class="task-tile__label">任务名称</span>
          <input v-model="form.name" class="task-tile__input" placeholder="例如：电影库" autocomplete="off" />
        </label>

        <div class="task-tile">
          <span class="task-tile__label">扫描方式</span>
          <AppSelect v-model="form.scan_mode" :options="scanModeOptions" variant="cards" aria-label="扫描方式" />
        </div>

        <div class="task-tile">
          <div class="task-tile__label task-tile__label--with-help">
            <label :for="groupDirId">分组目录</label>
            <SettingsHelpTooltip title="分组目录说明" trigger="click">
              <p>分组目录是任务输出的上一级目录，可把多个任务归到同一个媒体库。</p>
              <p>留空时，任务目录直接生成在 STRM 根目录下。填写「电影」时，生成到「电影/任务名」，也支持「电影/港台」这样的多级目录。</p>
              <p>例如两个电影任务都填「电影」，Emby 只需添加这一个分组目录。</p>
            </SettingsHelpTooltip>
          </div>
          <input
            :id="groupDirId"
            v-model="form.group_dir"
            class="task-tile__input"
            placeholder="留空则生成在根目录"
            autocomplete="off"
          />
        </div>

        <div class="task-tile">
          <span class="task-tile__label">执行计划</span>
          <TimeWindowField
            :display="timeWindowDisplay"
            :start-time="form.time_start"
            :end-time="form.time_end"
            :all-day="form.time_window_mode === 'always'"
            :allow-manual="true"
            :mode="timePickerMode"
            :manual-locked="Boolean(strmScheduleLockedReason)"
            :manual-locked-reason="strmScheduleLockedReason || undefined"
            @confirm="onTimeWheelConfirm"
          />
        </div>

        <label class="task-tile task-tile--number">
          <span class="task-tile__label">额外间隔（ms）</span>
          <span class="task-tile__number">
            <input v-model.number="form.api_interval" type="number" min="0" max="5000" aria-label="额外 API 间隔（毫秒）" autocomplete="off" />
          </span>
        </label>

        <button type="button" class="task-tile task-tile--advanced" @click="showAdvanced = !showAdvanced">
          <span class="task-tile__label">高级设置</span>
          <span class="task-tile__advanced-row">4 项 <span class="task-tile__chev" :class="{ 'is-open': showAdvanced }">⌄</span></span>
        </button>

        <template v-if="showAdvanced">
          <label class="task-tile">
            <span class="task-tile__label">排除目录关键词</span>
            <input
              v-model="form.exclude_dir_keywords"
              class="task-tile__input"
              placeholder="sample;预告;花絮"
              autocomplete="off"
            />
          </label>

          <label class="task-tile">
            <span class="task-tile__label">排除文件关键词</span>
            <input
              v-model="form.exclude_file_keywords"
              class="task-tile__input"
              placeholder="sample;trailer;预告"
              autocomplete="off"
            />
          </label>

          <div class="task-tile">
            <span class="task-tile__label">同步元数据</span>
            <AppSelect v-model="form.sync_metadata" :options="metadataSyncOptions" variant="cards" aria-label="同步元数据" />
          </div>

          <div class="task-tile">
            <span class="task-tile__label">分支检查</span>
            <div class="task-tile__branch">
              <button
                type="button"
                class="task-tile__switch"
                :class="{ 'is-on': form.branch_check_enabled }"
                @click="form.branch_check_enabled = !form.branch_check_enabled"
              >
                <span class="task-tile__switch-dot" />
                <span>{{ form.branch_check_enabled ? "开启" : "关闭" }}</span>
              </button>
              <button
                type="button"
                class="task-tile__branch-edit"
                title="编辑分支"
                :disabled="!editingId"
                @click="openBranchDialog"
              >
                <svg viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                  <path d="M3 4h10" />
                  <path d="M3 8h10" />
                  <path d="M3 12h6" />
                  <path d="M11.5 10.5v3" />
                  <path d="M10 12h3" />
                </svg>
              </button>
            </div>
          </div>
        </template>

        <div v-if="strmRepairPhase !== 'idle'" class="strm-repair-overlay">
          <div v-if="strmRepairPhase === 'prompt'" class="strm-repair-panel">
            <p class="strm-repair-panel__message">
              输出目录「{{ pendingCreateBody?.output_folder }}」已存在，是否检测与当前账号能否关联？
            </p>
            <div class="strm-repair-panel__actions">
              <AppButton type="button" variant="secondary" :disabled="submitting" @click="finishPendingTaskCreate">
                忽略，直接创建
              </AppButton>
              <AppButton type="button" variant="primary" @click="runStrmRepairCheck">检测，尝试关联</AppButton>
            </div>
          </div>

          <div v-else-if="strmRepairPhase === 'loading'" class="strm-repair-loading">
            <BusySpinner variant="notch" :size="40" color="var(--brand)" />
            <div class="strm-repair-loading__title">{{ strmRepairLoadingTitle }}</div>
          </div>

          <div v-else-if="strmRepairPhase === 'result'" class="strm-repair-panel">
            <p
              class="strm-repair-panel__result"
              :class="strmRepairResult?.ok ? 'strm-repair-panel__result--ok' : 'strm-repair-panel__result--fail'"
            >
              {{ strmRepairResult?.message }}
            </p>
            <div class="strm-repair-panel__actions">
              <AppButton
                type="button"
                variant="primary"
                :disabled="submitting"
                @click="finishPendingTaskCreate"
              >
                {{ submitting ? "处理中…" : strmRepairResult?.ok ? "确定" : "仍要创建" }}
              </AppButton>
            </div>
          </div>
        </div>
      </form>
      <template v-if="strmRepairPhase === 'idle'" #footer>
        <AppButton type="button" variant="primary" :disabled="submitting" @click="submitTask">
          {{ submitting ? "保存中…" : "保存" }}
        </AppButton>
      </template>
    </TaskTileDialog>

    <AppModal :open="branchDialogOpen" size="branch" :title="branchDialogTitle" @close="closeBranchDialog">
      <div class="strm-branch-dialog">
        <section class="strm-branch-add-card">
          <div class="strm-branch-add-card__head">
            <span class="strm-branch-add-card__title">添加分支</span>
            <span class="strm-branch-add-card__tip">{{ branchTypeTip }}</span>
          </div>

          <div class="strm-branch-add-card__toolbar">
            <SettingsSegment
              :model-value="branchForm.branch_type"
              label="分支类型"
              :options="branchTypeOptions"
              @update:model-value="setBranchType($event as 'base' | 'temporary')"
            />

            <AccountFolderField
              wrapper-class="strm-branch-add-card__path"
              placeholder="选择分支目录"
              title="请选择任务目录下的分支"
              @browse="branchPickerOpen = true"
            />
          </div>
        </section>

        <AppStateBlock v-if="branchLoading" message="加载分支中…" loading min-height="160px" />

        <div v-else class="strm-branch-columns">
          <section class="strm-branch-column">
            <div class="strm-branch-column__head">
              <div class="strm-branch-column__title">
                <span>入口分支</span>
                <span class="strm-branch-column__badge">{{ baseBranches.length }}</span>
              </div>
              <span class="strm-branch-column__desc">只扫一层，老目录跳过</span>
            </div>
            <div v-if="!baseBranches.length" class="strm-branch-empty">
              <p>暂无入口分支</p>
              <span>例如把「电影」目录添为入口，只关注新增内容</span>
            </div>
            <ul v-else class="strm-branch-list">
              <li v-for="branch in baseBranches" :key="branch.id" class="strm-branch-row">
                <div class="strm-branch-row__main">
                  <span class="strm-branch-row__path" :title="branch.path">{{ branchDisplayPath(branch) }}</span>
                  <span v-if="branch.source === 'auto'" class="strm-branch-tag">自动</span>
                </div>
                <span class="strm-branch-row__slot" aria-hidden="true" />
                <button type="button" class="strm-branch-row__delete" title="删除分支" @click="removeBranch(branch)">
                  <svg viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.6" aria-hidden="true">
                    <path d="M3 4h10" stroke-linecap="round" />
                    <path d="M6 4V3.2c0-.7.5-1.2 1.2-1.2h1.6c.7 0 1.2.5 1.2 1.2V4" />
                    <path d="M5 6v7c0 .6.4 1 1 1h4c.6 0 1-.4 1-1V6" />
                  </svg>
                </button>
              </li>
            </ul>
          </section>

          <section class="strm-branch-column">
            <div class="strm-branch-column__head">
              <div class="strm-branch-column__title">
                <span>监控分支</span>
                <span class="strm-branch-column__badge">{{ temporaryBranches.length }}</span>
              </div>
              <span
                class="strm-branch-column__meta"
                :class="{ 'strm-branch-column__meta--preview': hoveredTemporaryBranch }"
              >
                {{
                  hoveredTemporaryBranch
                    ? retentionSummaryLabel(hoveredTemporaryBranch)
                    : "递归扫描，可设保留期"
                }}
              </span>
            </div>
            <div v-if="!temporaryBranches.length" class="strm-branch-empty">
              <p>暂无监控分支</p>
              <span>适合连载剧集；入口下发现新剧集目录也会自动加入</span>
            </div>
            <ul v-else class="strm-branch-list">
              <li v-for="branch in temporaryBranches" :key="branch.id" class="strm-branch-row">
                <div class="strm-branch-row__main">
                  <span class="strm-branch-row__path" :title="branch.path">{{ branchDisplayPath(branch) }}</span>
                  <span v-if="branch.source === 'auto'" class="strm-branch-tag">自动</span>
                </div>
                <AppSelect
                  class="strm-branch-retention-select"
                  :model-value="String(branch.retention_days ?? 30)"
                  :options="retentionSelectOptions"
                  @update:model-value="
                    branch.retention_days = Number($event);
                    updateBranchRetention(branch);
                  "
                  @mouseenter="setHoveredTemporaryBranch(branch)"
                  @mouseleave="clearHoveredTemporaryBranch(branch)"
                  @focus="setHoveredTemporaryBranch(branch)"
                  @blur="clearHoveredTemporaryBranch(branch)"
                />
                <button type="button" class="strm-branch-row__delete" title="删除分支" @click="removeBranch(branch)">
                  <svg viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.6" aria-hidden="true">
                    <path d="M3 4h10" stroke-linecap="round" />
                    <path d="M6 4V3.2c0-.7.5-1.2 1.2-1.2h1.6c.7 0 1.2.5 1.2 1.2V4" />
                    <path d="M5 6v7c0 .6.4 1 1 1h4c.6 0 1-.4 1-1V6" />
                  </svg>
                </button>
              </li>
            </ul>
          </section>
        </div>
      </div>
    </AppModal>

    <FolderPickerModal
      :open="pickerOpen"
      selectable-account
      :accounts="activeAccounts"
      :account-id="form.account_id || null"
      :initial-path="form.path"
      @close="pickerOpen = false"
      @resolve="onFolderPicked"
    />

    <FolderPickerModal
      v-if="branchTask"
      :open="branchPickerOpen"
      :account-id="branchTask.account_id"
      :accounts="activeAccounts"
      :root-anchor="branchRootAnchor"
      title="选择分支目录"
      confirm-text="选择该分支"
      @close="branchPickerOpen = false"
      @resolve="onBranchFolderPicked"
    />

    <BandGuideOverlay
      :open="bandGuideOpen"
      :targets="bandGuideTarget"
      :saving="bandGuideSaving"
      :show-settings="activeTab !== AUTOMATION_TAB"
      :panel-hidden="bandHidden"
      @acknowledge="dismissBandGuide"
    />
  </div>
</template>

<style scoped>
.settings {
  padding-bottom: 24px;
}

.strm-task-panel,
.cache-task-panel,
.organize-task-panel,
.automation-task-panel {
  display: flex;
  flex-direction: column;
  gap: 16px;
}

.task-panel-card {
  border: 1px solid var(--border-soft);
  border-radius: var(--radius-md);
  background: var(--surface);
  box-shadow: var(--shadow-card);
  overflow: visible;
}

.task-panel-card :deep(.admin-empty-state) {
  border: 0;
  border-radius: 0;
  background: transparent;
}

.strm-scan-heading {
  position: relative;
  display: flex;
  align-items: center;
  gap: 6px;
  width: max-content;
  white-space: nowrap;
}

.strm-scan-heading :deep(.aatip) {
  position: absolute;
  top: 50%;
  left: calc(100% + 4px);
  transform: translateY(-50%);
}

.strm-scan-heading :deep(.admin-table__action-btn) {
  width: 28px;
  height: 28px;
}

.task-tile-main {
  min-width: 0;
}

.strm-task-name {
  display: flex;
  align-items: center;
  gap: 8px;
  min-width: 0;
}

.strm-task-name__text {
  flex: 0 1 auto;
  min-width: 0;
  font-weight: 700;
  color: var(--text);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.strm-task-path {
  display: block;
  color: var(--text-muted);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.strm-task-actions {
  display: flex;
  flex-wrap: nowrap;
  justify-content: flex-start;
  align-items: center;
  gap: 8px;
}

.strm-run-menu-wrap {
  position: relative;
  display: inline-flex;
}

.strm-run-menu-wrap::after {
  content: "";
  position: absolute;
  left: 0;
  right: 0;
  top: 100%;
  height: 14px;
  z-index: 24;
}

.strm-run-menu {
  position: absolute;
  right: 0;
  top: calc(100% + 12px);
  display: flex;
  flex-direction: column;
  gap: 2px;
  min-width: 112px;
  padding: 6px;
  border: 1px solid var(--border-soft);
  border-radius: var(--radius-sm);
  background: var(--surface);
  box-shadow: var(--shadow-pop);
  opacity: 0;
  pointer-events: none;
  transform: translateY(-4px);
  transition: opacity 0.16s ease, transform 0.16s ease;
  white-space: normal;
  z-index: 30;
}

.strm-run-menu-wrap:hover .strm-run-menu {
  opacity: 1;
  pointer-events: auto;
  transform: translateY(0);
}

.strm-run-menu button {
  display: block;
  width: 100%;
  box-sizing: border-box;
  border: none;
  border-radius: var(--radius-xs);
  background: transparent;
  color: var(--text-muted);
  cursor: pointer;
  font-size: 13px;
  padding: 8px 10px;
  text-align: left;
  white-space: nowrap;
}

.strm-run-menu button:hover {
  background: var(--surface-sunken);
  color: var(--brand);
}

@media (max-width: 768px) {
  .strm-branch-columns {
    grid-template-columns: 1fr;
  }
}

.strm-form--repair-active > :not(.strm-repair-overlay) {
  visibility: hidden;
  pointer-events: none;
}

.strm-repair-overlay {
  position: absolute;
  inset: 0;
  z-index: 2;
  display: flex;
  align-items: center;
  justify-content: center;
  padding: 24px 16px;
  background: var(--surface);
}

.strm-repair-panel {
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 20px;
  width: 100%;
  max-width: 420px;
  text-align: center;
}

.strm-repair-panel__message {
  margin: 0;
  font-size: 15px;
  line-height: 1.6;
  color: var(--text);
}

.strm-repair-panel__result {
  margin: 0;
  font-size: 15px;
  line-height: 1.6;
}

.strm-repair-panel__result--ok {
  color: var(--success);
}

.strm-repair-panel__result--fail {
  color: var(--warning, var(--text));
}

.strm-repair-panel__actions {
  display: flex;
  flex-wrap: wrap;
  gap: 10px;
  justify-content: center;
}

.strm-repair-loading {
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: 14px;
  min-height: 220px;
  padding: 32px 16px;
}

.strm-repair-loading__title {
  font-size: 15px;
  color: var(--text);
}

.strm-branch-dialog {
  display: flex;
  flex-direction: column;
  gap: 14px;
  flex: 1;
  min-height: 0;
}

.strm-branch-add-card {
  padding: 14px;
  border: 1px solid var(--border-soft);
  border-radius: var(--radius-md);
  background: var(--surface);
}

.strm-branch-add-card__head {
  display: flex;
  align-items: baseline;
  justify-content: space-between;
  gap: 12px;
  margin-bottom: 12px;
}

.strm-branch-add-card__title {
  font-size: 14px;
  font-weight: 600;
  color: var(--text);
}

.strm-branch-add-card__tip {
  font-size: 12px;
  color: var(--text-muted);
  text-align: right;
}

.strm-branch-add-card__toolbar {
  display: grid;
  grid-template-columns: auto minmax(0, 1fr);
  gap: 10px;
  align-items: center;
}

.strm-branch-add-card__path {
  min-width: 0;
}

.strm-branch-retention-select {
  width: 100%;
  min-width: 0;
}

.strm-branch-columns {
  display: grid;
  grid-template-columns: minmax(0, 1fr) minmax(0, 1fr);
  gap: 12px;
  flex: 1;
  min-height: 0;
}

.strm-branch-column {
  display: flex;
  flex-direction: column;
  min-width: 0;
  min-height: 280px;
  border: 1px solid var(--border-soft);
  border-radius: var(--radius-md);
  background: var(--surface);
  overflow: hidden;
}

.strm-branch-column__head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  padding: 10px 12px;
  border-bottom: 1px solid var(--border-soft);
  background: color-mix(in srgb, var(--surface-sunken) 65%, var(--surface));
}

.strm-branch-column__title {
  display: inline-flex;
  align-items: center;
  gap: 8px;
  font-size: 14px;
  font-weight: 600;
  color: var(--text);
}

.strm-branch-column__badge {
  min-width: 22px;
  padding: 0 7px;
  border-radius: var(--radius-pill);
  background: color-mix(in srgb, var(--brand) 12%, var(--surface));
  color: var(--brand);
  font-size: 12px;
  font-weight: 600;
  text-align: center;
}

.strm-branch-column__desc,
.strm-branch-column__meta {
  font-size: 12px;
  color: var(--text-muted);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
  max-width: 46%;
}

.strm-branch-column__meta {
  padding: 2px 8px;
  border-radius: var(--radius-pill);
  background: color-mix(in srgb, var(--brand) 10%, transparent);
  color: var(--brand);
  font-weight: 500;
}

.strm-branch-column__meta--preview {
  background: color-mix(in srgb, var(--success) 12%, transparent);
  color: var(--success);
}

.strm-branch-empty {
  flex: 1;
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: 6px;
  padding: 28px 16px;
  text-align: center;
}

.strm-branch-empty p {
  margin: 0;
  font-size: 13px;
  font-weight: 500;
  color: var(--text-muted);
}

.strm-branch-empty span {
  font-size: 12px;
  color: var(--text-muted);
  line-height: 1.5;
  max-width: 220px;
}

.strm-branch-list {
  list-style: none;
  margin: 0;
  padding: 0;
  overflow: auto;
  flex: 1;
  min-height: 0;
}

.strm-branch-row {
  display: grid;
  grid-template-columns: minmax(0, 1fr) 112px auto;
  gap: 8px;
  align-items: center;
  min-height: 42px;
  padding: 6px 10px;
  border-bottom: 1px solid var(--border-soft);
}

.strm-branch-row__slot {
  min-width: 0;
}

.strm-branch-row :deep(.select__trigger) {
  padding: 4px 8px;
  font-size: 12px;
  min-height: 32px;
}

.strm-branch-row:last-child {
  border-bottom: none;
}

.strm-branch-row__main {
  display: flex;
  align-items: center;
  gap: 6px;
  min-width: 0;
}

.strm-branch-row__path {
  flex: 1;
  min-width: 0;
  font-size: 13px;
  color: var(--text);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.strm-branch-tag {
  flex-shrink: 0;
  padding: 1px 6px;
  border-radius: 4px;
  background: color-mix(in srgb, var(--info) 12%, var(--surface));
  color: var(--info);
  font-size: 11px;
  font-weight: 600;
}

.strm-branch-row__delete {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 32px;
  height: 32px;
  padding: 0;
  border: none;
  border-radius: var(--radius-sm);
  background: transparent;
  color: var(--text-muted);
  cursor: pointer;
  transition: background 0.15s, color 0.15s;
}

.strm-branch-row__delete svg {
  width: 16px;
  height: 16px;
}

.strm-branch-row__delete:hover {
  background: color-mix(in srgb, var(--danger) 10%, transparent);
  color: var(--danger);
}

@media (max-width: 768px) {
  .task-panel-primary-action {
    position: fixed;
    right: max(14px, calc(env(safe-area-inset-right) + 14px));
    bottom: calc(16px + env(safe-area-inset-bottom));
    z-index: 60;
    min-height: 44px;
    padding: 0 18px;
    border-radius: 999px;
    box-shadow: 0 8px 24px color-mix(in srgb, var(--brand) 32%, transparent);
  }

  .task-panel-primary-action:disabled {
    box-shadow: none;
  }
}

</style>
