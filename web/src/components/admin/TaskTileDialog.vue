<script setup lang="ts">
import AppModal from "@/components/base/AppModal.vue";
import ModalCloseButton from "@/components/base/ModalCloseButton.vue";

defineProps<{
  open: boolean;
  title: string;
  bannerTitle: string;
  bannerSub: string;
  minHeight?: number;
}>();

const emit = defineEmits<{ close: [] }>();
</script>

<template>
  <AppModal :open="open" bare @close="emit('close')">
    <div class="task-tile-shell" :style="{ '--task-tile-min-height': minHeight == null ? undefined : `${minHeight}px` }">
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
