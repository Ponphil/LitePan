<script setup lang="ts">
import { computed, ref, useId } from "vue";
import SvgIcon from "@/components/icons/SvgIcon.vue";

type Segment = {
  key: string;
  label: string;
  value: number;
  tone: "brand" | "success" | "warn" | "muted";
};

const props = withDefaults(
  defineProps<{
    heading: string;
    ringPercent?: number | null;
    ringLabel: string;
    ringCaption?: string;
    barLabel?: string;
    totalUnit?: string;
    barSegments: Segment[];
    setupTitle: string;
    setupRows: Array<{ label: string; value: string }>;
  }>(),
  {
    ringPercent: null,
    ringCaption: "",
    barLabel: "任务信号",
    totalUnit: "个任务",
  },
);

const emit = defineEmits<{ "open-settings": []; dismiss: [event?: MouseEvent] }>();

const gradientId = `band-ring-${useId()}`;
const radius = 38;
const circumference = 2 * Math.PI * radius;
const arcLength = circumference * 0.75;
const rate = computed(() =>
  props.ringPercent !== null && Number.isFinite(props.ringPercent)
    ? Math.max(0, Math.min(100, Math.round(props.ringPercent)))
    : null,
);
const markerAngle = computed(() => (135 + (rate.value ?? 100) * 2.7) * Math.PI / 180);
const hasWarning = computed(() => props.barSegments.some((segment) => segment.tone === "warn" && segment.value > 0));
const total = computed(() => props.barSegments.reduce((sum, segment) => sum + segment.value, 0));

// 每类至少保留一根刻度。任务多于 12 个时按比例缩放，图例始终显示真实数量。
const heights = [28, 38, 21, 44, 31, 18, 42, 24, 36, 16, 40, 29];
const ticks = computed(() => {
  const segments = props.barSegments.filter((segment) => segment.value > 0);
  const budget = heights.length - segments.length;
  const remaining = total.value - segments.length;
  let cumulative = 0;
  let used = 0;
  return segments.flatMap((segment) => {
    cumulative += segment.value - 1;
    const next = total.value <= heights.length ? cumulative : Math.round(cumulative * budget / remaining);
    const count = next - used + 1;
    used = next;
    return Array.from({ length: count }, () => segment);
  });
});

const setupHint = computed(() =>
  props.setupRows.map((row) => `${row.label} ${row.value || "—"}`).join(" · "),
);
const detailsExpanded = ref(false);
</script>

