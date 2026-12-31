<script setup lang="ts">
import { computed, defineAsyncComponent, onActivated, onDeactivated, ref, shallowRef, watch } from "vue";
import { clearCache } from "@/api/cache";
import { getApiErrorMessage } from "@/api/client";
import { fetchDashboardOverview, type DashboardOverview } from "@/api/dashboard";
import { fetchStrmTasks, type StrmTask } from "@/api/strm";
import type { LogStats } from "@/api/logs";
import { notificationSummary } from "@/api/notifications";
import AppTabBar from "@/components/base/AppTabBar.vue";
import SvgIcon from "@/components/icons/SvgIcon.vue";
import { useAdminPageLoading } from "@/composables/useAdminLoadingBar";
import { useConditionalPolling } from "@/composables/useConditionalPolling";
import { useNotificationBadge } from "@/composables/useNotificationBadge";
import { useSectionTabRoute } from "@/composables/useSectionTabRoute";
import { toast } from "@/composables/useToast";
import { getAdminPageTabs } from "@/config/adminMenu";
import { formatRelativeTimeAgo, formatRunTimeText } from "@/utils/format";
import { dashboardAccounts, dashboardActivity, states } from "./dashboardOverview";
import DashboardAccounts from "./DashboardAccounts.vue";
import DashboardStrm from "./DashboardStrm.vue";
import DashboardAurora from "./DashboardAurora.vue";
import DashboardSignals from "./DashboardSignals.vue";
import "@/styles/admin-shared.css";

const SystemLogs = defineAsyncComponent(() => import("./SystemLogs.vue"));
const tabs = getAdminPageTabs("dashboard");
const { activeTab, setActiveTab } = useSectionTabRoute("overview", ["overview", "logs"]);
const logPresetSeq = ref(0);
const { unreadCount } = useNotificationBadge();
const cacheKey = "litepan:dashboard:overview:v4";

function restoreOverview(): DashboardOverview | null {
  try {
    return JSON.parse(sessionStorage.getItem(cacheKey) || "null");
  } catch {
    return null;
  }
}

const overview = ref(restoreOverview());
const liveScans = shallowRef<StrmTask[]>();
const scans = computed(() => liveScans.value ?? overview.value?.strm_tasks ?? []);
const refreshing = ref(false);
const clearing = ref(false);
const loadError = ref("");
const visible = ref(false);
useAdminPageLoading("dashboard", computed(() => activeTab.value === "overview" && !overview.value && refreshing.value));

function saveOverview() {
  try {
    sessionStorage.setItem(cacheKey, JSON.stringify(overview.value));
  } catch {
    // 会话缓存不可用时仍可查看当前数据。
  }
}

async function loadOverview() {
  if (refreshing.value) return;
  refreshing.value = true;
  loadError.value = "";
  try {
    overview.value = await fetchDashboardOverview();
    liveScans.value = undefined;
    saveOverview();
  } catch (error) {
    loadError.value = getApiErrorMessage(error, "运行概况加载失败");
  } finally {
    refreshing.value = false;
  }
}

async function clearDashboardCache() {
  clearing.value = true;
  try {
    const res = await clearCache();
    toast.success(`已清空 ${res.cleared_count} 条缓存`);
    await loadOverview();
  } catch (error) {
    toast.error(getApiErrorMessage(error, "清空缓存失败"));
  } finally {
    clearing.value = false;
  }
}

function openErrorLogs() {
  logPresetSeq.value++;
  void setActiveTab("logs");
}

function handleLogStatsAcked(stats: LogStats) {
  if (!overview.value) return;
  overview.value.log_stats.recent_unacknowledged_errors = stats.recent_unacknowledged_errors;
  saveOverview();
}

const accounts = computed(() => dashboardAccounts(overview.value?.accounts ?? []));
const counts = computed(() => Object.entries(states).map(([key, label]) => ({
  key, label, count: accounts.value.filter(a => a.state === key).length,
})).filter(s => s.count));
const activity = computed(() => overview.value && dashboardActivity(overview.value, scans.value));
const notices = computed(() => overview.value?.notifications.filter(n => !n.is_read) ?? []);
const errors = computed(() => overview.value?.log_stats.recent_unacknowledged_errors ?? 0);
const plan = computed(() => overview.value?.next_automation);

