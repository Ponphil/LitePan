<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from "vue";
import type { CacheStats } from "@/api/cache";
import type { LogStats } from "@/api/logs";
import SvgIcon from "@/components/icons/SvgIcon.vue";
import { formatSize, formatTimeMinute } from "@/utils/format";

const props = defineProps<{ cache: CacheStats | null; logs: LogStats | null; clearing: boolean }>();
const emit = defineEmits<{ clear: []; errors: [] }>();
const number = new Intl.NumberFormat("zh-CN").format;
const hits = computed(() => props.cache?.hits ?? 0);
const misses = computed(() => props.cache?.misses ?? 0);
const rate = computed(() => props.cache?.hit_rate ?? 0);
const unacked = computed(() => props.logs?.recent_unacknowledged_errors ?? 0);
const confirming = ref(false);
let timer: ReturnType<typeof setTimeout> | undefined;

function cancelClear() {
  clearTimeout(timer);
  confirming.value = false;
}

function requestClear() {
  if (!confirming.value) {
    confirming.value = true;
    timer = setTimeout(cancelClear, 3500);
    return;
  }
  cancelClear();
  emit("clear");
}

const levels = [
  { key: "INFO", name: "信息", color: "var(--accent)" },
  { key: "WARNING", name: "警告", color: "var(--warn)" },
  { key: "ERROR", name: "错误", color: "var(--danger)" },
];
const moduleNames: Record<string, string> = {
  driver: "驱动", driver_system: "驱动系统", file_op: "文件", cache: "缓存", api: "接口",
  system: "系统", web: "网页", auth: "认证", webdav: "WebDAV", database: "数据库", config: "配置",
};
const colors = ["var(--accent)", "var(--accent-2)", "var(--purple)", "#ff8d5c", "#0ea5e9", "#94a3b8"];
const modules = computed(() => {
  const entries = Object.entries(props.logs?.by_module ?? {}).sort((a, b) => b[1] - a[1]);
  const top = entries.slice(0, 5);
  if (entries.length > 5) top.push(["其他", entries.slice(5).reduce((sum, [, n]) => sum + n, 0)]);
  return top.map(([key, value], i) => ({ name: moduleNames[key] ?? key, value, color: colors[i] }));
});

const chart = ref<HTMLElement>();
const width = ref(480);
const selected = ref<number | null>(null);
let observer: ResizeObserver;
onMounted(() => {
  observer = new ResizeObserver(([entry]) => {
    if (entry.contentRect.width) width.value = entry.contentRect.width;
  });
  observer.observe(chart.value!);
});
onUnmounted(() => {
  observer.disconnect();
  cancelClear();
});

const plot = computed(() => {
  const rows = props.logs?.hourly ?? [];
  const peak = Math.max(3, ...rows.map(row => row.total));
  const maxErrors = Math.max(1, ...rows.map(row => row.errors));
  const unit = 10 ** Math.floor(Math.log10(peak / 3));
  const step = Math.ceil(peak / 3 / unit) * unit;
  const dx = (width.value - 48) / Math.max(1, rows.length - 1);
  const points = rows.map((row, i) => ({
    ...row,
    label: formatTimeMinute(row.start).slice(-5),
    x: 34 + i * dx,
    y: 106 - 32 * row.total / step,
    errorY: 138 - 22 * row.errors / maxErrors,
  }));
  // 控制点限制在相邻值之间，避免日志峰值两侧的零值画到坐标轴下方。
  const slopes = points.map(({ y }, i) => {
    const left = y - (points[i - 1]?.y ?? y);
    const right = (points[i + 1]?.y ?? y) - y;
    return left * right > 0 ? Math.sign(left) * Math.min(Math.abs(left), Math.abs(right)) / 3 : 0;
  });
  const line = points.map(({ x, y }, i) => {
    if (i === 0) return `M${x} ${y}`;
    const prev = points[i - 1];
    return `C${prev.x + dx / 3} ${prev.y + slopes[i - 1]} ${x - dx / 3} ${y - slopes[i]} ${x} ${y}`;
  }).join("");
  const ticks = width.value < 390 ? [0, 8, 16] : [0, 6, 12, 18];
  const labels = points.filter((_, i) => ticks.includes(i) || i === points.length - 1);
  return { points, step, dx, line, labels, last: points.at(-1) };
});
const active = computed(() => selected.value == null ? null : plot.value.points[selected.value]);
function readPoint(e: PointerEvent) {
  const x = e.clientX - chart.value!.getBoundingClientRect().left;
  selected.value = Math.max(0, Math.min(plot.value.points.length - 1, Math.round((x - 34) / plot.value.dx)));
}
function movePoint(delta: number) {
  const last = plot.value.points.length - 1;
  selected.value = Math.max(0, Math.min(last, (selected.value ?? last) + delta));
}
</script>

