<script setup lang="ts">
import { computed } from "vue";

const props = defineProps<{ type: string }>();
const label = computed(() => (props.type === "readonly" ? "只读" : "执行"));
const tone = computed(() => (props.type === "readonly" ? "readonly" : "task"));
</script>

<template>
  <svg
    class="api-key-seal"
    :class="`api-key-seal--${tone}`"
    viewBox="0 0 64 64"
    aria-hidden="true"
  >
    <path
      class="api-key-seal__edge"
      d="M 32.00 5.00 Q 36.85 1.38 40.34 6.32 Q 46.07 4.38 47.87 10.16 Q 53.92 10.08 53.84 16.13 Q 59.62 17.93 57.68 23.66 Q 62.62 27.15 59.00 32.00 Q 62.62 36.85 57.68 40.34 Q 59.62 46.07 53.84 47.87 Q 53.92 53.92 47.87 53.84 Q 46.07 59.62 40.34 57.68 Q 36.85 62.62 32.00 59.00 Q 27.15 62.62 23.66 57.68 Q 17.93 59.62 16.13 53.84 Q 10.08 53.92 10.16 47.87 Q 4.38 46.07 6.32 40.34 Q 1.38 36.85 5.00 32.00 Q 1.38 27.15 6.32 23.66 Q 4.38 17.93 10.16 16.13 Q 10.08 10.08 16.13 10.16 Q 17.93 4.38 23.66 6.32 Q 27.15 1.38 32.00 5.00 Z"
    />
    <circle class="api-key-seal__ring" cx="32" cy="32" r="21.5" />
    <circle class="api-key-seal__dash" cx="32" cy="32" r="18" />
    <g class="api-key-seal__stars">
      <path d="M32 5.9l1.35 2.8 2.8 1.35-2.8 1.35L32 14.2l-1.35-2.8-2.8-1.35 2.8-1.35z" />
      <path d="M32 5.9l1.35 2.8 2.8 1.35-2.8 1.35L32 14.2l-1.35-2.8-2.8-1.35 2.8-1.35z" transform="rotate(90 32 32)" />
      <path d="M32 5.9l1.35 2.8 2.8 1.35-2.8 1.35L32 14.2l-1.35-2.8-2.8-1.35 2.8-1.35z" transform="rotate(180 32 32)" />
      <path d="M32 5.9l1.35 2.8 2.8 1.35-2.8 1.35L32 14.2l-1.35-2.8-2.8-1.35 2.8-1.35z" transform="rotate(270 32 32)" />
    </g>
    <text class="api-key-seal__label" x="32" y="35.5" text-anchor="middle">{{ label }}</text>
    <path class="api-key-seal__underline" d="M27 39.5h10" />
  </svg>
</template>

<style scoped>
.api-key-seal {
  width: 40px;
  height: 40px;
  flex: none;
  color: var(--accent-text);
  transform: rotate(-8deg);
  overflow: visible;
}

.api-key-seal--readonly {
  color: var(--success);
}

.api-key-seal__edge {
  fill: currentColor;
  fill-opacity: 0.045;
  stroke: currentColor;
  stroke-width: 1.25;
  stroke-linejoin: round;
}

.api-key-seal__ring {
  fill: none;
  stroke: currentColor;
  stroke-width: 1.2;
}

.api-key-seal__dash {
  fill: none;
  stroke: currentColor;
  stroke-width: 0.7;
  stroke-dasharray: 1 2;
}

.api-key-seal__stars {
  fill: currentColor;
  opacity: 0.82;
}

.api-key-seal__label {
  fill: currentColor;
  font-family: "PingFang SC", "Microsoft YaHei", sans-serif;
  font-size: 10.5px;
  font-weight: 700;
  letter-spacing: 0.8px;
}

.api-key-seal__underline {
  fill: none;
  stroke: currentColor;
  stroke-width: 0.8;
  opacity: 0.7;
}
</style>
