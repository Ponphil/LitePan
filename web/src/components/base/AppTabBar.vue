<script setup lang="ts">
interface Tab {
  key: string;
  label: string;
}

defineProps<{ tabs: Tab[]; modelValue: string }>();
const emit = defineEmits<{ "update:modelValue": [string] }>();
</script>

<template>
  <div class="tabbar">
    <div class="tabbar__tabs">
      <button
        v-for="t in tabs"
        :key="t.key"
        type="button"
        class="tabbar__tab"
        :class="{ 'tabbar__tab--active': t.key === modelValue }"
        @click="emit('update:modelValue', t.key)"
      >
        {{ t.label }}
      </button>
    </div>
    <div class="tabbar__actions">
      <slot name="actions" />
    </div>
  </div>
</template>

<style scoped>
.tabbar {
  display: flex;
  align-items: stretch;
  justify-content: space-between;
  gap: 16px;
  min-height: 48px;
  padding: 0 10px 0 0;
  background: var(--surface);
  border-radius: var(--radius-md);
  box-shadow: var(--shadow-card);
  margin-bottom: 18px;
  overflow: hidden;
}

.tabbar__tabs {
  display: flex;
  align-items: stretch;
  flex: 1;
  min-width: 0;
  gap: 0;
  overflow-x: auto;
  scrollbar-width: none;
}

.tabbar__tabs::-webkit-scrollbar {
  display: none;
}

.tabbar__tab {
  position: relative;
  z-index: 0;
  display: flex;
  align-items: center;
  min-height: 48px;
  padding: 0 18px;
  border: 0;
  border-radius: 0;
  background: transparent;
  color: var(--text-muted);
  font-size: 14px;
  font-weight: 600;
  white-space: nowrap;
  cursor: pointer;
  transition: color 0.15s ease, background 0.15s ease;
}

.tabbar__tab:hover {
  color: var(--text);
  background: var(--border-soft);
}

.tabbar__tab:focus-visible {
  outline: 2px solid var(--brand);
  outline-offset: -2px;
}

.tabbar__tab--active,
.tabbar__tab--active:hover {
  color: var(--text-on-brand);
  background: transparent;
}

.tabbar__tab--active::before {
  content: "";
  position: absolute;
  inset: 0;
  z-index: -1;
  border-radius: inherit;
  background: var(--brand);
  transform-origin: left center;
  animation: tab-fill 0.48s cubic-bezier(0.2, 0.8, 0.2, 1) both;
}

/* 第一个 Tab 选中时贴合 topmenu 左端：外侧圆角，右侧切平。 */
.tabbar__tab:first-child.tabbar__tab--active {
  border-radius: var(--radius-md) 0 0 var(--radius-md);
}

.tabbar__actions {
  display: flex;
  align-items: center;
  flex: 0 0 auto;
  gap: 10px;
  padding-left: 12px;
  position: relative;
  z-index: 1;
}

@keyframes tab-fill {
  from {
    transform: scaleX(0);
  }
  to {
    transform: scaleX(1);
  }
}

@media (max-width: 720px) {
  .tabbar {
    min-height: 44px;
    padding-right: 8px;
    gap: 8px;
  }

  .tabbar__tab {
    min-height: 44px;
    padding: 0 14px;
    font-size: 13px;
  }

  .tabbar__actions {
    gap: 6px;
    padding-left: 6px;
  }
}

@media (prefers-reduced-motion: reduce) {
  .tabbar__tab--active::before {
    animation: none;
    transform: scaleX(1);
  }
}
</style>
