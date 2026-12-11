<script setup lang="ts">
import { computed, ref, watch } from "vue";
import { getApiErrorMessage } from "@/api/client";
import {
  fetchStrmRunEntries,
  fetchStrmRuns,
  type StrmRun,
  type StrmRunAction,
  type StrmRunPage,
} from "@/api/strm";
import AppModal from "@/components/base/AppModal.vue";
import AppSelect from "@/components/base/AppSelect.vue";
import SplitDialogFrame from "./SplitDialogFrame.vue";
import { formatTime, formatTimeShort } from "@/utils/format";

const props = defineProps<{
  tasks: readonly { value: number; label: string; lastScan?: string; lastSummary: string; scanning: boolean }[];
}>();
const emit = defineEmits<{ close: [] }>();

const actions: Record<StrmRunAction, string> = {
  created: "新增",
  updated: "改写",
  removed: "删除",
  uploaded: "上传",
  failed: "失败",
  protected: "保护跳过",
};
const statOptions = Object.entries(actions).map(([value, label]) => ({
  value: value as StrmRunAction,
  label,
}));
const sourceLabels = { scheduled: "定时调度", manual: "手动执行", automation: "自动联动" };
const statusLabels: Record<string, string> = {
  ok: "完成", partial: "部分失败", failed: "失败", protected: "保护跳过", stopped: "已停止",
  running: "执行中", interrupted: "执行中断",
};
const statusTones: Record<string, string> = {
  ok: "ok", partial: "warn", failed: "bad", protected: "warn",
  stopped: "neutral", running: "neutral", interrupted: "bad",
};
const kindLabels = { strm: "STRM", metadata: "元数据", directory: "目录" };
const scanModeLabels: Record<string, string> = {
  incremental_missing: "补缺", incremental_update: "更新", full_sync: "全量同步",
};

const taskId = ref<number | null>(props.tasks[0]?.value ?? null);
const currentTask = computed(() => props.tasks.find((task) => task.value === taskId.value));
const runs = ref<StrmRun[]>([]);
const runId = ref<number | null>(null);
const filter = ref<StrmRunAction | "">("");
const page = ref<StrmRunPage>();
const cursors = ref([0]);
const loading = ref(false);
const error = ref("");
let requestId = 0;
const currentRun = computed(() => runs.value.find((run) => run.id === runId.value));
const totalCount = computed(() => Object.values(page.value?.counts ?? {}).reduce((sum, count) => sum + (count ?? 0), 0));
function timeValue(value?: string) {
  if (!value) return NaN;
  return new Date(value.includes("T") ? value : value.replace(" ", "T")).getTime();
}

const runDuration = computed(() => {
  const run = currentRun.value;
  if (!run?.finished_at) return "";
  const ms = timeValue(run.finished_at) - timeValue(run.started_at);
  if (!Number.isFinite(ms) || ms <= 0) return "";
  const seconds = Math.round(ms / 1000);
  if (seconds < 60) return `${seconds} 秒`;
  const minutes = Math.floor(seconds / 60);
  const rest = seconds % 60;
  return rest ? `${minutes} 分 ${rest} 秒` : `${minutes} 分`;
});
const runMeta = computed(() => {
  const run = currentRun.value;
  if (!run) return "";
  const parts = [
    sourceLabels[run.source],
    run.mode === "branch" ? "分支扫描" : "全部目录",
    scanModeLabels[run.scan_mode] ?? run.scan_mode,
  ];
  if (run.finished_at) parts.push(`扫描 ${run.scanned} 项`);
  if (runDuration.value) parts.push(`用时 ${runDuration.value}`);
  return parts.join(" · ");
});

function statusTone(status: string) {
  return statusTones[status] ?? "neutral";
}

function actionCount(action: StrmRunAction) {
  return page.value?.counts[action] ?? 0;
}

async function loadEntries(after = 0, nextCursors = [0]) {
  if (taskId.value === null || runId.value === null) return;
  const request = ++requestId;
  loading.value = true;
  error.value = "";
  try {
    const entries = await fetchStrmRunEntries(taskId.value, runId.value, filter.value, after);
    if (request !== requestId) return;
    page.value = entries;
    cursors.value = nextCursors;
  } catch (err) {
    if (request !== requestId) return;
    page.value = undefined;
    cursors.value = [0];
    error.value = getApiErrorMessage(err, "读取同步账单明细失败");
  } finally {
    if (request === requestId) loading.value = false;
  }
}

