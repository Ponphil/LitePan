<script setup lang="ts">
import AppModal from "@/components/base/AppModal.vue";
import ModalCloseButton from "@/components/base/ModalCloseButton.vue";

const props = withDefaults(
  defineProps<{
    open: boolean;
    title: string;
    bannerTitle?: string;
    bannerSub?: string;
    width?: number;
    bannerWidth?: number;
    minHeight?: number;
  }>(),
  {
    bannerTitle: "STRM任务",
    bannerSub: "MEDIA SYNC",
    width: 720,
    bannerWidth: 130,
    minHeight: 420,
  },
);

const emit = defineEmits<{ close: [] }>();

function shellStyle() {
  return {
    width: `${props.width}px`,
    gridTemplateColumns: `${props.bannerWidth}px minmax(0, 1fr)`,
    minHeight: `${props.minHeight}px`,
  };
}
</script>

<template>
  <AppModal :open="open" bare @close="emit('close')">
    <div class="task-tile-shell" :style="shellStyle()">
      <aside class="task-tile-banner">
        <span class="task-tile-banner__vertical">{{ bannerTitle }}</span>
        <span class="task-tile-banner__sub">{{ bannerSub }}</span>
      </aside>
      <div class="task-tile-main">
        <header class="task-tile-head">
          <h3>{{ title }}</h3>
          <ModalCloseButton @click="emit('close')" />
        </header>
        <div class="task-tile-body">
          <slot />
        </div>
        <footer v-if="$slots.footer" class="task-tile-footer">
          <slot name="footer" />
        </footer>
      </div>
    </div>
  </AppModal>
</template>
