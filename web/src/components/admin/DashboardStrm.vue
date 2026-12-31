<script setup lang="ts">
import { computed, toRef } from "vue";
import type { StrmTask } from "@/api/strm";
import SvgIcon from "@/components/icons/SvgIcon.vue";
import { useStrmScanPlan } from "@/composables/useStrmScanPlan";
import { formatElapsedMs, formatRelativeTimeAgo, formatRunTimeText, formatTimeMinute, formatTimeShort } from "@/utils/format";
import { scanResult, type dashboardAccounts, type dashboardActivity } from "./dashboardOverview";

const props = defineProps<{
  summary: ReturnType<typeof dashboardActivity>["strm"];
  tasks: StrmTask[];
  accounts: ReturnType<typeof dashboardAccounts>;
}>();
const task = computed(() => props.summary.focus);
const result = computed(() => props.summary.result);
const number = new Intl.NumberFormat("zh-CN").format;
const { upcoming } = useStrmScanPlan(toRef(props, "tasks"));
const rows = computed(() => {
  const entries = upcoming.value.length
    ? upcoming.value.map(({ task, at, mode }) => ({ task, time: formatRunTimeText(at), label: mode }))
    : props.summary.recent.map(task => ({ task, time: formatTimeShort(task.last_scan), label: scanResult(task).text }));
  return entries.map(row => ({ ...row, account: props.accounts.find(a => a.id === row.task.account_id) }));
});

const metrics = computed<[number, string][]>(() => {
  const t = task.value;
  if (t.is_scanning) return [[t.scanned_dirs ?? 0, "个目录"], [t.scanned_files ?? 0, "个文件"]];
  if (result.value.tone !== "success" || !(t.generated_count || t.updated_count || t.removed_count)) return [];
  return [[t.generated_count, "新增"], [t.updated_count, "改写"], [t.removed_count, "删除"]];
});
const summaryText = computed(() => {
  if (result.value.tone === "error") return "请在 STRM 任务中查看失败原因";
  switch (task.value.last_scan_status) {
    case "partial": return "部分文件未成功处理";
    case "protected": return "已触发安全保护，跳过清理";
    case "stopped": return "本次扫描已停止";
    default: return task.value.last_scan ? "本次扫描没有文件变化" : task.value.status === "paused" ? "任务已暂停" : "等待首次扫描";
  }
});
</script>