async function loadHistory() {
  if (taskId.value === null) return;
  const previousRun = runId.value;
  const followLatest = previousRun === null || previousRun === runs.value[0]?.id;
  const request = ++requestId;
  loading.value = true;
  error.value = "";
  try {
    const history = await fetchStrmRuns(taskId.value);
    if (request !== requestId) return;
    runs.value = history;
    if (followLatest || !history.some((run) => run.id === previousRun)) {
      runId.value = history[0]?.id ?? null;
    }
    if (runId.value !== previousRun) {
      filter.value = "";
      cursors.value = [0];
    }
    if (runId.value === null) {
      page.value = undefined;
    } else {
      await loadEntries(cursors.value.at(-1) ?? 0, cursors.value);
    }
  } catch (err) {
    if (request === requestId) error.value = getApiErrorMessage(err, "读取同步账单失败");
  } finally {
    if (request === requestId) loading.value = false;
  }
}

function selectRun(value: number) {
  if (loading.value || runId.value === value) return;
  runId.value = value;
  filter.value = "";
  void loadEntries();
}

function selectFilter(value: StrmRunAction | "") {
  if (loading.value) return;
  const next = filter.value === value && value !== "" ? "" : value;
  if (filter.value === next) return;
  filter.value = next;
  void loadEntries();
}

function nextPage() {
  const after = page.value?.next_after;
  if (after) void loadEntries(after, [...cursors.value, after]);
}

function previousPage() {
  const previous = cursors.value.slice(0, -1);
  void loadEntries(previous.at(-1) ?? 0, previous);
}

function selectTask(value: string | number | boolean) {
  if (typeof value === "number") taskId.value = value;
}

watch(() => props.tasks, (tasks) => {
  if (!tasks.some((task) => task.value === taskId.value)) taskId.value = tasks[0]?.value ?? null;
});

watch(taskId, () => {
  requestId++;
  runs.value = [];
  runId.value = null;
  filter.value = "";
  page.value = undefined;
  cursors.value = [0];
  loading.value = false;
  error.value = "";
  void loadHistory();
}, { immediate: true, flush: "sync" });

watch(
  () => [currentTask.value?.value, currentTask.value?.lastScan, currentTask.value?.scanning] as const,
  ([id, lastScan, scanning], [previousID, previousScan, wasScanning]) => {
    if (id === undefined || id !== previousID) return;
    if ((lastScan && lastScan !== previousScan) || (wasScanning && !scanning)) {
      void loadHistory();
    }
  },
);
</script>