const headline = computed(() => {
  const drive = accounts.value.find(a => a.state === "expired") ?? accounts.value.find(a => a.state === "cooldown");
  if (drive) return { text: drive.driver, accent: drive.state === "expired" ? "需要重新授权" : "认证冷却中" };
  const issue = activity.value?.issue;
  if (issue) return { text: issue, accent: "需要留意" };
  if (errors.value) return { text: "系统", accent: "有错误待确认" };
  if (!accounts.value.length) return { text: "欢迎使用", accent: "LitePan" };
  return { text: "系统", accent: "运行正常" };
});

// 仅在扫描中更新任务，避免重复统计日志，也不将任务详情写进概况缓存。
const scanPolling = useConditionalPolling({
  intervalMs: 5000,
  shouldPoll: () => activeTab.value === "overview" && scans.value.some(t => t.is_scanning),
  tickWhen: () => !refreshing.value && !document.hidden,
  async onTick() {
    scanPolling.stop();
    const snapshot = overview.value;
    try {
      const rows = await fetchStrmTasks();
      if (snapshot === overview.value) liveScans.value = rows;
    } catch (error) {
      if (snapshot === overview.value) loadError.value = getApiErrorMessage(error, "更新扫描进度失败");
    }
  },
});
watch([activeTab, scans], scanPolling.sync);

onActivated(() => {
  visible.value = true;
  if (activeTab.value === "overview") void loadOverview();
});
onDeactivated(() => {
  visible.value = false;
});
watch(activeTab, tab => {
  if (visible.value && tab === "overview") void loadOverview();
});
watch(unreadCount, count => {
  if (visible.value && activeTab.value === "overview" && overview.value && count !== overview.value.unread_count) void loadOverview();
});
</script>

