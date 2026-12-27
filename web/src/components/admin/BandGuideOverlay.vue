<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, ref, watch } from "vue";

const props = withDefaults(
  defineProps<{
    open: boolean;
    targets: HTMLElement[] | null;
    saving?: boolean;
    showSettings?: boolean;
    panelHidden?: boolean;
  }>(),
  { saving: false, showSettings: true, panelHidden: false },
);

const emit = defineEmits<{ acknowledge: [] }>();

const targetRect = ref<DOMRect | null>(null);
const entered = ref(false);
const confirmRef = ref<HTMLButtonElement | null>(null);
const cardRef = ref<HTMLElement | null>(null);
const bubbleStyle = ref<Record<string, string>>({ visibility: "hidden" });
const bubblePlacement = ref<"above" | "below">("below");
let firstFrame = 0;
let secondFrame = 0;
let previousOverflow = "";

const copy = computed(() => {
  if (props.panelHidden) {
    if (props.showSettings) {
      return {
        title: "信息面板已收起，入口在这里。",
        text: "点这个菜单可以重新打开信息面板，也可以进入设置。\n展开后，右上角可点 HIDE 收起、点齿轮打开设置。",
      };
    }
    return {
      title: "信息面板已收起，入口在这里。",
      text: "点这个菜单可以重新打开信息面板。\n展开后，右上角可点 HIDE 收起。",
    };
  }
  if (props.showSettings) {
    return {
      title: "信息面板的开关在这里。",
      text: "点 HIDE 收起面板，点齿轮打开设置。\n收起后可从标题右侧的 ☰ 重新打开。",
    };
  }
  return {
    title: "信息面板的开关在这里。",
    text: "点 HIDE 收起面板。\n需要时从标题右侧的 ☰ 重新打开。",
  };
});

const spotlightStyle = computed<Record<string, string>>(() => {
  const rect = targetRect.value;
  if (!rect) return { display: "none", left: "0px", top: "0px", width: "0px", height: "0px" };
  if (!entered.value) {
    return {
      display: "block",
      left: `${rect.left + rect.width / 2}px`,
      top: `${rect.top + rect.height / 2}px`,
      width: "0px",
      height: "0px",
    };
  }
  const pad = 7;
  return {
    display: "block",
    left: `${rect.left - pad}px`,
    top: `${rect.top - pad}px`,
    width: `${rect.width + pad * 2}px`,
    height: `${rect.height + pad * 2}px`,
  };
});

function measure() {
  const rects = (props.targets ?? [])
    .map((element) => element.getBoundingClientRect())
    .filter((rect) => rect.width > 0 || rect.height > 0);
  if (!rects.length) {
    targetRect.value = null;
    return;
  }
  const left = Math.min(...rects.map((rect) => rect.left));
  const top = Math.min(...rects.map((rect) => rect.top));
  const right = Math.max(...rects.map((rect) => rect.right));
  const bottom = Math.max(...rects.map((rect) => rect.bottom));
  targetRect.value = new DOMRect(left, top, right - left, bottom - top);
  positionBubble();
}

function positionBubble() {
  const rect = targetRect.value;
  const card = cardRef.value;
  if (!rect || !card) return;
  const width = card.offsetWidth;
  const height = card.offsetHeight;
  if (!width || !height) return;
  const gap = 14;
  const margin = 12;
  const above = rect.bottom + gap + height > window.innerHeight - margin && rect.top - gap - height >= margin;
  const preferredTop = above ? rect.top - gap - height : rect.bottom + gap;
  const top = Math.min(Math.max(margin, preferredTop), Math.max(margin, window.innerHeight - height - margin));
  const left = Math.min(Math.max(margin, rect.right - width), Math.max(margin, window.innerWidth - width - margin));
  const arrowLeft = Math.min(Math.max(18, rect.left + rect.width / 2 - left), Math.max(18, width - 18));
  bubblePlacement.value = above ? "above" : "below";
  bubbleStyle.value = {
    left: `${left}px`,
    top: `${top}px`,
    "--guide-arrow-left": `${arrowLeft}px`,
    visibility: "visible",
  };
}