<template>
  <AppModal open bare size="split" @close="emit('close')">
    <SplitDialogFrame
      :aria-busy="loading"
      height="min(78vh, 720px)"
      min-height="520px"
      scroll-inside-on-mobile
      @close="emit('close')"
    >
      <template #side>
      <aside class="history-rail" aria-label="同步任务与执行记录">
        <h2 class="history-rail__title">同步账单</h2>
        <AppSelect
          class="history-task"
          :model-value="taskId"
          :options="tasks"
          :disabled="!tasks.length || loading"
          placeholder="选择 STRM 任务"
          aria-label="选择 STRM 任务"
          @update:model-value="selectTask"
        />
        <small v-if="currentTask?.lastScan && currentTask.lastSummary === '无变更'" class="history-rail__recent">
          {{ formatTimeShort(currentTask.lastScan) }} · 最近执行无变更
        </small>

        <div v-if="runs.length" class="history-rail__label">执行记录</div>
        <div v-if="runs.length" class="history-runs">
          <button
            v-for="run in runs"
            :key="run.id"
            type="button"
            class="history-run"
            :class="{ 'history-run--active': run.id === runId }"
            :aria-current="run.id === runId ? 'true' : undefined"
            :aria-label="`${formatTime(run.started_at)} · ${statusLabels[run.status] ?? run.status}`"
            :title="formatTime(run.started_at)"
            :disabled="loading"
            @click="selectRun(run.id)"
          >
            <time class="history-run__time" :datetime="run.started_at">{{ formatTime(run.started_at).replace(/^\d{4}-/, "") }}</time>
            <span class="history-run__side">
              <span class="history-dot" :data-tone="statusTone(run.status)" aria-hidden="true"></span>
              <span class="history-run__status">{{ statusLabels[run.status] ?? run.status }}</span>
            </span>
          </button>
        </div>
      </aside>
      </template>

      <section class="history-main">
        <header class="history-top">
          <time v-if="currentRun" class="history-date" :datetime="currentRun.started_at">{{ formatTime(currentRun.started_at) }}</time>
        </header>

        <div v-if="currentRun" class="history-report">
          <p class="history-meta">{{ runMeta }}</p>
          <p v-if="currentRun.reason" class="history-reason">{{ currentRun.reason }}</p>
        </div>

        <p v-if="error" class="history-state" role="alert">
          {{ error }}
          <button type="button" class="history-state__retry" @click="loadHistory">重试</button>
        </p>

        <template v-else-if="currentRun && page">
          <div class="history-stats" role="group" aria-label="按变更类型筛选">
            <button
              v-for="option in statOptions"
              :key="option.value"
              type="button"
              class="history-stat"
              :class="{
                'history-stat--active': filter === option.value,
                'history-stat--zero': actionCount(option.value) === 0,
              }"
              :aria-pressed="filter === option.value"
              :disabled="loading"
              @click="selectFilter(option.value)"
            >
              <b>{{ actionCount(option.value) }}</b>
              <span>{{ option.label }}</span>
            </button>
            <button
              type="button"
              class="history-all"
              :class="{ 'history-all--active': filter === '' }"
              :aria-pressed="filter === ''"
              :disabled="loading"
              @click="selectFilter('')"
            >全部 <b>{{ totalCount }}</b></button>
          </div>

          <div class="history-ledger" role="list">
            <div v-for="entry in page.items" :key="entry.id" class="history-entry" role="listitem">
              <div class="history-action">
                <span class="history-dot" :data-action="entry.action" aria-hidden="true"></span>
                {{ actions[entry.action] }}
              </div>
              <div class="history-path">
                <span dir="auto">{{ entry.path }}</span>
                <small class="history-path__sub">
                  {{ kindLabels[entry.kind] }}<template v-if="entry.reason"> · {{ entry.reason }}</template>
                </small>
                <small v-if="entry.previous_path" class="history-path__sub">原路径 {{ entry.previous_path }}</small>
              </div>
            </div>
            <p v-if="!page.items.length" class="history-state">
              {{ currentRun.status === "running" ? "本轮尚无已保存的明细" : "这一类暂无明细" }}
            </p>
          </div>

          <div v-if="cursors.length > 1 || page.next_after" class="history-pager">
            <button type="button" aria-label="上一页" :disabled="loading || cursors.length <= 1" @click="previousPage">‹</button>
            <span>第 {{ cursors.length }} 页</span>
            <button type="button" aria-label="下一页" :disabled="loading || !page.next_after" @click="nextPage">›</button>
          </div>
        </template>

        <p v-else-if="loading" class="history-state" role="status">正在读取账单…</p>
        <p v-else class="history-state">
          {{ taskId === null ? "暂无 STRM 任务" : "暂无有变更或异常的同步记录" }}
        </p>
      </section>
    </SplitDialogFrame>
  </AppModal>
</template>

