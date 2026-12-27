<script setup lang="ts">
withDefaults(
  defineProps<{
    title: string;
    description?: string;
    watermark?: string;
    count?: number;
    countUnit?: string;
  }>(),
  { description: "", watermark: "", countUnit: "个任务" },
);

const formatCount = (value: number) => String(value).padStart(2, "0");
</script>

<template>
  <header class="task-panel-head">
    <div class="task-panel-head__title">
      <span
        v-if="count !== undefined"
        class="task-panel-head__stat"
        :aria-label="`共 ${count} ${countUnit}`"
        :title="`共 ${count} ${countUnit}`"
      >
        <strong>{{ formatCount(count) }}</strong>
      </span>
      <div class="task-panel-head__copy">
        <span v-if="watermark" class="task-panel-head__watermark" aria-hidden="true">{{ watermark }}</span>
        <h2>{{ title }}</h2>
        <p v-if="description">{{ description }}</p>
      </div>
    </div>
    <div class="task-panel-head__actions">
      <slot name="actions" />
    </div>
  </header>
</template>

<style scoped>
.task-panel-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 14px;
  padding: 16px 20px;
  border-bottom: 1px solid var(--line);
  border-radius: var(--radius-md) var(--radius-md) 0 0;
  background: var(--surface-sunken);
  overflow: hidden;
}

.task-panel-head__title {
  display: flex;
  align-items: center;
  gap: 16px;
  min-width: 0;
}

.task-panel-head__stat {
  display: flex;
  align-items: baseline;
  flex: none;
  gap: 4px;
  white-space: nowrap;
}

.task-panel-head__stat strong {
  color: var(--brand);
  font-family: ui-monospace, "SFMono-Regular", Menlo, Consolas, monospace;
  font-size: 38px;
  font-weight: 600;
  letter-spacing: -.08em;
  line-height: 1;
}

.task-panel-head__copy {
  position: relative;
  min-width: 0;
  padding-left: 16px;
  border-left: 1px solid var(--border);
}

.task-panel-head__watermark {
  position: absolute;
  top: 50%;
  left: 13px;
  z-index: 0;
  color: var(--brand);
  font-family: ui-monospace, "SFMono-Regular", Menlo, Consolas, monospace;
  font-size: 76px;
  font-weight: 600;
  letter-spacing: -.065em;
  line-height: .8;
  opacity: .075;
  white-space: nowrap;
  pointer-events: none;
  user-select: none;
  transform: translateY(-53%);
  -webkit-mask-image: linear-gradient(90deg, #000 0, #000 60%, transparent 100%);
  mask-image: linear-gradient(90deg, #000 0, #000 60%, transparent 100%);
}

.task-panel-head__copy > h2,
.task-panel-head__copy > p {
  position: relative;
  z-index: 1;
}

.task-panel-head h2 {
  margin: 0;
  color: var(--text);
  font-size: 17px;
  font-weight: 700;
  letter-spacing: -.015em;
  line-height: 1.35;
}

.task-panel-head p {
  margin: 3px 0 0;
  color: var(--text-muted);
  font-size: 12.5px;
  line-height: 1.5;
}

.task-panel-head__actions {
  position: relative;
  z-index: 1;
  display: flex;
  align-items: center;
  gap: 12px;
  flex: none;
}

@media (max-width: 700px) {
  .task-panel-head {
    align-items: flex-start;
    flex-wrap: wrap;
  }

  .task-panel-head__title { gap: 12px; }
  .task-panel-head__stat strong { font-size: 30px; }
  .task-panel-head__copy { padding-left: 12px; }
  .task-panel-head__watermark { left: 9px; font-size: 56px; }
  .task-panel-head h2 { font-size: 16px; }
}
</style>
