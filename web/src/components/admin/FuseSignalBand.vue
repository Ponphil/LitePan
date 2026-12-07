<script setup lang="ts">
import { computed } from "vue";
import BandMidRows from "@/components/admin/band/BandMidRows.vue";
import SignalBand from "@/components/admin/band/SignalBand.vue";
import SvgIcon from "@/components/icons/SvgIcon.vue";

const props = withDefaults(
  defineProps<{
    mountTotal?: number;
    mountedCount?: number;
    errorCount?: number;
    readCacheUsage?: string;
    readCacheCapacity?: string;
    readCacheBlocks?: number;
    serviceEnabled?: boolean;
    cacheLimitText?: string;
    clearing?: boolean;
  }>(),
  {
    mountTotal: 0,
    mountedCount: 0,
    errorCount: 0,
    readCacheUsage: "—",
    readCacheCapacity: "",
    readCacheBlocks: 0,
    serviceEnabled: false,
    cacheLimitText: "—",
    clearing: false,
  },
);

const emit = defineEmits<{ "open-settings": []; "clear-read-cache": []; dismiss: [event?: MouseEvent] }>();

const mountRate = computed<number | null>(() => {
  if (!props.mountTotal) return null;
  return (props.mountedCount / props.mountTotal) * 100;
});

const barSegments = computed(() => [
  { key: "ok", label: "已挂载", value: props.mountedCount, tone: "success" as const },
  { key: "error", label: "异常", value: props.errorCount, tone: "warn" as const },
  { key: "rest", label: "未挂载", value: Math.max(0, props.mountTotal - props.mountedCount - props.errorCount), tone: "muted" as const },
]);

const cacheRows = computed(() => [
  {
    key: "usage",
    label: "读缓存占用",
    value: props.readCacheUsage,
    suffix: props.readCacheCapacity ? `/ ${props.readCacheCapacity}` : "",
  },
  { key: "blocks", label: "缓存块数", value: props.readCacheBlocks.toLocaleString() },
]);

const setupRows = computed(() => [
  { label: "挂载", value: props.serviceEnabled ? "已启用" : "已关闭" },
  { label: "读缓存上限", value: props.cacheLimitText },
]);
</script>

<template>
  <SignalBand
    heading="本地挂载"
    :ring-percent="mountRate"
    ring-label="挂载在线率"
    bar-label="挂载信号"
    total-unit="个挂载点"
    :bar-segments="barSegments"
    setup-title="挂载设置"
    :setup-rows="setupRows"
    @open-settings="emit('open-settings')"
    @dismiss="emit('dismiss', $event)"
  >
    <template #metrics>
      <BandMidRows :rows="cacheRows" />
    </template>
    <template #actions>
      <button
        type="button"
        class="band-action band-action--danger"
        :disabled="clearing"
        title="清空读缓存"
        aria-label="清空读缓存"
        @click="emit('clear-read-cache')"
      >
        <SvgIcon name="trash-can" :size="14" />
      </button>
    </template>
  </SignalBand>
</template>