<style scoped>
/* 左侧复用后台 sidebar 的渐变，深色主题由 token 自动加深 */
.history-rail {
  display: flex;
  flex-direction: column;
  min-width: 0;
  min-height: 0;
  padding: 22px 18px 18px;
  background: var(--admin-sidebar-bg);
  color: #fff;
}
.history-rail__title {
  margin: 0;
  color: #fff;
  font-size: 17px;
  font-weight: 650;
  letter-spacing: -.01em;
}
.history-task { margin-top: 15px; }
.history-task :deep(.select__trigger.select__trigger) {
  min-height: 32px;
  padding: 6px 10px;
  border-color: rgba(255, 255, 255, .22);
  background: rgba(255, 255, 255, .12);
  color: #fff;
}
.history-task :deep(.select__trigger.select__trigger:hover) { border-color: rgba(255, 255, 255, .42); }
.history-task :deep(.select__arrow.select__arrow),
.history-task :deep(.select__placeholder.select__placeholder) { color: rgba(255, 255, 255, .62); }
.history-rail__recent {
  display: block;
  margin-top: 7px;
  color: rgba(255, 255, 255, .55);
  font-size: 10.5px;
  line-height: 1.45;
}
.history-rail__label {
  margin: 20px 0 4px;
  color: rgba(255, 255, 255, .55);
  font-size: 10px;
  font-weight: 600;
  letter-spacing: .16em;
}
.history-runs {
  flex: 1 1 auto;
  min-height: 0;
  overflow: auto;
  margin: 0 -4px;
  padding: 0 4px;
}
.history-run {
  position: relative;
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  width: 100%;
  padding: 10px 8px 10px 10px;
  border: 0;
  border-bottom: 1px solid rgba(255, 255, 255, .13);
  background: none;
  color: #fff;
  text-align: left;
  cursor: pointer;
}
.history-run:hover { background: rgba(255, 255, 255, .08); }
.history-run--active { background: rgba(255, 255, 255, .15); }
.history-run--active::before {
  content: "";
  position: absolute;
  left: 0;
  top: 9px;
  bottom: 9px;
  width: 2px;
  border-radius: 2px;
  background: #fff;
}
.history-run:disabled { cursor: default; opacity: .75; }
.history-run__time {
  color: #fff;
  font-size: 12px;
  font-weight: 600;
  font-variant-numeric: tabular-nums;
  line-height: 1.4;
  white-space: nowrap;
}
.history-run__side {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  flex: 0 0 auto;
}
.history-run__status { color: rgba(255, 255, 255, .7); font-size: 10px; white-space: nowrap; }

