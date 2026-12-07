<script setup lang="ts">
defineProps<{
  rows: Array<{
    key: string;
    label: string;
    value: string | number;
    suffix?: string;
    tone?: "warn";
    title?: string;
  }>;
}>();
</script>

<template>
  <div class="band-metrics">
    <div v-for="row in rows" :key="row.key" class="band-metrics__item" :title="row.title">
      <span>{{ row.label }}</span>
      <b class="band-metrics__value" :class="{ 'band-metrics__warn': row.tone === 'warn' }">
        {{ row.value }}
        <small v-if="row.suffix">{{ row.suffix }}</small>
      </b>
    </div>
  </div>
</template>

<style scoped>
.band-metrics {
  display: grid;
  align-content: center;
  gap: 10px;
  min-width: 0;
}

.band-metrics__item {
  display: flex;
  align-items: baseline;
  justify-content: space-between;
  gap: 4px 10px;
  min-width: 0;
}

.band-metrics__value {
  min-width: 0;
  color: var(--text);
  font: 500 20px/1.15 var(--band-serif);
  letter-spacing: -0.04em;
  font-variant-numeric: tabular-nums;
  overflow-wrap: anywhere;
  text-align: right;
}

.band-metrics__value small {
  display: inline-block;
  color: var(--text-muted);
  font-size: 0.7em;
  letter-spacing: 0;
  white-space: nowrap;
}

.band-metrics__warn { color: var(--band-warn); }

.band-metrics__item > span {
  color: var(--text-muted);
  font: 500 11px/1.3 var(--font-sans);
}

@container (max-width: 700px) {
  .band-metrics { grid-template-columns: repeat(2, minmax(0, 1fr)); }
  .band-metrics__item { display: block; }
  .band-metrics__value { display: block; margin-top: 3px; text-align: left; }
}

@media (max-width: 768px) {
  .band-metrics { grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 4px 8px; }
  .band-metrics__item { display: block; }
  .band-metrics__item > span { font-size: 10px; }
  .band-metrics__value { display: block; margin-top: 1px; text-align: left; font-size: 16px; }
}
</style>