<template>
  <section class="strm-overview" aria-label="STRM 任务">
    <div class="focus">
      <svg class="film" aria-hidden="true" viewBox="0 0 350 230" preserveAspectRatio="xMaxYMid slice">
       <defs>
         <linearGradient id="dashboard-sky" x2="0" y2="1"><stop stop-color="#93b9ff"/><stop offset="1" stop-color="#e0edff"/></linearGradient>
         <pattern id="dashboard-holes" width="17" height="15" patternUnits="userSpaceOnUse"><rect x="2" y="2" width="11" height="10" fill="white" rx="2"/></pattern>
         <pattern id="dashboard-film" width="195" height="149" patternUnits="userSpaceOnUse">
           <rect width="195" height="149" rx="1" fill="#93bafd"/>
           <rect width="195" height="15" fill="url(#dashboard-holes)"/><rect y="134" width="195" height="15" fill="url(#dashboard-holes)"/>
           <rect x="4" y="18" width="187" height="111" rx="5" fill="url(#dashboard-sky)"/>
           <circle cx="135" cy="55" r="16" fill="#fff8df"/>
           <path d="M4 93 47 55 99 94 127 78 191 107V129H4" fill="#8ab6f0"/>
           <path d="M4 112 62 98 85 105 137 86 191 104V129H4" fill="#5297df"/>
           <path d="M4 115 43 109 90 117 140 112 191 96V125Q191 129 187 129H8Q4 129 4 125Z" fill="#4372c1"/>
         </pattern>
       </defs>
       <g transform="translate(101 72) rotate(-17 97 74)" opacity=".31"><rect x="-195" width="585" height="149" fill="url(#dashboard-film)"/></g>
      </svg>
      <header>
        <h2>STRM 任务</h2>
        <span>共 {{ summary.total }} 个</span>
        <template v-if="summary.total > 1">
          <span>启用 <b>{{ summary.enabled }}</b></span>
          <span>暂停 <b>{{ summary.paused }}</b></span>
        </template>
      </header>
      <div class="scan">
        <span class="flag" :class="result.tone">
          <strong>{{ result.text }}</strong>
          <span v-if="task.is_scanning">{{ formatElapsedMs(task.current_duration_ms) }}</span>
          <span v-else-if="task.last_scan" :title="formatTimeMinute(task.last_scan)">{{ formatRelativeTimeAgo(task.last_scan) }}</span>
        </span>
        <b class="name" :title="task.name">{{ task.name }}</b>
        <span class="metrics">
          <span v-if="task.is_scanning && task.scan_phase && task.scan_phase !== 'scanning'" class="progress">
            <template v-if="task.metadata_total">
              <span>已处理 <b>{{ number(task.metadata_done ?? 0) }}</b> / {{ number(task.metadata_total) }} 项</span>
              <progress aria-label="元数据处理进度" :max="task.metadata_total" :value="task.metadata_done ?? 0" />
            </template>
            <span v-else>正在处理元数据…</span>
          </span>
          <template v-else-if="metrics.length">
            <span v-for="[value, label] in metrics" :key="label" class="pair"><b>{{ number(value) }}</b>{{ label }}</span>
          </template>
          <span v-else>{{ summaryText }}</span>
        </span>
      </div>
    </div>
    <div v-if="rows.length" class="queue">
      <header>
        <h2>{{ !upcoming.length ? "其他任务最近扫描" : summary.total === 1 ? "下次自动扫描" : "自动扫描计划" }}</h2>
        <span v-if="upcoming.length && summary.total > 1">预计时间</span>
      </header>
      <div v-if="summary.total === 1" class="single">
        <time>{{ rows[0].time }}</time>
        <p>{{ task.name }} · {{ rows[0].label }}扫描</p>
      </div>
      <div v-else class="timeline">
        <div v-for="row in rows" :key="row.task.id" class="row">
          <time :title="formatTimeMinute(upcoming.length ? row.task.next_run_at : row.task.last_scan)">{{ row.time }}</time>
          <i class="node" aria-hidden="true" />
          <span class="task">
            <img v-if="row.account?.logo" alt="" :src="row.account.logo" :title="row.account.name" />
            <SvgIcon v-else name="hdd" :size="22" />
            <b :title="row.task.name">{{ row.task.name }}</b>
          </span>
          <span class="mode">{{ row.label }}</span>
        </div>
      </div>
    </div>
  </section>
</template>