.history-main {
  display: flex;
  flex-direction: column;
  min-width: 0;
  min-height: 0;
  padding: 16px 26px 16px;
  background: var(--surface);
}
.history-top {
  display: flex;
  align-items: center;
  gap: 10px;
  min-height: 32px;
  flex: 0 0 auto;
}
.history-report { flex: 0 0 auto; margin-top: 6px; }
.history-date {
  color: var(--text);
  font-size: 18px;
  font-weight: 650;
  font-variant-numeric: tabular-nums;
}
.history-dot {
  display: inline-block;
  flex: 0 0 auto;
  width: 6px;
  height: 6px;
  border-radius: 50%;
  background: var(--text-muted);
}
.history-rail .history-dot[data-tone="ok"] { background: #bbf7d0; }
.history-rail .history-dot[data-tone="warn"] { background: #fde68a; }
.history-rail .history-dot[data-tone="bad"] { background: #fecaca; }
.history-rail .history-dot[data-tone="neutral"] { background: rgba(255, 255, 255, .55); }
.history-dot[data-action="created"] { background: var(--success); }
.history-dot[data-action="updated"] { background: var(--brand); }
.history-dot[data-action="removed"],
.history-dot[data-action="failed"] { background: var(--danger); }
.history-dot[data-action="uploaded"] { background: #8b5cf6; }
.history-dot[data-action="protected"] { background: var(--warning); }
.history-meta {
  margin: 0;
  color: var(--text-muted);
  font-size: 11.5px;
  line-height: 1.5;
}
.history-reason {
  margin: 7px 0 0;
  color: var(--text-muted);
  font-size: 11.5px;
  line-height: 1.55;
  overflow-wrap: anywhere;
}

.history-stats {
  display: flex;
  align-items: flex-end;
  flex-wrap: wrap;
  gap: 30px;
  flex: 0 0 auto;
  margin-top: 16px;
  padding-bottom: 12px;
  border-bottom: 1px solid var(--border);
}
.history-stat {
  padding: 0;
  border: 0;
  background: none;
  color: var(--text);
  text-align: left;
  cursor: pointer;
}
.history-stat b {
  display: block;
  font-size: 24px;
  font-weight: 600;
  line-height: 1;
  letter-spacing: -.03em;
  font-variant-numeric: tabular-nums;
}
.history-stat span {
  display: block;
  margin-top: 6px;
  color: var(--text-muted);
  font-size: 10.5px;
  letter-spacing: .03em;
}
.history-stat:hover b,
.history-stat:hover span,
.history-stat--active b,
.history-stat--active span { color: var(--brand); }
.history-stat--zero b { color: var(--text-muted); }
.history-stat:disabled { cursor: default; opacity: .6; }
.history-all {
  margin-left: auto;
  padding: 0 0 4px;
  border: 0;
  background: none;
  color: var(--text-muted);
  font-size: 11.5px;
  cursor: pointer;
}
.history-all:hover:not(:disabled),
.history-all--active { color: var(--brand); }
.history-all b { color: var(--text-muted); font-weight: 400; }
.history-all:disabled { cursor: default; opacity: .55; }

.history-ledger {
  flex: 1 1 auto;
  min-height: 0;
  overflow: auto;
}
.history-entry {
  display: grid;
  grid-template-columns: 94px minmax(0, 1fr);
  gap: 14px;
  align-items: start;
  padding: 12px 0;
  border-bottom: 1px solid var(--border-soft);
}
.history-entry:hover { background: var(--surface-muted); }
.history-action {
  display: inline-flex;
  align-items: center;
  gap: 7px;
  color: var(--text);
  font-size: 12.5px;
  white-space: nowrap;
}
.history-path {
  display: grid;
  gap: 3px;
  min-width: 0;
  color: var(--text);
  font-size: 12.5px;
  line-height: 1.5;
  overflow-wrap: anywhere;
}
.history-path__sub {
  color: var(--text-muted);
  font-size: 10.8px;
  line-height: 1.45;
}
.history-state {
  display: flex;
  align-items: center;
  justify-content: center;
  gap: 10px;
  flex: 1 1 auto;
  min-height: 140px;
  margin: 0;
  padding: 24px;
  color: var(--text-muted);
  font-size: 12px;
  line-height: 1.6;
  text-align: center;
}
.history-state__retry {
  padding: 0;
  border: 0;
  background: none;
  color: var(--brand);
  font-size: 12px;
  cursor: pointer;
}
.history-state__retry:hover { text-decoration: underline; }

.history-pager {
  display: flex;
  align-items: center;
  justify-content: flex-end;
  gap: 10px;
  flex: 0 0 auto;
  padding-top: 12px;
  border-top: 1px solid var(--border);
  color: var(--text-muted);
  font-size: 10.8px;
}
.history-pager button {
  padding: 0;
  border: 0;
  background: none;
  color: var(--text-muted);
  font-size: 13px;
  cursor: pointer;
}
.history-pager button:hover:not(:disabled) { color: var(--text); }
.history-pager button:disabled { opacity: .3; cursor: not-allowed; }
.history-pager span { font-variant-numeric: tabular-nums; }

@media (max-width: 768px) {
  .history-rail { padding: 15px 16px; }
  .history-rail__label,
  .history-rail__recent { display: none; }

  .history-runs {
    display: flex;
    gap: 8px;
    overflow: auto;
    margin-top: 10px;
    padding-bottom: 2px;
    flex: 0 0 auto;
  }
  .history-run {
    min-width: 148px;
    margin: 0;
    padding: 9px;
    border: 1px solid rgba(255, 255, 255, .16);
    border-radius: var(--radius-sm);
  }
  .history-run--active::before { display: none; }
  .history-run--active { border-color: rgba(255, 255, 255, .4); }
  .history-reason {
    max-height: 4.65em;
    overflow-y: auto;
  }
}

@media (max-width: 600px) {
  .history-main { padding: 13px 14px; }
  .history-date { font-size: 15px; }
  .history-stats { gap: 18px; }
  .history-stat b { font-size: 21px; }
  .history-entry {
    grid-template-columns: 82px minmax(0, 1fr);
    gap: 10px;
  }
  .history-action { font-size: 11.5px; }
}

@media (max-width: 768px) and (max-height: 480px) {
  .history-rail {
    display: grid;
    grid-template-columns: auto minmax(0, 1fr);
    align-items: center;
    column-gap: 12px;
    padding-block: 8px;
  }
  .history-task { margin: 0 40px 0 0; }
  .history-runs { grid-column: 1 / -1; margin-top: 6px; }
  .history-main { padding-block: 8px 0; overflow-y: auto; }
  .history-top { min-height: 22px; }
  .history-reason { max-height: none; overflow: visible; }
  .history-stats { gap: 12px; margin-top: 8px; padding-bottom: 8px; }
  .history-ledger { flex: 1 0 auto; overflow: visible; }
  .history-pager {
    position: sticky;
    bottom: 0;
    padding-block: 8px;
    background: var(--surface);
  }
}
</style>
