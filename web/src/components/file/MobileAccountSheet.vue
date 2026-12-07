<script setup lang="ts">
import { nextTick, onBeforeUnmount, ref, watch } from "vue";
import type { Account } from "@/api/types";
import DriverIcon from "@/components/driver/DriverIcon.vue";
import { lockPageScroll, unlockPageScroll } from "@/utils/scrollLock";

const props = defineProps<{
  open: boolean;
  accounts: Account[];
  modelValue: number | null;
}>();
const emit = defineEmits<{
  close: [];
  "update:modelValue": [number];
}>();

const sheetRef = ref<HTMLElement | null>(null);
const stripRef = ref<HTMLElement | null>(null);
let previousFocus: HTMLElement | null = null;
let locked = false;

function accountLabel(account: Account): string {
  return account.driver_card_name || account.driver_type || account.name || "网盘";
}

function close() {
  emit("close");
}

function onWindowBlur() {
  if (props.open) close();
}

function onPanelFocusOut(event: FocusEvent) {
  const next = event.relatedTarget;
  if (next instanceof Node && sheetRef.value?.contains(next)) return;
  close();
}

function select(id: number) {
  emit("update:modelValue", id);
  emit("close");
}

watch(
  () => props.open,
  async (open) => {
    if (open) {
      previousFocus = document.activeElement instanceof HTMLElement ? document.activeElement : null;
      window.addEventListener("blur", onWindowBlur);
      if (!locked) {
        lockPageScroll();
        locked = true;
      }
      await nextTick();
      const strip = stripRef.value;
      const active = strip?.querySelector<HTMLElement>(".mobile-account-sheet__account.active");
      if (strip && active) {
        const bounds = strip.getBoundingClientRect();
        const item = active.getBoundingClientRect();
        if (item.left < bounds.left || item.right > bounds.right) {
          strip.scrollTo({ left: strip.scrollLeft + item.left - bounds.left, behavior: "instant" });
        }
      }
      (active ?? sheetRef.value)?.focus({ preventScroll: true });
      return;
    }
    window.removeEventListener("blur", onWindowBlur);
    if (locked) {
      unlockPageScroll();
      locked = false;
    }
    previousFocus?.focus({ preventScroll: true });
    previousFocus = null;
  },
);

onBeforeUnmount(() => {
  window.removeEventListener("blur", onWindowBlur);
  if (locked) unlockPageScroll();
});
</script>

<template>
  <Teleport to="body">
    <Transition name="mobile-account-sheet">
      <div
        v-if="open"
        class="mobile-account-sheet"
        role="presentation"
        @pointerdown.self="close"
        @keydown.esc.stop.prevent="close"
      >
        <section
          ref="sheetRef"
          class="mobile-account-sheet__panel"
          role="dialog"
          aria-modal="true"
          aria-label="切换账号"
          tabindex="-1"
          @focusout="onPanelFocusOut"
        >
          <span class="mobile-account-sheet__grab" aria-hidden="true" />
          <header class="mobile-account-sheet__head">
            <strong>切换账号</strong>
            <small>{{ accounts.length }} 个账号</small>
            <button type="button" class="mobile-account-sheet__close" aria-label="关闭" @click="close">
              ×
            </button>
          </header>
          <div ref="stripRef" class="mobile-account-sheet__strip">
            <button
              v-for="account in accounts"
              :key="account.id"
              type="button"
              class="mobile-account-sheet__account"
              :class="{ active: account.id === modelValue }"
              @click="select(account.id)"
            >
              <DriverIcon
                :name="accountLabel(account)"
                :color="account.driver_card_color"
                :logo="account.driver_card_logo"
                :size="34"
              />
              <span>{{ account.name }}</span>
            </button>
          </div>
          <p class="mobile-account-sheet__hint">左右滑动查看更多</p>
        </section>
      </div>
    </Transition>
  </Teleport>
</template>

<style scoped>
.mobile-account-sheet {
  position: fixed;
  inset: 0;
  z-index: var(--z-modal);
  display: flex;
  align-items: flex-end;
  justify-content: center;
  background: rgba(15, 23, 42, 0.28);
}

.mobile-account-sheet__panel {
  width: min(100%, 560px);
  padding: 7px 14px calc(16px + env(safe-area-inset-bottom));
  border-radius: 16px 16px 0 0;
  background: var(--surface);
  box-shadow: 0 -12px 36px rgba(15, 23, 42, 0.2);
  outline: none;
}

.mobile-account-sheet__grab {
  display: block;
  width: 31px;
  height: 4px;
  margin: 0 auto 8px;
  border-radius: 999px;
  background: var(--border);
}

.mobile-account-sheet__head {
  display: flex;
  align-items: center;
  gap: 7px;
  padding: 0 1px 8px;
  font-size: 12px;
}

.mobile-account-sheet__head strong {
  font-weight: 700;
}

.mobile-account-sheet__head small {
  color: var(--text-muted);
  font-size: 9px;
  font-weight: 500;
}

.mobile-account-sheet__close {
  width: 26px;
  height: 26px;
  margin-left: auto;
  padding: 0;
  border: 0;
  border-radius: 6px;
  background: transparent;
  color: var(--text-muted);
  font-size: 16px;
  cursor: pointer;
}

.mobile-account-sheet__close:hover {
  background: var(--surface-sunken);
  color: var(--text);
}

.mobile-account-sheet__strip {
  display: flex;
  gap: 7px;
  overflow-x: auto;
  overflow-y: hidden;
  padding: 1px 1px 4px;
  scrollbar-width: none;
  scroll-snap-type: x proximity;
  overscroll-behavior-x: contain;
  touch-action: pan-x;
  -webkit-overflow-scrolling: touch;
}

.mobile-account-sheet__strip::-webkit-scrollbar {
  display: none;
}

.mobile-account-sheet__account {
  width: 76px;
  flex: 0 0 auto;
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 5px;
  padding: 6px 3px;
  border: 1px solid transparent;
  border-radius: 9px;
  background: transparent;
  color: var(--text-muted);
  cursor: pointer;
  scroll-snap-align: start;
}

.mobile-account-sheet__account span:last-child {
  width: 100%;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  text-align: center;
  font-size: 9px;
}

.mobile-account-sheet__account:hover {
  background: var(--surface-hover);
}

.mobile-account-sheet__account.active {
  border-color: color-mix(in srgb, var(--brand) 18%, transparent);
  background: var(--info-soft);
  color: var(--brand);
  font-weight: 650;
}

.mobile-account-sheet__hint {
  margin: 4px 0 0;
  text-align: center;
  color: var(--text-muted);
  font-size: 9px;
}

.mobile-account-sheet-enter-active,
.mobile-account-sheet-leave-active {
  transition: opacity 0.2s ease;
}

.mobile-account-sheet-enter-active .mobile-account-sheet__panel,
.mobile-account-sheet-leave-active .mobile-account-sheet__panel {
  transition: transform 0.26s cubic-bezier(0.2, 0.8, 0.2, 1);
}

.mobile-account-sheet-enter-from,
.mobile-account-sheet-leave-to {
  opacity: 0;
}

.mobile-account-sheet-enter-from .mobile-account-sheet__panel,
.mobile-account-sheet-leave-to .mobile-account-sheet__panel {
  transform: translateY(100%);
}
</style>