<template>
  <section
    class="signal-band"
    :class="{ 'signal-band--expanded': detailsExpanded }"
    :aria-label="`${heading}信息栏`"
  >
    <div class="signal-band__layout">
      <button
        type="button"
        class="signal-band__dismiss"
        title="隐藏信息栏"
        aria-label="隐藏信息栏"
        @click="emit('dismiss', $event)"
      >HIDE</button>

      <div class="signal-band__lead">
        <div class="signal-band__heading">{{ heading }}</div>
        <div class="signal-band__gauge">
          <div class="band-ring">
            <svg viewBox="0 0 96 96" aria-hidden="true" focusable="false">
              <defs>
                <linearGradient :id="gradientId" x1="0" y1="1" x2="1" y2="0">
                  <stop offset="0" stop-color="var(--band-blue)" />
                  <stop offset="1" stop-color="var(--band-cyan)" />
                </linearGradient>
              </defs>
              <circle class="band-ring__ticks" cx="48" cy="48" :r="radius" transform="rotate(135 48 48)" />
              <circle class="band-ring__inner" cx="48" cy="48" r="29" />
              <circle
                v-if="rate !== null && rate > 0"
                class="band-ring__arc"
                cx="48"
                cy="48"
                :r="radius"
                :stroke="`url(#${gradientId})`"
                :stroke-dasharray="`${arcLength * rate / 100} ${circumference}`"
                transform="rotate(135 48 48)"
              />
              <circle
                v-if="hasWarning"
                class="band-ring__marker"
                :cx="48 + radius * Math.cos(markerAngle)"
                :cy="48 + radius * Math.sin(markerAngle)"
                r="2.2"
              />
            </svg>
            <b class="band-ring__value">{{ rate === null ? "—" : `${rate}%` }}</b>
          </div>
          <div class="signal-band__ring-label">
            <b>{{ ringLabel }}</b>
            <span>{{ rate === null ? "暂无记录" : ringCaption }}</span>
          </div>
        </div>
      </div>

      <div class="signal-band__chart">
        <div class="signal-band__chart-head">
          <span>{{ barLabel }}</span>
          <b>{{ total.toLocaleString() }} {{ totalUnit }}</b>
        </div>
        <div class="signal-band__ticks" aria-hidden="true">
          <i
            v-for="(tick, index) in ticks"
            :key="index"
            :class="`signal-band__tick--${tick.tone}`"
            :style="{ height: `${heights[index]}px` }"
          />
        </div>
        <ul class="signal-band__legend">
          <li v-for="segment in barSegments" :key="segment.key" :class="`signal-band__legend--${segment.tone}`">
            <b>{{ segment.value.toLocaleString() }}</b> {{ segment.label }}
          </li>
        </ul>
      </div>

      <div class="signal-band__mobile-actions">
        <button
          type="button"
          class="signal-band__mobile-action signal-band__mobile-action--settings"
          :title="setupHint ? `${setupTitle} · ${setupHint}` : setupTitle"
          :aria-label="setupTitle"
          @click="emit('open-settings')"
        >
          <SvgIcon name="hand-settings" :size="15" />
        </button>
        <button
          v-if="$slots.metrics || $slots.actions"
          type="button"
          class="signal-band__mobile-action"
          :title="detailsExpanded ? '收起详细信息' : '展开详细信息'"
          :aria-label="detailsExpanded ? '收起详细信息' : '展开详细信息'"
          :aria-expanded="detailsExpanded"
          @click="detailsExpanded = !detailsExpanded"
        >
          <SvgIcon
            name="hand-chevron-down"
            :size="14"
            :class-name="`signal-band__expand-icon${detailsExpanded ? ' is-open' : ''}`"
          />
        </button>
      </div>

      <div class="signal-band__right">
        <slot name="metrics" />
        <div
          class="signal-band__actions"
          :class="{ 'signal-band__actions--settings-only': !$slots.actions }"
        >
          <button
            type="button"
            class="band-action band-action--settings"
            :title="setupHint ? `${setupTitle} · ${setupHint}` : setupTitle"
            :aria-label="setupTitle"
            @click="emit('open-settings')"
          >
            <SvgIcon name="hand-settings" :size="16" />
          </button>
          <slot name="actions" />
        </div>
      </div>
    </div>
  </section>
</template>

<style scoped>
.signal-band {
  --band-rule: color-mix(in srgb, var(--text) 14%, transparent);
  --band-blue: #4c74df;
  --band-cyan: #22d3ee;
  --band-warn: #bc4524;
  --band-serif: "Iowan Old Style", "Palatino Linotype", Palatino, Georgia, serif;

  container-type: inline-size;
  border: 1px solid var(--band-rule);
  border-radius: var(--radius-md);
  background: var(--surface);
  box-shadow: var(--shadow-card);
  overflow: hidden;
}

:global(:root[data-theme="dark"] .signal-band) {
  --band-blue: #7698ff;
  --band-warn: #ff8866;
}

.signal-band__layout {
  position: relative;
  display: grid;
  grid-template-columns: clamp(174px, 21%, 282px) minmax(0, 1fr) minmax(260px, 24%);
  min-height: 126px;
}

.signal-band__layout::before {
  content: "";
  position: absolute;
  inset: 0 0 auto;
  height: 2px;
  background: linear-gradient(90deg, var(--band-blue), var(--band-cyan) 55%, var(--band-warn));
  pointer-events: none;
}

.signal-band__lead,
.signal-band__chart {
  display: flex;
  min-width: 0;
  padding: 12px 24px;
  flex-direction: column;
  justify-content: center;
  border-right: 1px solid var(--band-rule);
}

.signal-band__heading,
.signal-band__chart-head {
  color: var(--text-muted);
  font-size: 10px;
  font-weight: 650;
  letter-spacing: 0.14em;
}

.signal-band__gauge {
  display: flex;
  align-items: center;
  gap: 12px;
  margin-top: 4px;
}

