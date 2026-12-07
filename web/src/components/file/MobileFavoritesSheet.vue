<script setup lang="ts">
import { nextTick, onBeforeUnmount, ref, watch } from "vue";
import { useModalDismiss } from "@/composables/useModalDismiss";

const props = defineProps<{ open: boolean; nestedOpen?: boolean }>();
const emit = defineEmits<{ close: [] }>();

const sheetRef = ref<HTMLElement | null>(null);
let previousFocus: HTMLElement | null = null;

function close() {
  emit("close");
}

useModalDismiss(() => props.open, close);

function handleTab(event: KeyboardEvent) {
  const panel = sheetRef.value;
  if (!panel) return;
  const controls = Array.from(panel.querySelectorAll<HTMLElement>("button, a[href], input, select, textarea, [tabindex]"))
    .filter((element) => element.tabIndex >= 0 && !element.matches(":disabled") && element.getClientRects().length > 0);
  const first = controls[0];
  const last = controls.at(-1);
  const current = document.activeElement;
  if (event.shiftKey ? current === first || current === panel : current === last) {
    event.preventDefault();
    (event.shiftKey ? last : first)?.focus();
  }
}

function onWindowBlur() {
  if (props.open) close();
}

watch(
  () => props.open,
  async (open) => {
    if (open) {
      previousFocus = document.activeElement instanceof HTMLElement ? document.activeElement : null;
      window.addEventListener("blur", onWindowBlur);
      await nextTick();
      sheetRef.value?.focus({ preventScroll: true });
      return;
    }

    window.removeEventListener("blur", onWindowBlur);
    previousFocus?.focus({ preventScroll: true });
    previousFocus = null;
  },
);

watch(
  () => props.nestedOpen,
  async (nestedOpen) => {
    if (nestedOpen || !props.open) return;
    await nextTick();
    sheetRef.value?.focus({ preventScroll: true });
  },
);

onBeforeUnmount(() => window.removeEventListener("blur", onWindowBlur));
</script>

<template>
  <Teleport to="body">
    <Transition name="mobile-favorites">
      <div
        v-if="open"
        class="mobile-favorites"
        role="presentation"
        @pointerdown.self="close"
      >
        <section
          ref="sheetRef"
          class="mobile-favorites__panel"
          role="dialog"
          aria-modal="true"
          aria-label="收藏夹"
          tabindex="-1"
          :inert="nestedOpen"
          @keydown.tab="handleTab"
        >
          <span class="mobile-favorites__grab" aria-hidden="true" />
          <div class="mobile-favorites__content">
            <slot />
          </div>
          <footer class="mobile-favorites__foot">
            <button type="button" class="mobile-favorites__collapse" @click="close">
              <span aria-hidden="true">⌃</span>
              <span>收起</span>
            </button>
          </footer>
        </section>
      </div>
    </Transition>
  </Teleport>
</template>

<style scoped>
.mobile-favorites {
  position: fixed;
  inset: 0;
  z-index: var(--z-modal);
  display: flex;
  align-items: flex-start;
  justify-content: center;
  background: rgba(15, 23, 42, 0.28);
}

.mobile-favorites__panel {
  width: min(100%, 560px);
  height: 70vh;
  max-height: 70vh;
  height: 70dvh;
  max-height: 70dvh;
  display: flex;
  flex-direction: column;
  overflow: hidden;
  border-radius: 0 0 18px 18px;
  background: var(--surface);
  box-shadow: 0 14px 40px rgba(15, 23, 42, 0.22);
  outline: none;
}

.mobile-favorites__grab {
  display: block;
  flex: none;
  width: 31px;
  height: 4px;
  margin: 8px auto 3px;
  border-radius: 999px;
  background: var(--border);
}

.mobile-favorites__content {
  flex: 1;
  min-height: 0;
  overflow-y: auto;
  overscroll-behavior: contain;
}

.mobile-favorites__content :deep(.favorites-sidebar) {
  min-height: 100%;
  border-right: 0;
}

.mobile-favorites__foot {
  flex: none;
  display: flex;
  justify-content: center;
  padding: 7px 14px calc(10px + env(safe-area-inset-bottom));
  border-top: 1px solid var(--border-soft);
  background: var(--surface);
}

.mobile-favorites__collapse {
  height: 32px;
  padding: 0 18px;
  display: inline-flex;
  align-items: center;
  gap: 5px;
  border: 1px solid var(--border);
  border-radius: 999px;
  background: var(--surface);
  color: var(--text-muted);
  font-size: 11px;
  font-weight: 600;
  cursor: pointer;
}

.mobile-favorites__collapse:hover {
  border-color: color-mix(in srgb, var(--brand) 24%, var(--border));
  background: var(--surface-hover);
  color: var(--brand);
}

.mobile-favorites-enter-active,
.mobile-favorites-leave-active {
  transition: opacity 0.2s ease;
}

.mobile-favorites-enter-active .mobile-favorites__panel,
.mobile-favorites-leave-active .mobile-favorites__panel {
  transition: transform 0.26s cubic-bezier(0.2, 0.8, 0.2, 1);
}

.mobile-favorites-enter-from,
.mobile-favorites-leave-to {
  opacity: 0;
}

.mobile-favorites-enter-from .mobile-favorites__panel,
.mobile-favorites-leave-to .mobile-favorites__panel {
  transform: translateY(-100%);
}
</style>