function onKeydown(event: KeyboardEvent) {
  if (event.key === "Escape") {
    event.preventDefault();
    event.stopPropagation();
    return;
  }
  if (event.key === "Tab") {
    event.preventDefault();
    confirmRef.value?.focus({ preventScroll: true });
  }
}

function cleanup() {
  if (firstFrame) cancelAnimationFrame(firstFrame);
  if (secondFrame) cancelAnimationFrame(secondFrame);
  firstFrame = 0;
  secondFrame = 0;
  window.removeEventListener("resize", measure);
  window.removeEventListener("scroll", measure, true);
  window.removeEventListener("keydown", onKeydown);
  document.documentElement.style.overflow = previousOverflow;
  previousOverflow = "";
}

watch(
  () => [props.open, props.targets] as const,
  async ([open]) => {
    cleanup();
    entered.value = false;
    bubbleStyle.value = { visibility: "hidden" };
    bubblePlacement.value = "below";
    if (!open) {
      targetRect.value = null;
      return;
    }

    previousOverflow = document.documentElement.style.overflow;
    document.documentElement.style.overflow = "hidden";
    window.addEventListener("resize", measure);
    window.addEventListener("scroll", measure, true);
    window.addEventListener("keydown", onKeydown);

    await nextTick();
    measure();
    firstFrame = requestAnimationFrame(() => {
      firstFrame = 0;
      secondFrame = requestAnimationFrame(() => {
        secondFrame = 0;
        if (!props.open) return;
        measure();
        if (!targetRect.value) return;
        entered.value = true;
        confirmRef.value?.focus({ preventScroll: true });
      });
    });
  },
  { immediate: true },
);

onBeforeUnmount(cleanup);
</script>

<template>
  <Teleport to="body">
    <Transition name="band-guide">
      <div
        v-if="open"
        class="band-guide"
        role="dialog"
        aria-modal="true"
        aria-labelledby="band-guide-title"
        aria-describedby="band-guide-desc"
      >
        <div
          class="band-guide__spotlight"
          :class="{ 'is-ready': entered }"
          :style="spotlightStyle"
          aria-hidden="true"
        />

        <section
          ref="cardRef"
          class="band-guide__card"
          :class="{ 'band-guide__card--above': bubblePlacement === 'above' }"
          :style="bubbleStyle"
        >
          <span class="band-guide__arrow" aria-hidden="true" />
          <p class="band-guide__kicker">信息面板 · 小提示</p>
          <h2 id="band-guide-title">{{ copy.title }}</h2>
          <p id="band-guide-desc" class="band-guide__text">{{ copy.text }}</p>
          <div class="band-guide__foot">
            <small>只提示一次，之后不会自动出现</small>
            <button
              ref="confirmRef"
              type="button"
              class="band-guide__confirm"
              :disabled="saving"
              @click="emit('acknowledge')"
            >
              {{ saving ? "正在记住…" : "我知道了" }}
            </button>
          </div>
        </section>
      </div>
    </Transition>
  </Teleport>
</template>

<style scoped>
.band-guide {
  position: fixed;
  inset: 0;
  z-index: 10080;
}

.band-guide__spotlight {
  position: fixed;
  z-index: 1;
  border-radius: 999px;
  background: transparent;
  box-shadow:
    0 0 0 200vmax rgb(7 13 26 / 68%),
    0 0 0 1px rgb(255 255 255 / 86%),
    0 0 0 6px color-mix(in srgb, var(--brand) 32%, transparent),
    0 0 44px color-mix(in srgb, var(--brand) 62%, transparent);
  pointer-events: none;
  transition:
    left .58s cubic-bezier(.16, 1, .3, 1),
    top .58s cubic-bezier(.16, 1, .3, 1),
    width .58s cubic-bezier(.16, 1, .3, 1),
    height .58s cubic-bezier(.16, 1, .3, 1),
    border-radius .45s ease;
}