<template>
  <div class="dashboard-page admin-tabbed-page">
    <AppTabBar :model-value="activeTab" :tabs="tabs" @update:model-value="setActiveTab">
      <template #actions>
        <button v-if="activeTab === 'overview'" type="button" class="refresh" aria-label="刷新运行概况" title="刷新运行概况"
          :disabled="refreshing || clearing" @click="loadOverview">
          <SvgIcon name="rotate-right" :size="15" :class="{ spinning: refreshing }" />
        </button>
      </template>
    </AppTabBar>

    <SystemLogs v-if="activeTab === 'logs'" :preset-level="logPresetSeq ? 40 : ''"
      :preset-seq="logPresetSeq" @acked-errors="handleLogStatsAcked" />
    <template v-else>
      <div v-if="loadError" class="load-error" role="alert">
        {{ loadError }}{{ overview ? "，当前显示上次数据" : "" }}<button type="button" @click="loadOverview">重试</button>
      </div>
      <div v-if="overview" class="dashboard-overview">
        <div class="wrap">
          <header class="brief">
            <DashboardAurora class="silk" />
            <div class="brief-copy">
              <h1 class="headline">{{ headline.text }}<span>{{ headline.accent }}</span></h1>
              <div class="summary" aria-label="账号状态与待处理项">
                <span v-for="s in counts" :key="s.key" :class="'s-' + s.key">{{ s.label }}<b>{{ s.count }}</b></span>
                <button v-if="errors" type="button" class="act" @click="openErrorLogs">
                  {{ errors }}{{ overview.log_stats.truncated ? "+" : "" }} 条错误待确认<SvgIcon name="chevron-right" :size="10" />
                </button>
                <RouterLink v-if="!accounts.length" class="act" to="/admin?page=accounts">添加第一个存储账号<SvgIcon name="chevron-right" :size="10" /></RouterLink>
              </div>
            </div>
          </header>

          <DashboardAccounts class="sheet" :accounts="accounts" />

          <DashboardSignals :cache="overview.cache_stats" :logs="overview.log_stats" :clearing="clearing"
            @clear="clearDashboardCache" @errors="openErrorLogs" />

          <DashboardStrm v-if="activity?.strm.total" class="sheet" :summary="activity.strm" :tasks="scans"
            :accounts="accounts" />

          <div v-if="activity && (activity.total || notices.length)" class="daily">
            <section v-if="activity.total" class="sheet activity" aria-label="任务动态">
              <header class="section-head"><div class="heading"><h2>任务动态</h2>共 {{ activity.total }} 个任务</div></header>
              <div class="rows">
                <div class="run cache">
                  <span class="run-icon">
                    <svg viewBox="0 0 24 24" aria-hidden="true">
                      <ellipse cx="12" cy="5" rx="7" ry="3" />
                      <path d="M5 5v6c0 1.7 3.1 3 7 3s7-1.3 7-3V5M5 11v6c0 1.7 3.1 3 7 3s7-1.3 7-3v-6" />
                    </svg>
                  </span>
                  <span class="run-title">
                    <strong>缓存任务</strong>
                    <small>{{ activity.refreshed ? formatRelativeTimeAgo(activity.refreshed) + "刷新" : activity.retention.total ? "尚未刷新" : "尚未创建" }}</small>
                  </span>
                  <span class="run-count"><b>{{ activity.retention.total }}</b>个任务</span>
                  <span class="run-stats">
                    <span v-if="activity.retention.total" class="segments" :style="{ '--total': activity.retention.total }" aria-hidden="true">
                      <i v-for="n in activity.retention.total" :key="n" :class="{ on: n <= activity.retention.running }" />
                    </span>
                    <span>已启用 <b>{{ activity.retention.running }}</b></span><span>已暂停 <b>{{ activity.retention.paused }}</b></span>
                  </span>
                </div>
                <div class="run organize">
                  <span class="run-icon">
                    <svg viewBox="0 0 24 24" aria-hidden="true">
                      <path d="m4 20 10.5-10.5M12.5 5.5l6 6M17 3v3M21 7h-3M8 3v2M7 4h2M19 12v3M18 13h2" />
                    </svg>
                  </span>
                  <span class="run-title" :title="[activity.organize.name, activity.organize.result?.text].filter(Boolean).join(' · ')">
                    <strong>目录整理</strong>
                    <small>{{ activity.organize.time ? formatRelativeTimeAgo(activity.organize.time) + "执行" : activity.organize.result?.text || "尚未创建" }}</small>
                  </span>
                  <span class="run-count"><b>{{ activity.organize.total }}</b>个任务</span>
                  <span class="run-stats">
                    <span v-if="activity.organize.total" class="segments" :style="{ '--total': activity.organize.total }" aria-hidden="true">
                      <template v-for="(group, tone) in activity.organize.groups" :key="tone">
                        <i v-for="n in group.count" :key="n" :class="'s-' + tone" />
                      </template>
                    </span>
                    <template v-for="(group, tone) in activity.organize.groups" :key="tone">
                      <span v-if="group.count" :class="'s-' + tone">{{ group.label }} <b>{{ group.count }}</b></span>
                    </template>
                  </span>
                </div>
                <div class="run automation">
                  <span class="run-icon">
                    <svg viewBox="0 0 24 24" aria-hidden="true">
                      <rect x="3" y="3" width="6" height="6" rx="1.5" />
                      <rect x="15" y="15" width="6" height="6" rx="1.5" />
                      <path d="M6 9v6a3 3 0 0 0 3 3h6m-3-3 3 3-3 3M12 6h3a3 3 0 0 1 3 3v3" />
                    </svg>
                  </span>
                  <span class="run-title" :title="activity.automation.name">
                    <strong>自动联动</strong>
                    <small><template v-if="activity.automation.time">{{ formatRelativeTimeAgo(activity.automation.time) }} · </template><span
                      :class="'s-' + activity.automation.result?.tone">{{ activity.automation.result?.text || "尚未创建" }}</span></small>
                  </span>
                  <span class="run-count"><b>{{ activity.automation.total }}</b>条规则</span>
                  <span class="run-stats">
                    <span v-if="activity.automation.total" class="segments" :style="{ '--total': activity.automation.total }" aria-hidden="true">
                      <i v-for="n in activity.automation.total" :key="n" :class="{ on: n <= activity.automation.enabled }" />
                    </span>
                    <span>已启用 <b>{{ activity.automation.enabled }}</b></span>
                    <span>已暂停 <b>{{ activity.automation.total - activity.automation.enabled }}</b></span>
                    <time v-if="plan" class="next-rule" :datetime="plan.next_run_at" :title="plan.name">下次 {{ formatRunTimeText(plan.next_run_at) }}</time>
                  </span>
                </div>
              </div>
            </section>
            <section v-if="notices.length" class="sheet" aria-label="系统通知">
              <header class="section-head"><div class="heading"><h2>系统通知</h2>{{ overview.unread_count }} 条未读</div></header>
              <div class="rows">
                <div v-for="n in notices" :key="n.id" class="note" :class="'s-' + n.level">
                  <strong>{{ n.title }}</strong><time>{{ formatRelativeTimeAgo(n.created_at, "") }}</time>
                  <small>{{ notificationSummary(n) }}</small>
                </div>
              </div>
            </section>
          </div>
        </div>
      </div>
    </template>
  </div>
