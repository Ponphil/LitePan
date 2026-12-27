<script setup lang="ts">
import { computed } from "vue";

type AdminStateTone = "success" | "warning" | "brand" | "danger" | "muted";

const props = withDefaults(
  defineProps<{
    tone?: AdminStateTone;
    textOnly?: boolean;
  }>(),
  { tone: "muted", textOnly: false },
);

const glyph = computed(() => {
  switch (props.tone) {
    case "success":
      return "✓";
    case "warning":
      return "!";
    case "danger":
      return "×";
    case "brand":
      return "•";
    default:
      return "–";
  }
});
</script>

<template>
  <span
    class="admin-state-badge"
    :class="[`admin-state-badge--${tone}`, { 'admin-state-badge--text-only': textOnly }]"
  >
    <span v-if="!textOnly" class="admin-state-badge__mark" aria-hidden="true">{{ glyph }}</span>
    <span class="admin-state-badge__label"><slot /></span>
  </span>
</template>

<style scoped>
.admin-state-badge {
  --state-color: var(--text-muted);
  display: inline-flex;
  align-items: center;
  flex: none;
  gap: 6px;
  color: var(--text);
  font-size: 11.5px;
  font-weight: 600;
  line-height: 1;
  white-space: nowrap;
}

.admin-state-badge--success { --state-color: var(--success); }
.admin-state-badge--warning { --state-color: var(--warning); }
.admin-state-badge--brand { --state-color: var(--brand); }
.admin-state-badge--danger { --state-color: var(--danger); }
.admin-state-badge--muted { --state-color: var(--text-muted); color: var(--text-muted); }

.admin-state-badge__mark {
  display: inline-grid;
  place-items: center;
  flex: none;
  width: 18px;
  height: 18px;
  border-radius: 5px;
  background: color-mix(in srgb, var(--state-color) 13%, transparent);
  color: var(--state-color);
  font-size: 11px;
  font-weight: 700;
  line-height: 1;
}

.admin-state-badge--text-only {
  justify-content: center;
  min-height: 20px;
  padding: 0 6px;
  border-radius: 5px;
  background: color-mix(in srgb, var(--state-color) 13%, transparent);
  color: var(--state-color);
  font-size: 10px;
  font-weight: 700;
  letter-spacing: .04em;
  line-height: 1;
}
</style>