.band-guide__spotlight.is-ready {
  border-radius: 13px;
}

.band-guide__spotlight::before {
  position: absolute;
  inset: -6px;
  border: 1.5px solid color-mix(in srgb, var(--brand) 58%, white);
  border-radius: inherit;
  content: "";
  opacity: 0;
  animation: band-guide-pulse 1.9s ease-out .35s infinite;
  pointer-events: none;
}

.band-guide__card {
  position: fixed;
  z-index: 2;
  width: min(380px, calc(100vw - 24px));
  padding: 17px 20px 15px;
  border: 1px solid var(--border);
  border-radius: 16px;
  background: var(--surface);
  box-shadow: 0 20px 56px rgb(3 10 22 / 36%), 0 0 0 1px rgb(255 255 255 / 22%);
  color: var(--text);
}

.band-guide__arrow {
  position: absolute;
  top: -7px;
  left: var(--guide-arrow-left, 50%);
  width: 13px;
  height: 13px;
  border-top: 1px solid var(--border);
  border-left: 1px solid var(--border);
  background: var(--surface);
  pointer-events: none;
  transform: translateX(-50%) rotate(45deg);
}

.band-guide__card--above .band-guide__arrow {
  top: auto;
  bottom: -7px;
  border-top: 0;
  border-left: 0;
  border-right: 1px solid var(--border);
  border-bottom: 1px solid var(--border);
}

.band-guide__kicker {
  margin: 0 0 7px;
  color: var(--brand);
  font: 600 10px/1.4 var(--font-mono, ui-monospace, monospace);
  letter-spacing: .13em;
  text-transform: uppercase;
}

.band-guide__card h2 {
  margin: 0 0 7px;
  color: var(--text);
  font-size: 20px;
  font-weight: 650;
  letter-spacing: -.03em;
  line-height: 1.22;
}

.band-guide__text {
  margin: 0;
  color: var(--text-muted);
  font-size: 12.5px;
  line-height: 1.65;
  white-space: pre-line;
}

.band-guide__foot {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 14px;
  margin-top: 14px;
  padding-top: 12px;
  border-top: 1px solid var(--border-soft);
}

.band-guide__foot small {
  color: var(--text-muted);
  font-size: 10.5px;
  line-height: 1.5;
}

.band-guide__confirm {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  flex: none;
  min-height: 34px;
  padding: 0 16px;
  border: 0;
  border-radius: 9px;
  background: linear-gradient(90deg, var(--brand), #177dde);
  color: #fff;
  font: inherit;
  font-size: 12.5px;
  font-weight: 650;
  box-shadow: 0 6px 17px rgb(37 78 171 / 20%);
}

.band-guide__confirm:hover:not(:disabled) {
  background: linear-gradient(90deg, #315ac9, #0f73d2);
}

.band-guide__confirm:disabled {
  opacity: .6;
  cursor: default;
}

.band-guide__confirm:focus-visible {
  outline: 2px solid var(--brand);
  outline-offset: 3px;
}

.band-guide-enter-active,
.band-guide-leave-active {
  transition: opacity .22s ease;
}

.band-guide-enter-from,
.band-guide-leave-to {
  opacity: 0;
}

@keyframes band-guide-pulse {
  0% {
    opacity: .75;
    transform: scale(.94);
  }
  70% {
    opacity: 0;
    transform: scale(1.16);
  }
  100% {
    opacity: 0;
    transform: scale(1.16);
  }
}

@media (prefers-reduced-motion: reduce) {
  .band-guide__spotlight {
    transition: none;
  }

  .band-guide__spotlight::before {
    animation: none;
  }
}
</style>
