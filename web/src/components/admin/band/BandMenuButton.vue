<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from "vue";
import AppDropdown from "@/components/base/AppDropdown.vue";
import SvgIcon from "@/components/icons/SvgIcon.vue";
import type { DropdownMenuItem } from "@/types/menu";

const props = withDefaults(
  defineProps<{
    panelHidden: boolean;
    settingsLabel?: string;
  }>(),
  { settingsLabel: "打开设置" },
);

const emit = defineEmits<{ "show-panel": []; "open-settings": [] }>();

const mobileQuery = window.matchMedia("(max-width: 768px)");
const mobile = ref(mobileQuery.matches);

function syncMobile(event: MediaQueryListEvent) {
  mobile.value = event.matches;
}

onMounted(() => mobileQuery.addEventListener("change", syncMobile));
onUnmounted(() => mobileQuery.removeEventListener("change", syncMobile));

const items = computed<DropdownMenuItem[]>(() => {
  const entries: DropdownMenuItem[] = [{ key: "open-settings", label: props.settingsLabel, type: "action" }];
  if (props.panelHidden) entries.unshift({ key: "show-panel", label: "打开信息面板", type: "action" });
  return entries;
});

function onSelect(key: string) {
  if (key === "show-panel") emit("show-panel");
  else if (key === "open-settings") emit("open-settings");
}
</script>

<template>
  <AppDropdown
    v-if="!mobile && panelHidden"
    :items="items"
    align="center"
    :min-width="0"
    density="compact"
    @select="onSelect"
  >
    <template #trigger="{ open, toggle }">
      <button
        type="button"
        class="band-menu-btn"
        :class="{ 'band-menu-btn--open': open }"
        :aria-expanded="open"
        aria-haspopup="menu"
        aria-label="信息面板"
        title="信息面板"
        @click.stop="toggle"
      >
        <SvgIcon name="hand-menu" :size="16" />
      </button>
    </template>
  </AppDropdown>
</template>

<style scoped>
.band-menu-btn {
  animation: band-menu-pop 0.26s cubic-bezier(0.34, 1.4, 0.64, 1) both;
  display: grid;
  place-items: center;
  width: 34px;
  height: 34px;
  border-radius: var(--radius-sm);
  border: 1px solid var(--border);
  background: var(--surface);
  color: var(--text-muted);
  cursor: pointer;
  transition: color 0.16s ease, border-color 0.16s ease, background 0.16s ease;
}
.band-menu-btn:not(:disabled):hover {
  color: var(--brand);
  border-color: color-mix(in srgb, var(--brand) 40%, var(--border));
}
.band-menu-btn--open {
  color: var(--brand);
  border-color: color-mix(in srgb, var(--brand) 45%, var(--border));
  background: var(--accent-soft);
}
@keyframes band-menu-pop {
  from {
    opacity: 0;
    transform: scale(0.4);
  }
  to {
    opacity: 1;
    transform: scale(1);
  }
}

@media (prefers-reduced-motion: reduce) {
  .band-menu-btn {
    animation: none;
  }
}
</style>
