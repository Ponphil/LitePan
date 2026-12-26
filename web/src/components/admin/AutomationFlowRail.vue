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
          <div class="flow-rail-head">
            <h2 class="flow-rail-title">流程预览</h2>
            <span class="flow-rail-count">{{ items.length }} 步</span>
          </div>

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
  display: flex;
  flex-direction: column;
  min-width: 0;
  min-height: 0;
  height: 100%;
  padding: 22px 19px 18px;
  background: var(--admin-sidebar-bg);
  color: #fff;
}

.flow-rail-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
}

.flow-rail-title {
  margin: 0;
  color: #fff;
  font-size: 17px;
  font-weight: 650;
  letter-spacing: -0.01em;
}

.flow-rail-count {
  color: rgba(255, 255, 255, 0.62);
  font-size: 11px;
  font-weight: 600;
  white-space: nowrap;
}

.flow-rail-steps {
  position: relative;
  flex: 1 1 auto;
  margin: 18px -4px 0;
  padding: 0 4px 2px;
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
  background: rgba(255, 255, 255, 0.22);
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
  border: 1px solid rgba(255, 255, 255, 0.26);
  border-radius: 50%;
  background: rgba(255, 255, 255, 0.08);
  color: #fff;
  font-size: 10.5px;
  font-weight: 700;
  line-height: 1;
}

.flow-rail-dot .lp-svg-icon {
  font-size: 12px;
}

.flow-rail-item.trigger .flow-rail-dot {
  border-color: rgba(255, 255, 255, 0.4);
  background: rgba(255, 255, 255, 0.16);
  font-size: 11px;
}

.flow-rail-copy {
  min-width: 0;
  padding-top: 1px;
}

.flow-rail-item-title {
  color: #fff;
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
  color: rgba(255, 255, 255, 0.58);
  font-size: 11px;
  line-height: 1.45;
}

.flow-rail-condition {
  color: rgba(255, 255, 255, 0.5);
  font-size: 10.5px;
  line-height: 1.45;
}

.flow-rail-condition::before {
  content: "·";
  margin-right: 4px;
  opacity: 0.7;
}

.flow-rail-error {
  margin-top: 4px;
  color: #ffe1e1;
  font-size: 11.5px;
  font-weight: 650;
  line-height: 1.5;
}

.flow-rail-item.error .flow-rail-dot {
  border-color: rgba(255, 255, 255, 0.38);
  background: rgba(239, 68, 68, 0.22);
}

.flow-rail-empty {
  margin: 18px 0 0;
  color: rgba(255, 255, 255, 0.62);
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
  border-top: 1px solid rgba(255, 255, 255, 0.16);
  color: rgba(255, 255, 255, 0.62);
  font-size: 11.5px;
  font-weight: 650;
  line-height: 1.4;
}

.flow-rail-status .lp-svg-icon {
  font-size: 14px;
}

.flow-rail-status.ok {
  color: #b9f7dc;
}

.flow-rail-status.error {
  color: #ffe1e1;
}

.flow-rail-status-dot {
  width: 5px;
  height: 5px;
  border-radius: 50%;
  background: currentColor;
}
</style>
