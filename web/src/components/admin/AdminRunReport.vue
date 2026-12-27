<script setup lang="ts">
import AdminStatusIcon from "@/components/admin/AdminStatusIcon.vue";
import type { AdminRunStatusVariant } from "@/components/admin/adminRunStatus";

withDefaults(
  defineProps<{
    variant: AdminRunStatusVariant;
    label: string;
    summary?: string;
  }>(),
  { summary: "" },
);
</script>

<template>
  <div class="admin-run-report" :class="`admin-run-report--${variant}`">
    <span class="admin-run-report__icon">
      <AdminStatusIcon :variant="variant" />
    </span>
    <span class="admin-run-report__copy">
      <span class="admin-run-report__label">{{ label }}</span>
      <span v-if="summary" class="admin-run-report__summary">{{ summary }}</span>
    </span>
  </div>
</template>

<style scoped>
.admin-run-report {
  --report-color: var(--text-muted);
  display: flex;
  align-items: center;
  gap: 10px;
  min-width: 0;
}

.admin-run-report--success { --report-color: var(--success); }
.admin-run-report--warning { --report-color: var(--warning); }
.admin-run-report--error { --report-color: var(--danger); }
.admin-run-report--running { --report-color: var(--brand); }

.admin-run-report__icon {
  display: inline-grid;
  place-items: center;
  flex: none;
  width: 32px;
  height: 32px;
  border: 1px solid color-mix(in srgb, var(--report-color) 18%, transparent);
  border-radius: 8px;
  background: color-mix(in srgb, var(--report-color) 11%, transparent);
  color: var(--report-color);
}

.admin-run-report__copy {
  display: flex;
  align-items: baseline;
  gap: 4px;
  min-width: 0;
  overflow: hidden;
  white-space: nowrap;
}

.admin-run-report__label {
  flex: none;
  color: var(--text);
  font-size: 12.5px;
  font-weight: 600;
  line-height: 1.4;
}

.admin-run-report--warning .admin-run-report__label { color: var(--warning); }
.admin-run-report--error .admin-run-report__label { color: var(--danger); }
.admin-run-report--pending .admin-run-report__label { color: var(--text-muted); }

.admin-run-report__summary {
  min-width: 0;
  overflow: hidden;
  color: var(--text-muted);
  font-size: 12px;
  line-height: 1.4;
  text-overflow: ellipsis;
}

.admin-run-report__summary::before {
  margin-right: 4px;
  color: var(--text-muted);
  content: "·";
}
</style>
