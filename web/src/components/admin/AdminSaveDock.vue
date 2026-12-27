<script setup lang="ts">
withDefaults(
  defineProps<{
    visible: boolean;
    saving?: boolean;
    saveDisabled?: boolean;
    message?: string;
    saveLabel?: string;
    discardLabel?: string;
  }>(),
  {
    saving: false,
    saveDisabled: false,
    message: "有未保存的更改",
    saveLabel: "保存改动",
    discardLabel: "放弃更改",
  },
);

const emit = defineEmits<{ save: []; discard: [] }>();
</script>

<template>
  <Transition name="save-dock">
    <div v-if="visible" class="save-dock" role="region" :aria-label="message">
      <span class="save-dock__state">
        <span class="save-dock__dot" aria-hidden="true" />
        {{ message }}
      </span>
      <div class="save-dock__actions">
        <button type="button" class="save-dock__button" :disabled="saving" @click="emit('discard')">
          {{ discardLabel }}
        </button>
        <button
          type="button"
          class="save-dock__button save-dock__button--primary"
          :disabled="saving || saveDisabled"
          @click="emit('save')"
        >
          {{ saving ? "保存中…" : saveLabel }}
        </button>
      </div>
    </div>
  </Transition>
</template>

<style scoped>
.save-dock {
  position: fixed;
  left: calc(50% + var(--sidebar-width, 0px) / 2);
  bottom: 20px;
  z-index: 80;
  display: flex;
  align-items: center;
  gap: 22px;
  width: max-content;
  max-width: calc(100vw - var(--sidebar-width, 0px) - 48px);
  min-height: 54px;
  padding: 7px 10px 7px 18px;
  border: 1px solid var(--border);
  border-radius: var(--radius-md);
  background: color-mix(in srgb, var(--surface) 92%, transparent);
  box-shadow: var(--shadow-pop);
  backdrop-filter: blur(12px);
  -webkit-backdrop-filter: blur(12px);
  color: var(--text-muted);
  font-size: 12px;
  box-sizing: border-box;
  transform: translateX(-50%);
}

.save-dock__state {
  display: inline-flex;
  align-items: center;
  gap: 7px;
  white-space: nowrap;
}

.save-dock__dot {
  width: 6px;
  height: 6px;
  flex: none;
  border-radius: 50%;
  background: var(--warning);
}

.save-dock__actions {
  display: flex;
  align-items: center;
  gap: 2px;
  padding-left: 4px;
  border-left: 1px solid var(--border-soft);
}

.save-dock__button {
  min-height: 34px;
  padding: 0 8px;
  border: 0;
  border-radius: var(--radius-sm);
  background: transparent;
  color: var(--text-muted);
  font: inherit;
  font-weight: 600;
  white-space: nowrap;
  cursor: pointer;
  transition: var(--transition);
}

.save-dock__button:not(:disabled):hover {
  background: var(--surface-sunken);
  color: var(--text);
}

.save-dock__button--primary {
  color: var(--brand);
  font-weight: 650;
}

.save-dock__button--primary:not(:disabled):hover {
  color: var(--brand-strong);
}

.save-dock__button:disabled {
  opacity: 0.5;
  cursor: not-allowed;
}

.save-dock-enter-active,
.save-dock-leave-active {
  transition:
    opacity 0.16s ease,
    transform 0.16s ease;
}

.save-dock-enter-from,
.save-dock-leave-to {
  opacity: 0;
  transform: translate(-50%, 8px);
}

@media (max-width: 768px) {
  .save-dock {
    bottom: 12px;
    max-width: calc(100vw - 28px);
    gap: 14px;
    padding-left: 15px;
  }

  .save-dock__button {
    min-height: 40px;
  }
}

@media (prefers-reduced-motion: reduce) {
  .save-dock-enter-active,
  .save-dock-leave-active {
    transition: none;
  }
}
</style>
