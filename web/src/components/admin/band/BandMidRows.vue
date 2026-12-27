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
  display: flex;
  flex-direction: column;
  gap: 3px;
  min-width: 0;
}

.band-metrics__item {
  min-width: 0;
}

.band-metrics__item:first-child {
  display: block;
}

.band-metrics__item:not(:first-child) {
  display: flex;
  align-items: baseline;
  gap: 4px;
}

.band-metrics__value {
  min-width: 0;
  color: var(--text);
  font-variant-numeric: tabular-nums;
  overflow-wrap: anywhere;
}

.band-metrics__item:first-child .band-metrics__value {
  display: block;
  margin-top: 2px;
  font: 500 23px/1.15 var(--band-serif);
  letter-spacing: -0.04em;
  text-align: left;
}

.band-metrics__item:not(:first-child) .band-metrics__value {
  display: inline;
  margin-left: 0;
  color: var(--text-regular);
  font: 650 10.5px/1.4 var(--font-sans);
  letter-spacing: 0;
  text-align: left;
}

.band-metrics__value small {
  display: inline-block;
  color: var(--text-muted);
  font-size: 0.7em;
  letter-spacing: 0;
  white-space: nowrap;
}

.band-metrics__item > span {
  display: block;
  color: var(--text-muted);
  font: 500 11px/1.3 var(--font-sans);
}

.band-metrics__item:not(:first-child) > span {
  font-size: 10.5px;
}

.band-metrics__warn { color: var(--band-warn); }

@media (max-width: 768px) {
  .band-metrics__item:first-child > span { font-size: 10px; }
  .band-metrics__item:first-child .band-metrics__value { font-size: 18px; }
  .band-metrics__item:not(:first-child) > span { font-size: 10px; }
}
</style>