</template>

<style scoped>
.refresh {
  display: grid; place-items: center; padding: 8px; color: var(--text-muted);
  border: 0; border-radius: 50%; background: none; cursor: pointer;
}
.refresh:hover { color: var(--primary); }
.spinning { animation: spin 1s linear infinite; }
@keyframes spin { to { transform: rotate(360deg); } }
@media (prefers-reduced-motion: reduce) { .spinning { animation: none; } }
.load-error { padding: 12px; margin-bottom: 24px; color: var(--danger); }
.load-error button { margin-left: 10px; border: 0; background: none; color: var(--primary); cursor: pointer; }

.dashboard-overview {
  --surface: rgba(255,255,255,.93); --surface-soft: #ffffff80; --surface-strong: #fff;
  --ink: #162541; --text: #27364a; --muted: #586c86; --faint: #6d809b;
  --line: #203f7718; --line-strong: #182a4a25; --track: #182a4a16;
  --accent: #4466f2; --accent-2: #11bfa0; --purple: #7a5cff;
  --ok: #058667; --warn: #ae5b0a; --danger: #cc3852; --direct: #345fd6; --proxy: #7a45ca;
  --aura: #91b4ff40; --ice: #52dfd826; --iris: #a792fe1f; --dot-color: #162a4e13;
  container: shell-content / inline-size;
  margin: -24px -24px 0; overflow: clip; color: var(--text); font-size: 14px; line-height: 1.55;
  background: radial-gradient(ellipse 55% 345px at 99% 0%,var(--aura),transparent 82%),
              radial-gradient(ellipse 65% 250px at 64% 0%,var(--iris),transparent),
              radial-gradient(ellipse 540px 410px at 0% 375px,var(--ice),transparent);
}
[data-theme="dark"] .dashboard-overview {
  --surface: #131f32e6; --surface-soft: #131c2d80; --surface-strong: #131d2d;
  --ink: #edf5ff; --text: #c6d2e2; --muted: #a4b5cb; --faint: #90a3bf;
  --line: #ffffff16; --line-strong: #ffffff28; --track: #ffffff16;
  --accent: #8ea7ff; --accent-2: #5be3c4; --purple: #b19bff;
  --ok: #46d9ac; --warn: #ffc36a; --danger: #ff8391; --direct: #8eb0ff; --proxy: #c4a0ff;
  --aura: #3c6edb3b; --ice: #12bfc91c; --iris: #5b44b62e; --dot-color: #d3e2ff12;
}
.wrap {
  --gutter: clamp(24px,2.45cqw,44px); --pad: clamp(18px,1.9cqw,24px); --gap: clamp(14px,1.35cqw,22px);
  --row: clamp(68px,6.1cqw,82px);
  padding: 0 var(--gutter); max-width: 1540px; margin: 0 auto;
  display: flex; flex-direction: column; gap: var(--gap); font-variant-numeric: tabular-nums;
}
:where(.wrap) button {
  background: none; border: 0; padding: 0; font: inherit; color: inherit; cursor: pointer;
  -webkit-tap-highlight-color: transparent;
}
.wrap button:focus-visible { outline: 2px solid var(--accent); outline-offset: -2px; }
.wrap a { text-decoration: none; }
.sheet { position: relative; background: var(--surface); border-radius: 19px; box-shadow: 0 6px 25px #1d395d06; }
.section-head, .heading { display: flex; align-items: center; gap: 10px; }
.section-head { justify-content: space-between; padding: calc(var(--pad) - 4px) var(--pad) 4px; }
.heading { font-size: 12.5px; color: var(--muted); white-space: nowrap; }
.section-head h2 { color: var(--ink); margin: 0; font-size: 18px; font-weight: 630; letter-spacing: -.025em; }
.s-ok, .s-success { --state: var(--ok); }
.s-expired, .s-error { --state: var(--danger); }
.s-cooldown, .s-warning, .s-warn { --state: var(--warn); }
.s-off, .s-info { --state: var(--faint); }

.brief {
  display: flex; align-items: center; isolation: isolate; position: relative;
  min-height: clamp(142px,13.4cqw,190px); margin-bottom: calc(-1 * var(--gap)); padding-block: 18px;
}
.brief::before {
  content: ""; position: absolute; inset: 0 calc(-1 * var(--gutter)) -60px; pointer-events: none; z-index: -1;
  background-image: radial-gradient(var(--dot-color) .85px,transparent .95px); background-size: 17px 17px;
  mask-image: linear-gradient(170deg,transparent 14%,#000 60%,transparent 92%);
}
.silk {
  z-index: -1; pointer-events: none; position: absolute; right: calc(-1 * var(--gutter)); width: 70%; height: 126%; top: -7%;
  mask-image: linear-gradient(90deg,transparent,#000 35%);
}
.brief h1 { margin: 0; color: var(--ink); font-weight: 680; font-size: clamp(32px,3.43cqw,48px); line-height: 1.24; letter-spacing: -.04em; }
.headline span {
  background: linear-gradient(102deg,#4761ef,#237be6 48%,#00a99b 99%);
  color: transparent; background-clip: text; -webkit-background-clip: text; margin-left: .06em;
}
[data-theme="dark"] .headline span { background-image: linear-gradient(105deg,#a1adff,#4bceee,#51e3bd); }
.summary { display: flex; align-items: center; flex-wrap: wrap; gap: 10px 23px; margin-top: 16px; min-height: 24px; }
.summary > span, .summary .act { display: inline-flex; align-items: center; gap: 8px; color: var(--muted); font-size: 13px; white-space: nowrap; }
.summary b { font-size: 17px; line-height: 1.25; font-weight: 640; color: var(--ink); }
.summary > span::before, .note::before {
  content: ""; width: 7px; height: 7px; border-radius: 50%; background: var(--state,var(--faint));
  box-shadow: 0 0 0 4px color-mix(in srgb,var(--state,var(--faint)) 9%,transparent);
}
.summary .act { gap: 6px; font-weight: 550; color: var(--direct); }
.summary .act:not(:first-child) { padding-left: 20px; border-left: 1px solid var(--line-strong); }

.run small, .note small, .note strong {
  max-width: 100%; overflow: hidden; white-space: nowrap; text-overflow: ellipsis;
}
.daily { display: grid; grid-template-columns: minmax(0,1.52fr) minmax(0,1fr); gap: var(--gap); }
.daily:has(> :only-child) { grid-template-columns: minmax(0,1fr); }
.daily > section { display: flex; flex-direction: column; min-width: 0; }
.rows { display: flex; flex: 1; flex-direction: column; justify-content: center; padding: 0 var(--pad) 9px; }
.activity .rows { container: activity / inline-size; }
.run {
  display: grid; grid-template-columns: 38px minmax(120px,1fr) minmax(86px,.6fr) minmax(0,1.7fr);
  gap: 18px; align-items: center; text-align: left; min-height: var(--row); flex: 1; padding: 16px 0;
}
.run + .run { border-top: 1px solid var(--line); }
.cache { --tone: var(--accent); }
.automation { --tone: var(--purple); }
.run small span { color: var(--state, var(--muted)); }
.next-rule { color: var(--direct); font-size: 12px; white-space: nowrap; }
.organize { --tone: var(--warn); }
.run-icon {
  display: grid; place-items: center; width: 38px; height: 38px; border-radius: 12px;
  color: var(--tone); background: color-mix(in srgb,var(--tone) 11%,transparent);
}
.run-icon svg { width: 18px; height: 18px; fill: none; stroke: currentColor; stroke-width: 1.8; stroke-linecap: round; stroke-linejoin: round; }
.run-title { min-width: 0; }
.run strong, .note strong, .run b { color: var(--ink); font-weight: 610; }
.run strong { font-size: 16px; }
.run small, .run-count, .note small { color: var(--muted); font-size: 12px; }
.run small { display: block; margin-top: 3px; }
.run-count { white-space: nowrap; }
.run-count b { margin-right: 6px; font-size: 28px; letter-spacing: -.045em; }
.run-stats { min-width: 0; display: flex; flex-wrap: wrap; align-items: center; gap: 5px clamp(12px,2.1cqw,22px); font-size: 13px; color: var(--muted); }
.run-stats span { white-space: nowrap; }
.run-stats .s-error b, .run-stats .s-warning b { color: var(--state); }
.segments { display: flex; width: 100%; gap: min(5px,calc(30% / var(--total))); }
.segments i { height: 7px; background: var(--track); border-radius: 3px; flex: 1; }
.segments .on, .segments .s-success, .segments .s-running, .segments .s-error, .segments .s-warning {
  --fill: var(--state,var(--tone));
  background: linear-gradient(115deg,var(--fill),color-mix(in srgb,var(--fill) 68%,transparent));
}
.segments .s-running { --state: var(--direct); }
.note time { font-size: 12px; color: var(--muted); text-align: right; }
.note small { font-size: 12.5px; }
.note { display: grid; flex: 1; align-content: center; grid-template-columns: 10px minmax(0,1fr) auto; gap: 3px 12px; align-items: center; position: relative; text-align: left; min-height: var(--row); }
.note strong { font-size: 14px; }
.note::before { justify-self: center; }
.note:not(:last-child)::after { content: ""; position: absolute; height: calc(100% - 22px); top: 50%; left: 4.5px; width: 1px; background: var(--line); }
.note small { grid-column: 2 / -1; }

@media (min-width: 960px) and (max-height: 930px) {
  .wrap { --row: clamp(63px,calc(7.5vh + 5px),74px); --pad: clamp(16px,calc(4vh - 15px),21px); }
  .brief { min-height: clamp(123px,calc(24vh - 59px),163px); }
}
@media (max-width: 768px) {
  .dashboard-overview { margin: -18px -14px 0; }
}
@container activity (max-width: 695px) {
  .run { gap: 14px; grid-template-columns: 38px minmax(0,1fr) 86px minmax(0,1.8fr); }
  .run-stats { font-size: 12px; }
}
@container activity (max-width: 500px) {
  .run { grid-template-columns: 32px minmax(0,1fr) auto; gap: 10px; padding: 14px 0; }
  .run-icon { width: 32px; height: 32px; border-radius: 9px; }
  .run strong { font-size: 15px; }
  .run-count b { font-size: 24px; }
  .run-stats { grid-column: 2 / -1; }
}
@container shell-content (max-width: 1000px) {
  .wrap { --gutter: 20px; --row: 66px; }
  .daily { grid-template-columns: minmax(0,1.3fr) minmax(0,1fr); }
  .silk { width: 60%; }
}
@container shell-content (max-width: 850px) {
  .daily { grid-template-columns: minmax(0,1fr); }
}
@container shell-content (max-width: 700px) {
  .wrap { --gutter: 15px; --pad: 16px; --row: 65px; }
  .brief { min-height: 123px; }
  .brief h1 { font-size: clamp(25px,6.55cqw,32px); }
  .summary { gap: 8px 14px; margin-top: 13px; }
  .summary .act:not(:first-child) { padding-left: 10px; font-size: 11px; }
  .summary > span { font-size: 12px; gap: 6px; }
  .summary b { font-size: 14px; }
  .summary > span::before { width: 5px; height: 5px; box-shadow: none; }
  .silk { width: 68%; height: 106%; top: 0; opacity: .72; mask-image: linear-gradient(90deg,transparent 9%,#000 95%); }
  .note { gap: 2px 9px; }
}
@container shell-content (max-width: 550px) {
  .section-head { flex-wrap: wrap; gap: 7px; }
  .section-head h2 { font-size: 16.5px; }
  .heading { gap: 6px; font-size: 11.5px; }
}
@container shell-content (max-width: 390px) {
  .wrap { --gutter: 12px; --pad: 13px; }
  .summary { column-gap: 11px; }
}
</style>
