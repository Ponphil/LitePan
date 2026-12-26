<script setup lang="ts">
import { computed } from "vue";
import SvgIcon from "@/components/icons/SvgIcon.vue";

type FlowNoticeKind = "upload-notice" | "cross-transfer-probe-notice";

interface FlowNoticeContent {
  intro?: string;
  steps: { icon: string; label: string }[];
  tips: string[];
}

const NOTICE_CONTENT: Record<FlowNoticeKind, FlowNoticeContent> = {
  "upload-notice": {
    intro: "上传功能受浏览器影响，流程为：",
    steps: [
      { icon: "hand-user", label: "用户" },
      { icon: "hand-monitor", label: "LitePan服务器" },
      { icon: "hand-cloud", label: "网盘" },
    ],
    tips: [
      "建议电脑和服务器在同一内网，否则请使用网盘官方客户端上传。",
      "上传速度会受服务器网络带宽影响。",
    ],
  },
  "cross-transfer-probe-notice": {
    steps: [
      { icon: "badge-folder", label: "源文件指纹" },
      { icon: "hand-monitor", label: "LitePan 试探" },
      { icon: "hand-cloud", label: "目标网盘检测" },
    ],
    tips: [
      "先试探哪些文件能秒传；若直接传输且选了「覆盖」，误覆盖后无法撤销。",
      "支持预判的网盘只查询文件是否命中，不会真的转存一遍。",
      "无法预判的网盘（如 123）才会在临时目录真实试传；结束后自动删除，文件可能留在回收站。",
    ],
  },
};

const props = defineProps<{ kind: FlowNoticeKind }>();
const content = computed(() => NOTICE_CONTENT[props.kind]);
</script>

<template>
  <div class="confirm-flow-notice">
    <p v-if="content.intro" class="confirm-flow-notice__intro">{{ content.intro }}</p>
    <div class="confirm-flow-notice__card">
      <div class="confirm-flow-notice__flow">
        <template v-for="(step, index) in content.steps" :key="step.label">
          <span v-if="index" class="confirm-flow-notice__arrow" aria-hidden="true">→</span>
          <div class="confirm-flow-notice__node">
            <div class="confirm-flow-notice__icon"><SvgIcon :name="step.icon" :size="26" /></div>
            <span>{{ step.label }}</span>
          </div>
        </template>
      </div>
    </div>
    <div class="confirm-flow-notice__tips">
      <div v-for="tip in content.tips" :key="tip" class="confirm-flow-notice__tip">
        <span class="confirm-flow-notice__tip-bar" aria-hidden="true"></span>
        <span>{{ tip }}</span>
      </div>
    </div>
  </div>
</template>

<style scoped>
.confirm-flow-notice {
  width: 100%;
}

.confirm-flow-notice__intro {
  margin: 0 0 14px;
  color: var(--text-regular);
  font-size: 14px;
  line-height: 1.5;
}

.confirm-flow-notice__card {
  padding: 14px 16px;
  border-radius: var(--radius-md);
  background: var(--surface-sunken);
  border: 1px solid var(--border);
  overflow: hidden;
}

.confirm-flow-notice__flow {
  display: grid;
  grid-template-columns: minmax(0, 1fr) auto minmax(0, 1.2fr) auto minmax(0, 1fr);
  align-items: center;
  gap: 10px;
}

.confirm-flow-notice__node {
  min-width: 0;
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 6px;
  padding: 10px 8px;
  border-radius: var(--radius-md);
  background: var(--surface);
  border: 1px solid var(--border);
  color: var(--text-regular);
  font-size: 13px;
  text-align: center;
}

.confirm-flow-notice__icon {
  line-height: 0;
  display: inline-flex;
  align-items: center;
  justify-content: center;
}

.confirm-flow-notice__arrow {
  color: var(--text-muted);
  font-size: 20px;
}

.confirm-flow-notice__tips {
  margin-top: 14px;
  display: flex;
  flex-direction: column;
  gap: 8px;
  color: var(--text-regular);
  font-size: 14px;
  line-height: 1.8;
}

.confirm-flow-notice__tip {
  display: flex;
  align-items: stretch;
  gap: 10px;
}

.confirm-flow-notice__tip-bar {
  flex-shrink: 0;
  width: 4px;
  border-radius: var(--radius-pill);
  background: var(--brand-gradient);
}

@media (max-width: 768px) {
  .confirm-flow-notice__flow {
    grid-template-columns: 1fr;
  }

  .confirm-flow-notice__arrow {
    justify-self: center;
    transform: rotate(90deg);
  }
}

:global(:root[data-skin="brutal"]) .confirm-flow-notice__card,
:global(:root[data-skin="brutal"]) .confirm-flow-notice__node,
:global(:root[data-skin="brutal"]) .confirm-flow-notice__tip-bar {
  border-radius: 0 !important;
}

:global(:root[data-skin="brutal"]) .confirm-flow-notice__card,
:global(:root[data-skin="brutal"]) .confirm-flow-notice__node {
  border: var(--brutal-bw) solid var(--brutal-ink);
}
</style>
