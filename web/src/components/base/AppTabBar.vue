<script setup lang="ts">
import { onActivated, onBeforeUnmount, onDeactivated, onMounted, ref } from "vue";

interface Tab {
  key: string;
  label: string;
}

defineProps<{ tabs: Tab[]; modelValue: string }>();
const emit = defineEmits<{ "update:modelValue": [string] }>();

// 桌面端把 tabs 投到 AdminShell 的全局 header；小屏仍保留原来的内容内 tabbar。
// 页面 actions 始终投到全局 header 的三个操作图标左侧。
const headerPlacement = ref(
  typeof window !== "undefined" && window.matchMedia("(min-width: 769px)").matches,
);
const active = ref(true);
let headerMedia: MediaQueryList | null = null;

function syncHeaderPlacement() {
  headerPlacement.value = headerMedia?.matches ?? false;
}

onMounted(() => {
  headerMedia = window.matchMedia("(min-width: 769px)");
  syncHeaderPlacement();
  headerMedia.addEventListener("change", syncHeaderPlacement);
});

onBeforeUnmount(() => {
  headerMedia?.removeEventListener("change", syncHeaderPlacement);
});

// AdminView 用 KeepAlive 缓存页面；停用时必须把投到 header 的节点一起撤走。
onActivated(() => {
  active.value = true;
});

onDeactivated(() => {
  active.value = false;
});
</script>

<template>
  <Teleport v-if="headerPlacement && active" defer to="#admin-chrome-tabs">
    <div class="tabbar__tabs tabbar__tabs--header">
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
  </Teleport>
  <Teleport v-if="active" defer to="#admin-chrome-actions">
    <div v-if="$slots.actions" class="tabbar__actions tabbar__actions--header">
      <slot name="actions" />
    </div>
  </Teleport>

  <div v-if="!headerPlacement" class="tabbar">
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

/* 投到全局 header 的桌面形态：不再是一张白卡，只用下划线标当前位置。 */
.tabbar__tabs--header {
  flex: 0 1 auto;
  align-self: stretch;
  min-width: 0;
  max-width: 62vw;
  gap: 26px;
}

.tabbar__tabs--header .tabbar__tab {
  min-height: var(--admin-chrome-h, 44px);
  padding: 0 1px;
  font-size: 13px;
}

.tabbar__tabs--header .tabbar__tab:hover {
  background: transparent;
}

.tabbar__tabs--header .tabbar__tab--active,
.tabbar__tabs--header .tabbar__tab--active:hover {
  color: var(--text);
  background: transparent;
}

.tabbar__tabs--header .tabbar__tab--active::before {
  display: none;
}

.tabbar__tabs--header .tabbar__tab--active::after {
  content: "";
  position: absolute;
  right: 0;
  bottom: 0;
  left: 0;
  height: 2px;
  border-radius: 2px 2px 0 0;
  background: var(--brand);
}

.tabbar__tabs--header .tabbar__tab:first-child.tabbar__tab--active {
  border-radius: 0;
}

.tabbar__actions--header {
  padding-left: 12px;
  border-left: 1px solid var(--border-soft);
}

@keyframes tab-fill {
  from {
    transform: scaleX(0);
  }
  to {
    transform: scaleX(1);
  }
}

@media (max-width: 768px) {
  .tabbar {
    min-height: 44px;
    padding: 0;
    gap: 0;
  }

  .tabbar__tabs {
    overflow-x: hidden;
  }

  /* 小屏固定单行：四个 tab 等宽，不再换行。 */
  .tabbar__tab {
    flex: 1 1 0;
    min-width: 0;
    min-height: 44px;
    justify-content: center;
    padding: 0 4px;
    overflow: hidden;
    text-overflow: ellipsis;
    font-size: 12px;
  }

  .tabbar__tab:last-child.tabbar__tab--active {
    border-radius: 0 var(--radius-md) var(--radius-md) 0;
  }

  .tabbar__tab:first-child:last-child.tabbar__tab--active {
    border-radius: var(--radius-md);
  }

}

@media (prefers-reduced-motion: reduce) {
  .tabbar__tab--active::before {
    animation: none;
    transform: scaleX(1);
  }
}
</style>
