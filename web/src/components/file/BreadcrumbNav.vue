<script setup lang="ts">
import { computed, nextTick, onMounted, onUnmounted, ref, watch } from "vue";
import type { Crumb } from "@/stores/browser";

// compact：窄对话框专用，深度>3 时收缩为根+…+末两级。
// maxVisible：可选，覆盖折叠阈值（简约首页导航用，空间被账号下拉占用时单独限定）。
const props = defineProps<{ items: Crumb[]; compact?: boolean; maxVisible?: number; adaptive?: boolean }>();
const emit = defineEmits<{ navigate: [index: number] }>();

function collapseThreshold(width: number) {
  if (width >= 1400) return 8;
  if (width >= 1200) return 8;
  if (width >= 1000) return 7;
  if (width >= 800) return 5;
  return 4;
}

const screenThreshold = ref(collapseThreshold(window.innerWidth));
const measureRef = ref<HTMLElement | null>(null);
const ellipsisMeasureRef = ref<HTMLElement | null>(null);
const adaptiveTailStart = ref<number | null>(null);
const menuOpen = ref(false);
const rootRef = ref<HTMLElement | null>(null);

function toggleMenu() {
  if (!collapsed.value) return;
  menuOpen.value = !menuOpen.value;
}

function closeMenu() {
  menuOpen.value = false;
}

function onDocumentPointerDown(event: PointerEvent) {
  if (!menuOpen.value) return;
  if (rootRef.value?.contains(event.target as Node)) return;
  closeMenu();
}

function onKeydown(event: KeyboardEvent) {
  if (event.key === "Escape") closeMenu();
}

const maxItems = computed(() => {
  const count = props.items.length;
  const threshold = screenThreshold.value;
  return count <= threshold ? count : threshold + 1;
});

const tailStart = computed(() => {
  const count = props.items.length;
  if (count < 3) return null;
  if (props.adaptive) return adaptiveTailStart.value === null
    ? null
    : Math.min(adaptiveTailStart.value, count - 1);
  const threshold = props.compact ? 3 : (props.maxVisible ?? maxItems.value);
  const tailCount = props.compact ? 2 : Math.max(1, threshold - 2);
  return count > threshold ? Math.max(2, count - tailCount) : null;
});
const collapsed = computed(() => tailStart.value !== null);

function updateCollapsed() {
  if (!props.adaptive) return;
  const nav = rootRef.value;
  const measure = measureRef.value;
  const ellipsis = ellipsisMeasureRef.value;
  if (!nav || !measure || !ellipsis || nav.clientWidth === 0) return;
  const availableWidth = nav.clientWidth - 2;
  const crumbs = Array.from(measure.children);
  if (crumbs.length < 3 || measure.getBoundingClientRect().width <= availableWidth) {
    adaptiveTailStart.value = null;
    return;
  }

  const gap = Number.parseFloat(getComputedStyle(measure).columnGap) || 0;
  let start = crumbs.length - 1;
  let width = crumbs[0].getBoundingClientRect().width + ellipsis.getBoundingClientRect().width
    + crumbs[start].getBoundingClientRect().width + 2 * gap;
  while (start > 2) {
    const nextWidth = width + crumbs[start - 1].getBoundingClientRect().width + gap;
    if (nextWidth > availableWidth) break;
    width = nextWidth;
    start -= 1;
  }
  adaptiveTailStart.value = start;
}

function onResize() {
  clearTimeout(resizeTimer);
  resizeTimer = setTimeout(() => {
    screenThreshold.value = collapseThreshold(window.innerWidth);
    void nextTick(updateCollapsed);
  }, 100);
}

const hiddenItems = computed(() => tailStart.value === null
  ? []
  : props.items.slice(1, tailStart.value).map((crumb, i) => ({ crumb, index: i + 1 })));

const visibleTail = computed(() => {
  const start = tailStart.value;
  return start === null ? [] : props.items.slice(start).map((crumb, i) => ({ crumb, index: start + i }));
});

watch(collapsed, (value) => { if (!value) closeMenu(); });

function go(index: number) {
  if (index < 0 || index >= props.items.length - 1) return;
  emit("navigate", index);
}

let resizeTimer: ReturnType<typeof setTimeout> | undefined;
let resizeObserver: ResizeObserver | null = null;

