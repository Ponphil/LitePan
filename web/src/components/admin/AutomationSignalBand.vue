<script setup lang="ts">
import { computed } from "vue";
import BandMidRows from "@/components/admin/band/BandMidRows.vue";
import SignalBand from "@/components/admin/band/SignalBand.vue";
import SvgIcon from "@/components/icons/SvgIcon.vue";
import type { AutomationSignalStats } from "@/components/admin/automationSignal";
import { formatTimeMinute } from "@/utils/format";

const props = defineProps<{ stats: AutomationSignalStats }>();
const emit = defineEmits<{ dismiss: [event?: MouseEvent]; "open-runs": [] }>();

const successRate = computed<number | null>(() => {
  const finished = props.stats.success + props.stats.partial + props.stats.failed;
  return finished > 0 ? (props.stats.success / finished) * 100 : null;
});

const barSegments = computed(() => [
  { key: "healthy", label: "正常启用", value: props.stats.healthy, tone: "success" as const },
  { key: "partial", label: "部分完成", value: props.stats.partial, tone: "warn" as const },
  { key: "failed", label: "上次失败", value: props.stats.failed, tone: "warn" as const },
  { key: "running", label: "执行中", value: props.stats.running, tone: "brand" as const },
  { key: "paused", label: "已停用", value: props.stats.paused, tone: "muted" as const },
]);

const metrics = computed(() => [
  {
    key: "next",
    label: "下次执行",
    value: props.stats.nextRunAt ? formatTimeMinute(props.stats.nextRunAt) : "—",
  },
  {
    key: "failed",
    label: "上次失败",
    value: props.stats.failed,
    tone: props.stats.failed > 0 ? ("warn" as const) : undefined,
  },
]);
</script>

<template>
  <SignalBand
    heading="AUTOMATION / FLOW"
    :ring-percent="successRate"
    ring-label="执行成功率"
    ring-caption="最近一轮"
    bar-label="规则信号"
    total-unit="条规则"
    :bar-segments="barSegments"
    setup-title="自动联动"
    :setup-rows="[]"
    :show-settings="false"
    @dismiss="emit('dismiss', $event)"
  >
    <template #metrics>
      <BandMidRows :rows="metrics" />
    </template>
    <template #actions>
      <button
        type="button"
        class="band-action"
        title="运行记录"
        aria-label="运行记录"
        @click="emit('open-runs')"
      >
        <SvgIcon name="clock-rotate-left" :size="14" />
      </button>
    </template>
  </SignalBand>
</template>
