<script setup lang="ts">
import { computed, nextTick, ref, useId, watch } from "vue";
import "@/styles/settings-panel.css";
import SvgIcon from "@/components/icons/SvgIcon.vue";

// title 可留空：留空时不渲染标题条，只显示正文（分享设置里那种"一句话提示"就不带标题）
const props = withDefaults(defineProps<{
  title?: string;
  icon?: string;
  variant?: "default" | "panel";
  trigger?: "hover" | "click";
}>(), { title: "", variant: "default", trigger: "hover" });

const visible = ref(false);
const anchor = ref<HTMLElement | null>(null);
const popover = ref<HTMLElement | null>(null);
const popoverStyle = ref<Record<string, string>>({});
const popoverId = useId();
const clickOpen = computed(() => props.trigger === "click" && visible.value);
// right=贴在图标右侧；under=右侧放不下时压到图标下方（此时不画箭头）
const placement = ref<"right" | "under">("right");

const GAP = 12;
const EDGE = 12;

function clamp(value: number, min: number, max: number) {
  return Math.min(Math.max(value, min), max);
}

async function show() {
  visible.value = true;
  await nextTick();
  updatePosition();
}

function hide() {
  visible.value = false;
}

function onEscape(event: KeyboardEvent) {
  if (event.key !== "Escape" || !clickOpen.value) return;
  event.preventDefault();
  event.stopPropagation();
  hide();
}

function onOutsideClick(event: MouseEvent) {
  const target = event.target;
  if (target instanceof Node && !anchor.value?.contains(target) && !popover.value?.contains(target)) hide();
}

watch(clickOpen, (open, _, onCleanup) => {
  if (!open) return;
  document.addEventListener("click", onOutsideClick, true);
  document.addEventListener("keydown", onEscape, true);
  window.addEventListener("scroll", updatePosition, true);
  window.addEventListener("resize", updatePosition);
  onCleanup(() => {
    document.removeEventListener("click", onOutsideClick, true);
    document.removeEventListener("keydown", onEscape, true);
    window.removeEventListener("scroll", updatePosition, true);
    window.removeEventListener("resize", updatePosition);
  });
});

/**
 * 提示框是 teleport 到 body 的，不设限就会跑出所在弹窗；这里按「最近的弹窗」为界
 * （没有弹窗时按视口），优先显示在图标右侧，放不下再压到下方并夹进边界内。
 */
function updatePosition() {
  const el = anchor.value;
  const pop = popover.value;
  if (!el) return;
  const rect = el.getBoundingClientRect();
  const host = el.closest(".modal");
  const hostRect = host instanceof HTMLElement ? host.getBoundingClientRect() : null;
  const leftBound = Math.max(0, hostRect?.left ?? 0) + EDGE;
  const rightBound = Math.min(window.innerWidth, hostRect?.right ?? window.innerWidth) - EDGE;
  const topBound = Math.max(0, hostRect?.top ?? 0) + EDGE;
  const bottomBound = Math.min(window.innerHeight, hostRect?.bottom ?? window.innerHeight) - EDGE;
  const availableWidth = Math.max(0, rightBound - leftBound);
  const availableHeight = Math.max(0, bottomBound - topBound);
  const clickSize = props.trigger === "click"
    ? { maxWidth: `min(${availableWidth}px, var(--settings-help-max-width))`, maxHeight: `${availableHeight}px` }
    : { maxWidth: "", maxHeight: "" };
  if (pop) Object.assign(pop.style, clickSize);
  const width = pop?.offsetWidth ?? 0;
  const height = pop?.offsetHeight ?? 0;

  if (rect.right + GAP + width <= rightBound) {
    placement.value = "right";
    popoverStyle.value = {
      top: `${clamp(rect.top + rect.height / 2 - height / 2, topBound, Math.max(topBound, bottomBound - height))}px`,
      left: `${rect.right + GAP}px`,
      transform: "none",
      ...clickSize,
    };
    return;
  }

  placement.value = "under";
  const left = clamp(rect.left, leftBound, Math.max(leftBound, rightBound - width));
  const below = rect.bottom + GAP;
  const top = below + height <= bottomBound ? below : Math.max(topBound, rect.top - GAP - height);
  popoverStyle.value = {
    top: `${top}px`,
    left: `${left}px`,
    transform: "none",
    ...clickSize,
    maxWidth: clickSize.maxWidth || `${Math.max(200, availableWidth)}px`,
  };
}
</script>

<template>
  <span
    ref="anchor"
    class="settings-help"
    @mouseenter="trigger === 'hover' && show()"
    @mouseleave="trigger === 'hover' && hide()"
  >
    <button
      v-if="trigger === 'click'"
      type="button"
      class="settings-help__trigger"
      :aria-label="title || '查看说明'"
      :aria-expanded="visible"
      :aria-controls="popoverId"
      :aria-describedby="visible ? popoverId : undefined"
      @click="visible ? hide() : show()"
    >
      <SvgIcon :name="icon || 'circle-info'" size="1em" class="settings-help__info-icon" />
    </button>
    <SvgIcon v-else :name="icon || 'question-circle'" size="1em" class="settings-help__icon" />
    <Teleport to="body">
      <div
        v-show="visible"
        :id="popoverId"
        ref="popover"
        class="settings-help__popover settings-help__popover--portal"
        :class="{
          'settings-help__popover--panel': variant === 'panel',
          'settings-help__popover--under': placement === 'under',
          'settings-help__popover--click': trigger === 'click',
        }"
        :style="popoverStyle"
        :role="trigger === 'hover' ? 'tooltip' : undefined"
      >
        <div v-if="title" class="settings-help__title">{{ title }}</div>
        <div class="settings-help__body">
          <slot />
        </div>
      </div>
    </Teleport>
  </span>
</template>