<style scoped>
.strm-overview {
  display: grid; grid-template-columns: minmax(0,55fr) minmax(0,45fr); overflow: hidden;
  --sky: color-mix(in srgb,var(--accent) 10%,var(--surface-strong));
}
.focus, .queue { display: flex; flex-direction: column; min-width: 0; padding: var(--pad); min-height: 228px; }
.focus {
  position: relative; isolation: isolate; overflow: hidden;
  background: linear-gradient(107deg,transparent 16%,var(--sky) 85%,transparent);
}
.focus:only-child { grid-column: 1 / -1; }
.film {
  z-index: -1; position: absolute; width: 53%; max-width: 410px; height: 100%; top: 0; right: 0;
  mask-image: linear-gradient(90deg,transparent,#000 58%,#000 78%,transparent); pointer-events: none;
}
[data-theme="dark"] .film { opacity: .42; }
header, .flag, .flag strong, .metrics, .pair, .row, .task { display: flex; align-items: center; }
header { gap: 12px; font-size: 12px; flex-wrap: wrap; color: var(--muted); }
h2 { margin: 0 6px 0 0; font-size: 18px; font-weight: 630; letter-spacing: -.025em; color: var(--ink); }
.scan { display: flex; flex-direction: column; flex: 1; }
.flag { margin-top: 20px; gap: 10px; font-size: 12px; color: var(--muted); }
.success { --state: var(--ok); }
.warning { --state: var(--warn); }
.error { --state: var(--danger); }
.running { --state: var(--direct); }
.flag strong { gap: 8px; color: var(--state,var(--muted)); font-weight: 600; }
.flag strong::before { content: ""; width: 7px; height: 7px; border-radius: 50%; background: currentColor; box-shadow: 0 0 0 4px color-mix(in srgb,currentColor 11%,transparent); }
.name, .task b, .single p { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.name { width: 100%; font-size: clamp(23px,2.3cqw,30px); letter-spacing: -.045em; font-weight: 690; line-height: 1.3; margin: 6px 0 18px; color: var(--ink); }
.metrics { margin-top: auto; min-height: 36px; gap: 8px clamp(10px,1.7cqw,22px); color: var(--muted); font-size: 13px; flex-wrap: wrap; }
.pair { gap: 8px; align-items: baseline; white-space: nowrap; }
.pair + .pair::before { content: ""; width: 1px; height: 15px; background: var(--line-strong); margin-right: clamp(3px,1cqw,14px); align-self: center; }
.pair b { font-size: clamp(20px,2cqw,25px); font-weight: 630; line-height: 1.1; letter-spacing: -.04em; color: var(--ink); }
.pair:first-child b, .progress b { color: var(--direct); }
.progress { display: grid; gap: 7px; width: min(300px,90%); }
progress { width: 100%; height: 6px; border: 0; border-radius: 6px; overflow: hidden; accent-color: var(--direct); background: var(--track); }
progress::-webkit-progress-bar { background: var(--track); }
progress::-webkit-progress-value { background: var(--direct); border-radius: 6px; }
.queue header { justify-content: space-between; }
.timeline { display: grid; grid-auto-rows: 1fr; margin-top: 10px; flex: 1; }
.row { gap: clamp(9px,1.3cqw,16px); min-width: 0; }
time { font-size: 16px; font-weight: 600; color: var(--muted); white-space: nowrap; }
.row time { min-width: 85px; }
.node { display: grid; place-items: center; position: relative; align-self: stretch; width: 10px; }
.node::before { position: absolute; content: ""; inset: 0 auto; width: 1px; background: var(--line-strong); }
.row:first-child .node::before { top: 50%; }
.row:last-child .node::before { bottom: 50%; }
.node::after { content: ""; z-index: 1; width: 7px; height: 7px; background: var(--track); border-radius: 50%; box-shadow: 0 0 0 4px var(--surface-strong); }
.row:first-child time, .single time { color: var(--direct); }
.row:first-child .node::after { background: var(--direct); box-shadow: 0 0 0 4px color-mix(in srgb,var(--direct) 11%,var(--surface-strong)); }
.task { flex: 1; min-width: 0; gap: 10px; color: var(--ink); }
.task img { width: 25px; height: 25px; border-radius: 7px; background: #fff; }
.task b { font-weight: 580; }
.mode { font-size: 12px; color: var(--muted); }
.single { margin: auto 0; }
.single time { font-size: 32px; }
.single p { margin: 8px 0 0; color: var(--muted); }
@container shell-content (max-width: 950px) {
  .queue { padding-left: 10px; }
  .row time { font-size: 14px; min-width: 73px; }
}
@container shell-content (max-width: 785px) {
  .strm-overview { display: block; }
  .focus { min-height: 208px; background: linear-gradient(155deg,transparent,var(--sky) 70%,transparent); }
  .queue { padding: 12px var(--pad) var(--pad); min-height: auto; }
  .single { margin-top: 12px; }
  .single time { font-size: 24px; }
  .row { min-height: 46px; }
  .pair { gap: 5px; }
  .task { gap: 6px; }
  .task img { width: 21px; height: 21px; }
  .metrics { font-size: 12px; }
}
@container shell-content (max-width: 570px) {
  header { gap: 8px; }
  h2 { font-size: 15px; }
}
</style>
