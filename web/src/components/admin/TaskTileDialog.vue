<script setup lang="ts">
import { computed } from "vue";
import AppModal from "@/components/base/AppModal.vue";
import ModalCloseButton from "@/components/base/ModalCloseButton.vue";

type TaskTileFact = { label: string; value: string };

const props = withDefaults(
  defineProps<{
    open: boolean;
    title: string;
    bannerTitle?: string;
    bannerSub: string;
    description?: string;
    facts?: TaskTileFact[];
    mark?: string;
    minHeight?: number;
  }>(),
  {
    bannerTitle: "",
    description: "",
    facts: () => [],
    mark: "",
  },
);

const railTitleLines = computed(() => {
  const raw = props.title.trim();
  if (!raw) return [];
  const space = raw.search(/\s/);
  if (space > 0) return [raw.slice(0, space), raw.slice(space + 1).trim()];
  return raw.length > 4 ? [raw.slice(0, 2), raw.slice(2)] : [raw];
});

const emit = defineEmits<{ close: [] }>();
</script>

<template>
  <AppModal :open="open" bare @close="emit('close')">
    <div class="task-tile-shell" :style="{ '--task-tile-min-height': minHeight == null ? undefined : `${minHeight}px` }">
      <aside class="task-tile-rail">
        <p class="task-tile-rail__kicker">{{ bannerSub }}</p>
        <span class="task-tile-rail__mark" aria-hidden="true">{{ mark || bannerTitle }}</span>
        <h2 class="task-tile-rail__title">
          <span v-for="line in railTitleLines" :key="line">{{ line }}</span>
        </h2>
        <p v-if="description" class="task-tile-rail__lead">{{ description }}</p>
        <dl v-if="facts.length" class="task-tile-rail__facts">
          <div v-for="fact in facts" :key="fact.label">
            <dt>{{ fact.label }}</dt>
            <dd :title="fact.value">{{ fact.value }}</dd>
          </div>
        </dl>
        <p class="task-tile-rail__foot">{{ bannerSub }} · TASK SETUP</p>
      </aside>
      <div class="task-tile-main">
        <header class="task-tile-head">
          <div class="task-tile-head__copy">
            <p class="task-tile-head__eyebrow">{{ bannerSub }} / SETTINGS</p>
            <h3>
              <span class="task-tile-head__rail-title">任务设置</span>
              <span class="task-tile-head__flat-title">{{ title }}</span>
            </h3>
            <p v-if="description" class="task-tile-head__lead">{{ description }}</p>
          </div>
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