.band-ring {
  flex: none;
  position: relative;
  width: 92px;
  height: 92px;
  display: grid;
  place-items: center;
}

.band-ring svg {
  position: absolute;
  inset: 0;
  width: 100%;
  height: 100%;
  fill: none;
}

.band-ring__ticks {
  stroke: var(--band-rule);
  stroke-width: 8;
  stroke-dasharray: 1.2 7.5;
}

.band-ring__inner { stroke: var(--band-rule); }
.band-ring__arc { stroke-width: 2.6; stroke-linecap: round; }
.band-ring__marker { fill: var(--band-warn); }

.band-ring__value {
  font: 500 23px/1 var(--band-serif);
  letter-spacing: -0.045em;
  font-variant-numeric: tabular-nums;
}

.signal-band__ring-label { min-width: 0; }
.signal-band__ring-label b { display: block; font-size: 12px; font-weight: 650; }
.signal-band__ring-label span { display: block; color: var(--text-muted); font-size: 10px; }

.signal-band__chart-head {
  display: flex;
  flex-wrap: wrap;
  justify-content: space-between;
  gap: 4px 12px;
}

.signal-band__chart-head b {
  color: var(--text-regular);
  font-variant-numeric: tabular-nums;
  letter-spacing: 0.05em;
}

.signal-band__ticks {
  display: flex;
  justify-content: space-between;
  align-items: end;
  gap: 4px;
  height: 51px;
  border-bottom: 1px solid var(--band-rule);
}

.signal-band__ticks i {
  width: 11px;
  min-width: 3px;
  border-radius: 2px 2px 0 0;
  background: var(--band-rule);
}

.signal-band__ticks .signal-band__tick--success { background: var(--text-regular); }
.signal-band__ticks .signal-band__tick--warn { background: var(--band-warn); }
.signal-band__ticks .signal-band__tick--brand { background: var(--band-blue); }

.signal-band__legend {
  display: flex;
  flex-wrap: wrap;
  justify-content: space-between;
  gap: 4px 10px;
  margin: 6px 0 0;
  padding: 0;
  list-style: none;
  font-size: 11px;
  color: var(--text-muted);
}

.signal-band__legend b { color: var(--text-regular); font-variant-numeric: tabular-nums; }
.signal-band__legend--warn b { color: var(--band-warn); }
.signal-band__legend--brand b { color: var(--band-blue); }

.signal-band__right {
  display: grid;
  grid-template-columns: minmax(0, 1fr) auto;
  min-width: 0;
  padding: 22px 15px 12px 17px;
  gap: 12px;
}

.signal-band__actions {
  display: flex;
  flex-direction: column;
  justify-content: center;
  align-items: center;
  gap: 2px;
}

.signal-band__mobile-actions {
  display: none;
}

.signal-band__expand-icon {
  transition: transform 0.2s ease;
}

.signal-band__expand-icon.is-open {
  transform: rotate(180deg);
}

.signal-band__actions :deep(.band-action),
.signal-band__dismiss {
  border: 0;
  background: transparent;
  color: var(--text-muted);
  cursor: pointer;
}

.signal-band__actions :deep(.band-action) {
  display: grid;
  place-items: center;
  width: 34px;
  height: 28px;
  padding: 0;
  border-radius: var(--radius-xs);
}

.signal-band__actions :deep(.band-action:enabled:hover) {
  color: var(--brand);
  background: color-mix(in srgb, var(--band-blue) 10%, transparent);
}

.signal-band__actions :deep(.band-action--settings) {
  color: var(--brand);
  background: color-mix(in srgb, var(--band-blue) 13%, transparent);
}

.signal-band__actions :deep(.band-action--settings:hover) {
  background: color-mix(in srgb, var(--band-blue) 22%, transparent);
}

.signal-band__actions :deep(.band-action--danger:enabled:hover) {
  color: var(--danger);
}

.signal-band__actions :deep(.band-action:disabled) {
  opacity: 0.5;
  cursor: not-allowed;
}

.signal-band__dismiss {
  position: absolute;
  z-index: 1;
  top: 7px;
  right: 10px;
  padding: 4px 6px;
  font: 650 10px var(--font-sans);
  letter-spacing: 0.15em;
  opacity: 0;
  transition: opacity 0.16s ease, color 0.16s ease;
}

