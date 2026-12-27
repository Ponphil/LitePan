<script setup lang="ts">
import AdminStatusIcon from "@/components/admin/AdminStatusIcon.vue";
import type { AdminRunStatusVariant } from "@/components/admin/adminRunStatus";

withDefaults(
  defineProps<{
    variant: AdminRunStatusVariant;
    primary: string;
    summary?: string;
  }>(),
  { summary: "" },
);
</script>

<template>
  <div class="admin-run-activity" :class="`admin-run-activity--${variant}`">
    <AdminStatusIcon :variant="variant" />
    <div class="admin-run-activity__body">
      <span class="admin-run-activity__primary">{{ primary }}</span>
      <span v-if="summary" class="admin-run-activity__summary">{{ summary }}</span>
    </div>
  </div>
</template>

<style scoped>
.admin-run-activity {
  display: flex;
  align-items: flex-start;
  gap: 8px;
  padding-top: 10px;
}

.admin-run-activity--running :deep(.admin-status-icon) {
  margin-top: 2px;
  color: var(--brand);
}

.admin-run-activity__body {
  display: flex;
  flex: 1;
  flex-wrap: wrap;
  align-items: baseline;
  gap: 2px 18px;
  min-width: 0;
}

.admin-run-activity__primary {
  color: var(--text);
  font-size: 12.5px;
  font-weight: 600;
  line-height: 1.5;
  overflow-wrap: anywhere;
}

.admin-run-activity__summary {
  margin-left: auto;
  color: var(--text-muted);
  font-size: 12px;
  line-height: 1.5;
  white-space: nowrap;
}

@media (max-width: 768px) {
  .admin-run-activity__summary { margin-left: 0; }
}
</style>