// items 变化、字体布局变化后重新测量；不依赖固定层级阈值。
watch(
  () => [props.items, props.maxVisible, props.adaptive] as const,
  () => void nextTick(updateCollapsed),
  { deep: true, immediate: true },
);

onMounted(() => {
  window.addEventListener("resize", onResize);
  void nextTick(updateCollapsed);
  document.addEventListener("pointerdown", onDocumentPointerDown);
  document.addEventListener("keydown", onKeydown);
  if (typeof ResizeObserver !== "undefined" && rootRef.value) {
    resizeObserver = new ResizeObserver(() => void nextTick(updateCollapsed));
    resizeObserver.observe(rootRef.value);
  }
});
watch(measureRef, (measure, previous) => {
  if (previous) resizeObserver?.unobserve(previous);
  if (measure) resizeObserver?.observe(measure);
});
onUnmounted(() => {
  window.removeEventListener("resize", onResize);
  document.removeEventListener("pointerdown", onDocumentPointerDown);
  document.removeEventListener("keydown", onKeydown);
  resizeObserver?.disconnect();
  resizeObserver = null;
  clearTimeout(resizeTimer);
});
</script>

<template>
  <nav ref="rootRef" class="breadcrumb" :data-adaptive="adaptive || undefined">
    <div v-if="adaptive" ref="measureRef" class="breadcrumb__measure" aria-hidden="true">
      <span
        v-for="(item, index) in items"
        :key="`measure-${item.id}`"
        class="breadcrumb-item breadcrumb__measure-item"
        :class="{ active: index === items.length - 1 }"
      >
        <span class="breadcrumb-item-label">{{ item.name }}</span>
      </span>
    </div>
    <span v-if="adaptive" ref="ellipsisMeasureRef" class="breadcrumb__measure breadcrumb-ellipsis" aria-hidden="true">...</span>
    <template v-if="!collapsed">
      <span
        v-for="(item, index) in items"
        :key="item.id"
        class="breadcrumb-item"
        :class="{ active: index === items.length - 1 }"
        :title="item.name"
        @click="go(index)"
      >
        <span class="breadcrumb-item-label">{{ item.name }}</span>
      </span>
    </template>

    <template v-else>
      <span class="breadcrumb-item" :title="items[0].name" @click="go(0)">
        <span class="breadcrumb-item-label">{{ items[0].name }}</span>
      </span>

      <span
        class="breadcrumb-ellipsis-dropdown"
        :class="{ 'is-open': menuOpen }"
      >
        <span
          class="breadcrumb-ellipsis"
          role="button"
          tabindex="0"
          aria-haspopup="menu"
          :aria-expanded="menuOpen"
          @click.stop="toggleMenu"
          @keydown.enter.prevent="toggleMenu"
          @keydown.space.prevent="toggleMenu"
        >...</span>
        <div class="breadcrumb-dropdown">
          <div
            v-for="node in hiddenItems"
            :key="node.crumb.id"
            class="breadcrumb-dropdown-item"
            :title="node.crumb.name"
            @click="go(node.index); closeMenu()"
          >
            <span class="breadcrumb-dropdown-item-label">{{ node.crumb.name }}</span>
          </div>
        </div>
      </span>

      <span
        v-for="node in visibleTail"
        :key="node.crumb.id"
        class="breadcrumb-item"
        :class="{ active: node.index === items.length - 1 }"
        :title="node.crumb.name"
        @click="go(node.index)"
      >
        <span class="breadcrumb-item-label">{{ node.crumb.name }}</span>
      </span>
    </template>
  </nav>
</template>

<style scoped>
.breadcrumb {
  position: relative;
  display: flex;
  align-items: center;
  gap: 8px;
  color: var(--text-muted);
  font-size: 14px;
  flex: 1;
  min-width: 0;
  flex-wrap: nowrap;
  white-space: nowrap;
}

.breadcrumb__measure {
  position: absolute;
  left: 0;
  top: 0;
  display: flex;
  align-items: center;
  gap: 8px;
  width: max-content;
  visibility: hidden;
  pointer-events: none;
  white-space: nowrap;
}

.breadcrumb__measure-item {
  /* 与真实 item 一样受最大宽度约束，避免长标题被高估后过早折叠。 */
  flex: none;
}

