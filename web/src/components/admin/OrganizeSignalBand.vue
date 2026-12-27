<script setup lang="ts">
import { computed, onMounted, reactive } from "vue";
import { fetchMediaOrganizeSettings } from "@/api/mediaOrganize";
import BandMidRows from "@/components/admin/band/BandMidRows.vue";
import SignalBand from "@/components/admin/band/SignalBand.vue";
import SvgIcon from "@/components/icons/SvgIcon.vue";

// 整理页仪表带：统计与产出由 MediaOrganizePanel 上报，设置摘要自行拉取。
const props = withDefaults(
  defineProps<{
    taskTotal?: number;
    taskRunning?: number;
    taskError?: number;
    organizedCount?: number;
    skippedCount?: number;
    lastRunAt?: string;
    refreshPending?: boolean;
    successRate?: number | null;
  }>(),
  {
    taskTotal: 0,
    taskRunning: 0,
    taskError: 0,
    organizedCount: 0,
    skippedCount: 0,
    lastRunAt: "",
    refreshPending: false,
    successRate: null,
  },
);

const emit = defineEmits<{ refresh: []; "open-settings": []; dismiss: [event?: MouseEvent] }>();

const limits = reactive({ language: "", maxWorks: "" });

const barSegments = computed(() => [
  { key: "ok", label: "执行中", value: props.taskRunning, tone: "brand" as const },
  { key: "error", label: "异常", value: props.taskError, tone: "warn" as const },
  { key: "rest", label: "空闲", value: Math.max(0, props.taskTotal - props.taskRunning - props.taskError), tone: "muted" as const },
]);

const outputRows = computed(() => [
  {
    key: "result",
    label: "已整理 / 跳过",
    value: `${formatCount(props.organizedCount)} / ${formatCount(props.skippedCount)}`,
    title: "各任务最近一次运行结果合计",
  },
  { key: "lastRun", label: "最近完成", value: props.lastRunAt || "尚未执行" },
]);

const settingRows = computed(() => [
  { label: "命名语言", value: limits.language },
  { label: "每轮上限", value: limits.maxWorks },
]);

const LANGUAGE_LABELS: Record<string, string> = {
  "zh-CN": "简体中文",
  "zh-TW": "繁体中文",
  "en-US": "English",
};

function formatCount(value: number): string {
  return Number(value || 0).toLocaleString();
}

async function loadLimits() {
  try {
    const data = await fetchMediaOrganizeSettings();
    const language = String(data.tmdb_language || "").trim();
    limits.language = language ? (LANGUAGE_LABELS[language] ?? language) : "—";
    const maxWorks = Number(data.max_works_per_run || 0);
    limits.maxWorks = maxWorks > 0 ? `${formatCount(maxWorks)} 部` : "不限";
  } catch {
    limits.language = "—";
    limits.maxWorks = "—";
  }
}

onMounted(() => {
  void loadLimits();
});

defineExpose({ reloadSettings: loadLimits });
</script>

<template>
  <SignalBand
    heading="目录整理"
    :ring-percent="successRate"
    ring-label="整理成功率"
    ring-caption="最近一轮"
    :bar-segments="barSegments"
    setup-title="整理设置"
    :setup-rows="settingRows"
    @open-settings="emit('open-settings')"
    @dismiss="emit('dismiss', $event)"
  >
    <template #metrics>
      <div class="organize-band-metrics">
        <BandMidRows :rows="outputRows" />
        <button
          type="button"
          class="organize-band-metrics__action"
          :disabled="refreshPending"
          :title="refreshPending ? '刷新中' : '刷新整理任务列表'"
          aria-label="刷新整理任务列表"
          @click="emit('refresh')"
        >
          <SvgIcon name="hand-sync-alt" :size="14" />
        </button>
      </div>
    </template>
  </SignalBand>
</template>

<style scoped>
.organize-band-metrics {
  display: flex;
  align-items: center;
  gap: 8px;
  min-width: 0;
}

.organize-band-metrics :deep(.band-metrics) {
  flex: 1;
  min-width: 0;
}

.organize-band-metrics__action {
  display: grid;
  place-items: center;
  flex: none;
  width: 28px;
  height: 28px;
  padding: 0;
  border: 0;
  border-radius: var(--radius-xs);
  background: transparent;
  color: var(--text-muted);
  cursor: pointer;
}

.organize-band-metrics__action:enabled:hover {
  color: var(--brand);
  background: color-mix(in srgb, var(--band-blue) 10%, transparent);
}

.organize-band-metrics__action:disabled {
  opacity: 0.5;
  cursor: not-allowed;
}
</style>