.signal-band__dismiss:hover { color: var(--band-warn); }
.signal-band:hover .signal-band__dismiss,
.signal-band:focus-within .signal-band__dismiss { opacity: 1; }
.signal-band__layout :deep(button:focus-visible) { outline: 2px solid var(--brand); outline-offset: 2px; }

@container (max-width: 920px) {
  .signal-band__lead,
  .signal-band__chart,
  .signal-band__right { padding-inline: 14px; }
}

@container (max-width: 700px) {
  .signal-band__layout { grid-template-columns: minmax(0, 1fr) minmax(0, 1.4fr); }
  .signal-band__chart { border-right: 0; padding-top: 26px; }
  .signal-band__right { grid-column: 1 / -1; border-top: 1px solid var(--band-rule); padding-block: 10px; }
  .signal-band__actions { flex-direction: row; }
}

@media (max-width: 768px) {
  .signal-band__layout {
    grid-template-columns: minmax(94px, 1fr) minmax(0, 2fr) 38px;
    min-height: 0;
  }

  .signal-band__mobile-actions {
    grid-column: 3;
    grid-row: 1;
    display: flex;
    flex-direction: column;
    align-items: center;
    justify-content: center;
    gap: 5px;
    padding: 4px 3px;
    border-left: 1px solid var(--band-rule);
  }

  .signal-band__mobile-action {
    width: 30px;
    height: 28px;
    padding: 0;
    display: grid;
    place-items: center;
    border: 0;
    border-radius: var(--radius-xs);
    background: transparent;
    color: var(--text-muted);
    cursor: pointer;
  }

  .signal-band__mobile-action:enabled:hover {
    color: var(--brand);
    background: color-mix(in srgb, var(--band-blue) 10%, transparent);
  }

  .signal-band__mobile-action--settings {
    color: var(--brand);
    background: color-mix(in srgb, var(--band-blue) 13%, transparent);
  }

  .signal-band__mobile-action--settings:enabled:hover {
    background: color-mix(in srgb, var(--band-blue) 22%, transparent);
  }

  .signal-band__dismiss { display: none; }

  .signal-band__heading,
  .signal-band__ring-label span,
  .signal-band__chart-head > span,
  .signal-band__ticks,
  .signal-band__actions--settings-only,
  .signal-band__actions .band-action--settings { display: none; }

  .signal-band__lead {
    padding: 9px 0 8px 9px;
    border: 0;
  }

  .signal-band__gauge { gap: 4px; margin: 0; }
  .band-ring { width: 41px; height: 41px; }
  .band-ring__value { font-size: 13px; }
  .signal-band__ring-label b { font-size: 10px; }

  .signal-band__chart {
    padding: 8px 8px 7px;
    border: 0;
  }

  .signal-band__chart-head { line-height: 1.2; }
  .signal-band__legend { justify-content: flex-start; gap: 2px 8px; margin-top: 3px; font-size: 10px; }
  .signal-band__legend li { white-space: nowrap; }

  .signal-band__right {
    grid-column: 1 / -1;
    grid-row: 2;
    max-height: 0;
    padding: 0 9px;
    gap: 0;
    border-top: 0;
    opacity: 0;
    overflow: hidden;
    visibility: hidden;
    pointer-events: none;
    transition: max-height 0.22s ease, opacity 0.18s ease, padding 0.22s ease;
  }

  .signal-band--expanded .signal-band__right {
    max-height: 120px;
    padding: 5px 9px 7px;
    border-top: 1px solid var(--band-rule);
    opacity: 1;
    visibility: visible;
    pointer-events: auto;
  }

  .signal-band__actions { flex-direction: row; margin-inline-start: 6px; }
  .signal-band__mobile-actions { display: flex; }
}

@media (hover: none) {
  .signal-band__dismiss { opacity: 1; min-height: 32px; min-width: 44px; }
  .signal-band__actions :deep(.band-action:not(.band-action--settings)) { height: 36px; }
}

@media (prefers-reduced-motion: reduce) {
  .signal-band__dismiss { transition: none; }
}
</style>