.breadcrumb-item {
  display: inline-flex;
  align-items: center;
  min-width: 0;
  max-width: min(180px, 16vw);
  flex-shrink: 1;
  cursor: pointer;
  transition: color 0.2s;
  font-weight: 400;
}

.breadcrumb-item.active {
  max-width: min(320px, 28vw);
  color: var(--text);
  cursor: default;
}

.breadcrumb-item-label {
  display: inline-block;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  vertical-align: bottom;
}

.breadcrumb-item:hover:not(.active) {
  color: var(--brand);
}

.breadcrumb-item:not(:last-child)::after {
  content: "";
  display: inline-block;
  width: 8px;
  height: 8px;
  background-color: var(--text-muted);
  -webkit-mask: url("data:image/svg+xml,%3Csvg xmlns='http://www.w3.org/2000/svg' viewBox='0 0 1024 1024'%3E%3Cpath d='M766.976 586.24L335.317333 945.749333a61.013333 61.013333 0 0 1-65.365333 8.277334 62.250667 62.250667 0 0 1-35.285333-56.32V168.96c0-24.234667 13.866667-46.250667 35.626666-56.490667a61.013333 61.013333 0 0 1 65.621334 8.96l431.658666 369.536a62.464 62.464 0 0 1-0.597333 95.402667v-0.128z'/%3E%3C/svg%3E") center / contain no-repeat;
  mask: url("data:image/svg+xml,%3Csvg xmlns='http://www.w3.org/2000/svg' viewBox='0 0 1024 1024'%3E%3Cpath d='M766.976 586.24L335.317333 945.749333a61.013333 61.013333 0 0 1-65.365333 8.277334 62.250667 62.250667 0 0 1-35.285333-56.32V168.96c0-24.234667 13.866667-46.250667 35.626666-56.490667a61.013333 61.013333 0 0 1 65.621334 8.96l431.658666 369.536a62.464 62.464 0 0 1-0.597333 95.402667v-0.128z'/%3E%3C/svg%3E") center / contain no-repeat;
  margin-left: 8px;
  vertical-align: middle;
  flex-shrink: 0;
}

.breadcrumb-ellipsis-dropdown {
  flex-shrink: 0;
  position: relative;
  z-index: 6;
}

.breadcrumb-ellipsis {
  color: var(--text-muted);
  cursor: pointer;
  padding: 4px 8px;
  border-radius: 4px;
  transition: color 0.2s, background-color 0.2s;
  user-select: none;
}

.breadcrumb-ellipsis:hover {
  color: var(--brand);
  background-color: var(--surface-hover);
}

.breadcrumb-dropdown {
  position: absolute;
  top: 100%;
  left: 50%;
  transform: translateX(-50%) translateY(-5px);
  background: var(--surface);
  border: 1px solid var(--border);
  border-radius: var(--radius-sm);
  box-shadow: 0 10px 15px -3px rgba(0, 0, 0, 0.1), 0 4px 6px -2px rgba(0, 0, 0, 0.05);
  z-index: 10020;
  min-width: 120px;
  max-width: min(280px, 40vw);
  opacity: 0;
  visibility: hidden;
  transition: opacity 0.2s ease, transform 0.2s ease, visibility 0.2s;
  padding: 4px 0;
}

.breadcrumb-ellipsis-dropdown:hover .breadcrumb-dropdown,
.breadcrumb-ellipsis-dropdown.is-open .breadcrumb-dropdown {
  opacity: 1;
  visibility: visible;
  transform: translateX(-50%) translateY(0);
}

.breadcrumb-dropdown-item {
  display: block;
  max-width: min(240px, 28vw);
  padding: 8px 16px;
  cursor: pointer;
  transition: background-color 0.15s ease, color 0.15s ease;
  font-size: 14px;
  font-weight: 400;
  color: var(--text-regular);
  margin: 2px 4px;
  border-radius: var(--radius-xs);
  overflow: hidden;
}

.breadcrumb-dropdown-item:hover {
  background-color: var(--surface-hover);
  color: var(--brand);
}

.breadcrumb-dropdown-item-label {
  display: block;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

@media (max-width: 768px) {
  .breadcrumb {
    font-size: 13px;
  }
  .breadcrumb-item {
    max-width: min(160px, 38vw);
  }
  .breadcrumb-item.active {
    max-width: min(220px, 52vw);
  }
}
</style>
