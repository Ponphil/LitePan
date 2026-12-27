<script setup lang="ts">
import SvgIcon from '@/components/icons/SvgIcon.vue'
import type { AutomationFlowItem } from '@/types/automation'

withDefaults(defineProps<{
  items?: AutomationFlowItem[]
  validationOk?: boolean
  hasValidationError?: boolean
  hasTrigger?: boolean
}>(), {
  items: () => [],
  validationOk: false,
  hasValidationError: false,
  hasTrigger: false
})
</script>

<template>
        <aside class="flow-rail" aria-label="流程预览">
          <span class="flow-rail-mark" aria-hidden="true">FLOW</span>
          <div class="flow-rail-head">
            <p class="flow-rail-kicker">AUTOMATION / FLOW</p>
            <span class="flow-rail-count">{{ items.length }} 步</span>
          </div>
          <h2 class="flow-rail-title">流程预览</h2>
          <p class="flow-rail-lead">每一步，按顺序发生。</p>

          <div v-if="items.length" class="flow-rail-steps">
            <div
              v-for="(item, index) in items"
              :key="`${item.type}-${index}`"
              class="flow-rail-item"
              :class="{ trigger: item.type === 'trigger', error: item.issue }"
            >
              <div class="flow-rail-dot">
                <template v-if="item.issue"><SvgIcon name="times" size="1em" /></template>
                <template v-else>{{ item.type === 'trigger' ? '当' : index + 1 - (hasTrigger ? 1 : 0) }}</template>
              </div>
              <div class="flow-rail-copy">
                <div class="flow-rail-item-title">{{ item.title }}</div>
                <div v-if="item.issue" class="flow-rail-error">{{ item.issue.message }}</div>
                <div v-else-if="item.meta || item.condition" class="flow-rail-meta-row">
                  <span v-if="item.meta" class="flow-rail-meta">{{ item.meta }}</span>
                  <span v-if="item.condition" class="flow-rail-condition">{{ item.condition }}</span>
                </div>
              </div>
            </div>
          </div>
          <p v-else class="flow-rail-empty">配置触发条件和执行动作后，这里会实时显示完整流程。</p>

          <div class="flow-rail-status" :class="{ ok: validationOk, error: hasValidationError }">
            <template v-if="hasValidationError">
              <SvgIcon name="times" size="1em" />
              请先处理标记的步骤
            </template>
            <template v-else-if="validationOk">
              <SvgIcon name="check-circle" size="1em" />
              流程可保存
            </template>
            <template v-else>
              <span class="flow-rail-status-dot" aria-hidden="true"></span>
              保存前会自动校验流程
            </template>
          </div>
        </aside>
</template>

<style scoped>
.flow-rail {
  position: relative;
  display: flex;
  flex-direction: column;
  min-width: 0;
  min-height: 0;
  height: 100%;
  padding: 30px 22px 20px;
  overflow: hidden;
  border-right: 1px solid var(--border-soft);
  background: color-mix(in srgb, var(--brand) 3%, var(--surface-sunken));
  color: var(--text);
}