<template>
  <div class="signals">
    <article class="panel">
      <header>
        <h3>缓存概况</h3>
        <span class="pill"><i />{{ formatSize(cache?.total_size_bytes ?? 0) }}</span>
        <button type="button" class="pill clear" :class="{ confirming }" :disabled="clearing || !cache"
          title="清空缓存" @click="requestClear" @blur="cancelClear" @keydown.esc="cancelClear">
          <SvgIcon name="trash-can" :size="12" />
          {{ clearing ? "清理中" : confirming ? "确认清理" : "清理" }}
        </button>
      </header>
      <div class="cache-main">
        <div class="ring">
          <svg viewBox="0 0 164 164" aria-hidden="true">
            <defs>
              <linearGradient id="cacheRingGrad" x1="0" y1="0" x2="1" y2="1">
                <stop offset="0" stop-color="var(--accent)" />
                <stop offset="1" stop-color="var(--accent-2)" />
              </linearGradient>
            </defs>
            <circle cx="82" cy="82" r="79" stroke="var(--line)" stroke-dasharray="3 6" />
            <circle cx="82" cy="82" r="72" stroke="var(--track)" stroke-width="11" />
            <circle v-if="rate" class="arc" cx="82" cy="82" r="72" stroke="url(#cacheRingGrad)" stroke-width="11"
              pathLength="100" stroke-dasharray="100" :stroke-dashoffset="100 - rate" stroke-linecap="round" />
          </svg>
          <strong>{{ rate.toFixed(1) }}<small>%</small></strong>
          目录命中率
        </div>
        <div class="count"><strong>{{ number(cache?.total_keys ?? 0) }}</strong>条缓存
          <span>全局查询 {{ number(hits + misses) }} 次</span>
          <div class="legend stats">
            <span>淘汰 <b>{{ number(cache?.evictions ?? 0) }}</b></span>
            <span>过期 <b>{{ number(cache?.expirations ?? 0) }}</b></span>
          </div>
        </div>
      </div>
      <div class="breakdown">
        <div class="bar" aria-hidden="true">
          <span v-if="hits" :style="{ flex: hits }" />
          <span v-if="misses" :style="{ flex: misses, background: 'var(--warn)' }" />
        </div>
        <div class="legend spread">
          <span><i />命中 <b>{{ number(hits) }}</b></span>
          <span><i style="--dot: var(--warn)" />未命中 <b>{{ number(misses) }}</b></span>
        </div>
      </div>
    </article>

    <article class="panel">
      <header>
        <h3>日志统计<small>近 24 小时</small></h3>
        <button type="button" class="pill errors" :class="{ pending: unacked, incomplete: logs?.truncated && !unacked }"
          :disabled="!unacked" @click="emit('errors')">
          <i />{{ unacked ? number(unacked) + (logs?.truncated ? "+" : "") + " 条待确认错误" : logs?.truncated ? "统计不完整" : "无待确认错误" }}
        </button>
      </header>
      <div class="log-total">
        <div class="count"><strong>{{ number(logs?.total ?? 0) }}{{ logs?.truncated ? "+" : "" }}</strong>条事件</div>
        <div class="legend">
          <span v-for="item in levels" :key="item.key" :style="{ '--dot': item.color }">
            <i />{{ item.name }} <b>{{ number(logs?.by_level[item.key] ?? 0) }}</b>
          </span>
        </div>
        <span v-if="logs?.truncated" class="partial">日志量较大，仅显示已统计部分</span>
      </div>
      <div ref="chart" class="chart">
        <svg v-if="plot.last" width="100%" height="164" tabindex="0" role="img" aria-label="日志总量与错误数趋势，按左右键查看每小时数据"
          @pointermove="readPoint" @pointerdown="readPoint" @pointerleave="selected = null"
          @focus="movePoint(0)" @blur="selected = null" @keydown.esc="selected = null"
          @keydown.left.prevent="movePoint(-1)" @keydown.right.prevent="movePoint(1)">
          <defs>
            <linearGradient id="logArea" x1="0" y1="0" x2="0" y2="1">
              <stop offset="0" stop-color="var(--accent)" stop-opacity=".19" />
              <stop offset="1" stop-color="var(--accent)" stop-opacity="0" />
            </linearGradient>
          </defs>
          <g v-for="n in [0,1,2,3]" :key="n" :transform="`translate(0 ${106 - n * 32})`">
            <line x1="34" :x2="plot.last.x" stroke="var(--line)" stroke-dasharray="2 5" />
            <text x="26" y="3" text-anchor="end">{{ n * plot.step >= 1000 ? n * plot.step / 1000 + "k" : n * plot.step }}</text>
          </g>
          <path :d="plot.line + 'V106 H34 Z'" fill="url(#logArea)" />
          <path class="curve" :d="plot.line" fill="none" stroke="var(--accent)" stroke-width="2.2" />
          <circle :cx="plot.last.x" :cy="plot.last.y" r="3.4" />
          <text y="135">错误</text>
          <rect v-for="p in plot.points" :key="p.start" :x="p.x - 2.5" :y="p.errorY" :height="138 - p.errorY" width="5" rx="2" fill="var(--danger)" />
          <text v-for="(p, i) in plot.labels" :key="p.start" :x="p.x" y="160"
            :text-anchor="!i ? 'start' : p === plot.last ? 'end' : 'middle'">{{ p.label }}</text>
          <g v-if="active">
            <line :x1="active.x" :x2="active.x" y1="10" y2="106" stroke="var(--line-strong)" />
            <circle :cx="active.x" :cy="active.y" r="4" />
            <circle :cx="active.x" :cy="active.errorY" r="3.2" style="stroke:var(--danger)" />
          </g>
        </svg>
        <div v-else class="empty">暂无每小时统计</div>
        <div v-if="active" class="tip" role="status" :style="{ left: `clamp(66px, ${active.x}px, 100% - 66px)` }">
          <b>{{ active.label }} 起一小时</b>
          <span>日志 {{ number(active.total) }}</span>
          <span>错误 {{ number(active.errors) }}</span>
        </div>
      </div>
      <div class="breakdown">
        <div class="bar" aria-hidden="true">
          <span v-for="m in modules" :key="m.name" :style="{ flex: m.value, background: m.color }" />
        </div>
        <div class="legend">
          <span v-if="!modules.length">暂无模块统计</span>
          <span v-for="m in modules" :key="m.name" :style="{ '--dot': m.color }"><i />{{ m.name }} <b>{{ number(m.value) }}</b></span>
        </div>
      </div>
    </article>
  </div>
