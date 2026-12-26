<script setup lang="ts">
import { computed, toRef } from "vue";
import type { StrmSettings, StrmTask } from "@/api/strm";
import BandMidRows from "@/components/admin/band/BandMidRows.vue";
import SignalBand from "@/components/admin/band/SignalBand.vue";
import { isStrmTaskEnabled, isStrmTaskScanning, useStrmScanPlan } from "@/composables/useStrmScanPlan";
import { formatRunTimeText } from "@/utils/format";

const props = withDefaults(
  defineProps<{
    tasks: StrmTask[];
    settings?: StrmSettings | null;
    settingsLoading?: boolean;
  }>(),
  {
    settings: null,
    settingsLoading: false,
  },
);

const emit = defineEmits<{ "open-settings": []; dismiss: [event?: MouseEvent] }>();

const { scanSuccessRate, upcoming } = useStrmScanPlan(toRef(props, "tasks"));
const counts = computed(() => {
  const result = { enabled: 0, error: 0, scanning: 0, idle: 0 };
  for (const task of props.tasks) {
    if (isStrmTaskScanning(task)) result.scanning++;
    else if (task.status === "error" || ["error", "failed", "partial"].includes(task.last_scan_status || "")) result.error++;
    else if (isStrmTaskEnabled(task)) result.enabled++;
    else result.idle++;
  }
  return result;
});

const barSegments = computed(() => [
  { key: "enabled", label: "正常启用", value: counts.value.enabled, tone: "success" as const },
  { key: "error", label: "异常", value: counts.value.error, tone: "warn" as const },
  { key: "scanning", label: "扫描中", value: counts.value.scanning, tone: "brand" as const },
  { key: "idle", label: "未启用", value: counts.value.idle, tone: "muted" as const },
]);

const clockFormat = new Intl.DateTimeFormat("zh-CN", { hour: "2-digit", minute: "2-digit", hourCycle: "h23" });
const metrics = computed(() => {
  const next = upcoming.value[0];
  const plans = upcoming.value.map(({ at, name, mode }) => [formatRunTimeText(at), name, mode].filter(Boolean).join(" · "));
  return [
    {
      key: "next",
      label: "下次运行",
      value: next ? clockFormat.format(next.at) : "—",
      title: plans.join("\n") || "暂无自动运行计划",
    },
    { key: "error", label: "异常", value: counts.value.error, tone: "warn" as const },
  ];
});

function formatInterval(minutes?: number): string {
  const value = Number(minutes ?? 0);
  if (!value) return "—";
  if (value % 60 === 0) return `${value / 60} 小时`;
  if (value < 60) return `${value} 分钟`;
  return `${Math.floor(value / 60)} 小时 ${value % 60} 分钟`;
}

const setupRows = computed(() => {
  const settings = props.settings;
  const placeholder = props.settingsLoading && !settings ? "读取中…" : "—";
  return [
    {
      label: "扫描间隔",
      value: settings ? formatInterval(settings.default_scan_interval) : placeholder,
    },
    {
      label: "并发任务",
      value: settings ? `${Number(settings.task_concurrency || 0)} 个` : placeholder,
    },
  ];
});
</script>

<template>
  <SignalBand
    heading="STRM / SCAN"
    :ring-percent="scanSuccessRate"
    ring-label="扫描成功率"
    ring-caption="最近一轮"
    :bar-segments="barSegments"
    setup-title="STRM 设置"
    :setup-rows="setupRows"
    @open-settings="emit('open-settings')"
    @dismiss="emit('dismiss', $event)"
  >
    <template #metrics>
      <BandMidRows :rows="metrics" />
    </template>
  </SignalBand>
</template>
