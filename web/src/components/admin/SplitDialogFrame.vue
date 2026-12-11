<script setup lang="ts">
import { computed } from "vue";
import ModalCloseButton from "@/components/base/ModalCloseButton.vue";

const props = withDefaults(
  defineProps<{
    width?: string;
    sideWidth?: string;
    height?: string;
    minHeight?: string;
    maxHeight?: string;
    scrollInsideOnMobile?: boolean;
  }>(),
  {
    width: "920px",
    sideWidth: "240px",
    height: "auto",
    minHeight: "540px",
    maxHeight: "min(86vh, 760px)",
  },
);
const emit = defineEmits<{ close: [] }>();

const frameStyle = computed<Record<string, string>>(() => ({
  "--split-dialog-width": props.width,
  "--split-dialog-side-width": props.sideWidth,
  "--split-dialog-height": props.height,
  "--split-dialog-min-height": props.minHeight,
  "--split-dialog-max-height": props.maxHeight,
}));
</script>

<template>
  <div
    class="split-dialog-frame"
    :class="{ 'split-dialog-frame--scroll-inside': scrollInsideOnMobile }"
    :style="frameStyle"
  >
    <ModalCloseButton class="split-dialog-frame__close" @click="emit('close')" />
    <slot name="side" />
    <slot />
  </div>
</template>

<style scoped>
.split-dialog-frame {
  position: relative;
  display: grid;
  grid-template-columns: var(--split-dialog-side-width) minmax(0, 1fr);
  width: min(92vw, var(--split-dialog-width));
  height: var(--split-dialog-height);
  min-height: var(--split-dialog-min-height);
  max-height: var(--split-dialog-max-height);
  overflow: hidden;
  background: var(--surface);
  border-radius: var(--radius-md);
}

.split-dialog-frame__close {
  position: absolute;
  top: 16px;
  right: 16px;
  z-index: 4;
}

@media (max-width: 768px) {
  .split-dialog-frame {
    grid-template-columns: 1fr;
    grid-template-rows: auto auto;
    width: min(94vw, 560px);
    height: auto;
    min-height: 0;
    max-height: min(90vh, 760px);
    overflow-y: auto;
  }

  .split-dialog-frame--scroll-inside {
    grid-template-rows: auto minmax(0, 1fr);
    height: min(88vh, 100vh - 48px, 760px);
    height: min(88dvh, 100dvh - 48px, 760px);
    overflow: hidden;
  }

  .split-dialog-frame__close {
    top: 12px;
    right: 12px;
  }

  .split-dialog-frame :deep(.modal-close) {
    color: rgba(255, 255, 255, 0.82);
  }

  .split-dialog-frame :deep(.modal-close:hover) {
    background: rgba(255, 255, 255, 0.12);
    color: #fff;
  }
}
</style>