</template>

<style scoped>
.signals { display:grid; grid-template-columns:minmax(0,.86fr) minmax(0,1.34fr); column-gap:var(--gap); }
.panel { display:grid; grid-row:span 4; grid-template-rows:subgrid; grid-template-columns:minmax(0,1fr); padding:var(--pad); background:var(--surface); border-radius:19px; color:var(--muted); font-size:12px; }
header, .pill, .cache-main, .log-total, .legend, .legend span { display:flex; align-items:center; }
header { gap:8px; min-height:29px; }
h3 { margin:0 auto 0 0; color:var(--ink); font-size:18px; font-weight:630; letter-spacing:-.025em; }
h3 small { margin-left:8px; font-size:12px; color:var(--muted); font-weight:450; }
.pill { gap:6px; padding:0 10px; height:28px; border-radius:99px; border:1px solid var(--line); color:var(--muted); background:var(--surface-soft); font-size:11px; white-space:nowrap; }
.pill:disabled { cursor:default; }
i { width:6px; height:6px; border-radius:50%; background:var(--dot,var(--accent)); }
.pill i { width:5px; height:5px; }
.errors { --dot:var(--ok); color:var(--dot); font-weight:560; background:color-mix(in srgb,currentColor 9%,var(--surface-soft)); border-color:color-mix(in srgb,currentColor 28%,var(--line)); }
.incomplete { --dot:var(--warn); }
.pending, .clear:not(:disabled):hover { --dot:var(--danger); color:var(--danger); }
.clear.confirming, .clear.confirming:hover { color:#fff; background:var(--danger); }
button:focus-visible, svg:focus-visible { outline:2px solid var(--accent); outline-offset:3px; }
.cache-main { grid-row:span 2; padding-block:18px; gap:clamp(18px,2.2vw,32px); }
.ring { position:relative; display:flex; flex-direction:column; align-items:center; justify-content:center; gap:6px; width:clamp(130px,12.4cqw,157px); flex:none; aspect-ratio:1; }
.ring svg { position:absolute; inset:0; width:100%; height:100%; fill:none; transform:rotate(-90deg); }
.arc, .curve { filter:drop-shadow(0 3px 8px color-mix(in srgb,var(--accent) 24%,transparent)); }
.arc { transition:stroke-dashoffset .5s ease; }
strong, b { color:var(--ink); font-weight:610; }
strong { font-size:clamp(30px,2.45vw,38px); letter-spacing:-.055em; line-height:1; }
.ring strong { font-size:clamp(29px,2.3vw,36px); }
.ring small { margin-left:1px; font-size:.48em; color:var(--muted); }
.count { display:flex; align-items:baseline; gap:9px; flex-wrap:wrap; }
.cache-main .count { flex-direction:column; gap:2px; }
.cache-main strong { margin-bottom:6px; }
.bar { display:flex; gap:3px; height:5px; margin-bottom:11px; }
.bar:empty { border-radius:99px; background:var(--track); }
.bar span { min-width:3px; background:var(--accent); border-radius:99px; transition:flex-grow .5s ease; }
.legend { gap:8px 14px; font-size:11.5px; flex-wrap:wrap; }
.legend span { gap:5px; white-space:nowrap; }
.spread, .log-total { justify-content:space-between; }
.stats { margin-top:10px; }
.stats b { font-size:14px; letter-spacing:-.03em; }
.log-total { margin:17px 0 0; align-items:baseline; flex-wrap:wrap; gap:10px 18px; }
.log-total strong { font-size:38px; }
.partial { flex-basis:100%; color:var(--warn); }
.chart { position:relative; height:164px; margin:12px 0 10px; }
.chart svg { display:block; overflow:visible; touch-action:pan-y; }
.chart text { fill:var(--muted); font-size:10px; }
.chart circle { fill:var(--surface-strong); stroke:var(--accent); stroke-width:2; }
.empty { display:grid; height:100%; place-items:center; }
.tip { position:absolute; top:6px; display:grid; min-width:120px; padding:8px 11px; border-radius:11px; background:var(--surface-strong); border:1px solid var(--line); box-shadow:0 12px 28px #14285020; font-size:11px; line-height:1.65; pointer-events:none; transform:translateX(-50%); }
.tip span { color:var(--accent); }
.tip span:last-child { color:var(--danger); }
.breakdown { border-top:1px solid var(--line); padding-top:16px; }
.breakdown .legend { gap:6px clamp(8px,1cqw,16px); font-size:11px; }
@container shell-content (max-width:1000px) {
  .signals { grid-template-columns:minmax(0,.88fr) minmax(0,1.28fr); }
  .cache-main { gap:14px; }
  .ring { width:125px; }
  .ring strong { font-size:25px; }
  strong { font-size:28px; }
  .count span { font-size:11px; }
  header { gap:5px; }
  .pill { padding-inline:7px; }
  .legend { gap:8px; }
}
@container shell-content (max-width:870px) {
  .signals { grid-template-columns:minmax(0,1fr); row-gap:var(--gap); }
  .panel { display:flex; flex-direction:column; grid-row:auto; }
  .ring { width:140px; }
  .cache-main { gap:24px; }
}
@container shell-content (max-width:550px) {
  h3 { font-size:16.5px; }
  h3 small { margin-left:6px; font-size:11.5px; }
  .pill { font-size:10.5px; }
  .ring { width:clamp(102px,32cqw,139px); font-size:11px; }
  .ring strong { font-size:24px; }
  .cache-main { gap:14px; }
  .log-total strong { font-size:33px; }
  .legend { font-size:11px; }
}
@media (prefers-reduced-motion:reduce) {
  .arc, .bar span { transition:none; }
}
</style>