.flow-rail-mark {
  position: absolute;
  z-index: 0;
  top: 130px;
  left: 6px;
  color: var(--brand);
  font: 600 78px/.8 var(--font-mono, ui-monospace, monospace);
  letter-spacing: -.07em;
  opacity: .055;
  pointer-events: none;
  user-select: none;
  white-space: nowrap;
  -webkit-mask-image: linear-gradient(135deg, #000 0, #000 58%, transparent 100%);
  mask-image: linear-gradient(135deg, #000 0, #000 58%, transparent 100%);
}

.flow-rail > :not(.flow-rail-mark) {
  position: relative;
  z-index: 1;
}

.flow-rail-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
}

.flow-rail-kicker {
  margin: 0;
  color: var(--brand);
  font: 600 9px/1.4 var(--font-mono, ui-monospace, monospace);
  letter-spacing: .13em;
  text-transform: uppercase;
}

.flow-rail-title {
  margin: 26px 0 0;
  color: var(--text);
  font-size: 30px;
  font-weight: 650;
  letter-spacing: -.05em;
  line-height: 1.15;
}

.flow-rail-lead {
  margin: 7px 0 0;
  color: var(--text-muted);
  font-size: 11.5px;
  line-height: 1.6;
}

.flow-rail-count {
  color: var(--text-muted);
  font-size: 10.5px;
  font-weight: 600;
  white-space: nowrap;
}

.flow-rail-steps {
  position: relative;
  flex: 1 1 auto;
  margin: 20px 0 0;
  padding: 0;
}

.flow-rail-item {
  position: relative;
  display: grid;
  grid-template-columns: 22px minmax(0, 1fr);
  gap: 10px;
  padding-bottom: 16px;
}

.flow-rail-item:not(:last-child)::after {
  content: "";
  position: absolute;
  left: 10.5px;
  top: 25px;
  bottom: 3px;
  width: 1px;
  border-radius: 999px;
  background: var(--border);
}

.flow-rail-item:last-child {
  padding-bottom: 0;
}

.flow-rail-dot {
  position: relative;
  z-index: 1;
  display: grid;
  place-items: center;
  width: 22px;
  height: 22px;
  border: 1px solid var(--border);
  border-radius: 50%;
  background: var(--surface);
  color: var(--text-muted);
  font-size: 10.5px;
  font-weight: 700;
  line-height: 1;
}

.flow-rail-dot .lp-svg-icon {
  font-size: 12px;
}

.flow-rail-item.trigger .flow-rail-dot {
  border-color: color-mix(in srgb, var(--brand) 30%, var(--border));
  background: color-mix(in srgb, var(--brand) 12%, var(--surface));
  color: var(--brand);
  font-size: 11px;
}

.flow-rail-copy {
  min-width: 0;
  padding-top: 1px;
}

.flow-rail-item-title {
  color: var(--text);
  font-size: 13.5px;
  font-weight: 700;
  line-height: 1.45;
  overflow-wrap: anywhere;
}

.flow-rail-meta-row {
  display: flex;
  flex-wrap: wrap;
  align-items: baseline;
  gap: 2px 7px;
  margin-top: 3px;
}

.flow-rail-meta {
  color: var(--text-muted);
  font-size: 11px;
  line-height: 1.45;
}

.flow-rail-condition {
  color: color-mix(in srgb, var(--text-muted) 75%, transparent);
  font-size: 10.5px;
  line-height: 1.45;
}

.flow-rail-condition::before {
  content: "·";
  margin-right: 4px;
  opacity: .7;
}

.flow-rail-error {
  margin-top: 4px;
  color: var(--danger);
  font-size: 11.5px;
  font-weight: 650;
  line-height: 1.5;
}

.flow-rail-item.error .flow-rail-dot {
  border-color: color-mix(in srgb, var(--danger) 35%, var(--border));
  background: color-mix(in srgb, var(--danger) 14%, var(--surface));
  color: var(--danger);
}

.flow-rail-empty {
  margin: 18px 0 0;
  color: var(--text-muted);
  font-size: 11.5px;
  line-height: 1.5;
}

.flow-rail-status {
  display: flex;
  align-items: center;
  flex: none;
  gap: 6px;
  margin-top: auto;
  padding-top: 17px;
  border-top: 1px solid var(--border);
  color: var(--text-muted);
  font-size: 11.5px;
  font-weight: 650;
  line-height: 1.4;
}

.flow-rail-status .lp-svg-icon {
  font-size: 14px;
}

.flow-rail-status.ok {
  color: var(--success);
}

.flow-rail-status.error {
  color: var(--danger);
}

.flow-rail-status-dot {
  width: 5px;
  height: 5px;
  border-radius: 50%;
  background: currentColor;
}
</style>
