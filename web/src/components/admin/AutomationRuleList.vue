<script setup lang="ts">
import { formatTimeMinute } from '../../utils/format'
import SvgIcon from '@/components/icons/SvgIcon.vue'
import AdminList from '@/components/admin/AdminList.vue'
import TaskPanelHeader from '@/components/admin/TaskPanelHeader.vue'
import type { AdminListColumn } from '@/components/admin/adminList'
import AdminEnableToggle from '@/components/admin/AdminEnableToggle.vue'
import AdminRowActions from '@/components/admin/AdminRowActions.vue'
import AdminRunReport from '@/components/admin/AdminRunReport.vue'
import AdminTableActionBtn from '@/components/admin/AdminTableActionBtn.vue'
import type { AdminRunStatusVariant } from '@/components/admin/adminRunStatus'
import type { ComponentPublicInstance } from 'vue'
import type { AutomationAction, AutomationRule } from '@/api/automation'
import '@/styles/admin-table.css'

const props = withDefaults(defineProps<{
  rules?: AutomationRule[]
  loading?: boolean
  triggerLabel: (rule: AutomationRule) => string
  actionLabel: (action: AutomationAction) => string
  actionIcon: (type: string) => string
  setFlowViewportRef: (ruleId: number, el: Element | ComponentPublicInstance | null) => void
}>(), {
  rules: () => [],
  loading: false,
})

defineEmits<{
  'toggle-enabled': [rule: AutomationRule, enabled: boolean]
  run: [rule: AutomationRule]
  edit: [rule: AutomationRule]
  delete: [rule: AutomationRule]
}>()

const automationColumns: AdminListColumn[] = [
  { key: 'name', label: '联动名称', width: '30%', mobileWidth: 'auto' },
  { key: 'last', label: '上次结果', width: '28%', mobileWidth: '31%' },
  { key: 'next', label: '下次执行', width: '18%', mobileWidth: '29%' },
  { key: 'actions', label: '操作', width: '24%' },
]

const isRuleRunning = (rule: AutomationRule) => (
  Boolean(rule.is_running) || rule.last_run_status === 'running'
)

const lastStatusLabel = (rule: AutomationRule) => {
  if (isRuleRunning(rule)) return '执行中'
  if (!rule.last_run_status) return '未运行'
  if (rule.last_run_status === 'success') return '成功'
  if (rule.last_run_status === 'partial') return '部分完成'
  return '失败'
}

const lastStatusVariant = (rule: AutomationRule): AdminRunStatusVariant => {
  if (isRuleRunning(rule)) return 'running'
  if (rule.last_run_status === 'success') return 'success'
  if (rule.last_run_status === 'partial') return 'warning'
  if (rule.last_run_status === 'failed') return 'error'
  return 'pending'
}

const lastRunSummary = (rule: AutomationRule): string => {
  if (isRuleRunning(rule)) return ''
  const message = (rule.last_run_message || '').trim()
  return message === lastStatusLabel(rule) ? '' : message
}

const isRuleActionRunning = (rule: AutomationRule, actionIndex: number) => (
  Boolean(rule?.is_running) && Number(rule?.running_step?.index) === Number(actionIndex)
)

</script>

<template>
  <section class="admin-panel-table-wrap automation-list-panel">
    <TaskPanelHeader
      title="自动联动"
      description="示例：定时执行整理任务，质量达标后联动 STRM 和 Emby/JF 扫库。"
      watermark="AUTOMATION"
      :count="rules.length"
      count-unit="条规则"
    >
      <template #actions>
        <slot name="head-actions" />
      </template>
    </TaskPanelHeader>
    <div class="table-wrap">
      <AdminList
        :columns="automationColumns"
        :rows="rules"
        row-key="id"
        :row-detail="rule => isRuleRunning(rule)"
        :loading="loading"
        loading-text="加载中..."
        empty-text="还没有自动联动，点击「新增联动」创建第一条规则"
        :row-class="rule => `automation-row${rule.is_running ? ' is-running' : ''}`"
        :row-attrs="rule => ({ 'data-dust-key': `automation-rule-${rule.id}` })"
        min-width="980px"
        mobile-min-width="0"
      >
        <template #cell-name="{ row: rule }">
          <div class="rule-name">{{ rule.name }}</div>
          <div class="rule-desc">{{ triggerLabel(rule) }}</div>
        </template>
        <template #cell-last="{ row: rule }">
          <AdminRunReport
            :label="lastStatusLabel(rule)"
            :summary="lastRunSummary(rule)"
            :variant="lastStatusVariant(rule)"
          />
        </template>
        <template #cell-next="{ row: rule }">
          <div class="next-cell">{{ formatTimeMinute(rule.next_run_at) }}</div>
        </template>
        <template #row-detail="{ row: rule }">
          <div
            class="flowtext automation-run-flow"
            :ref="el => setFlowViewportRef(rule.id, el)"
          >
            <div class="flow-track">
              <template v-for="(action, index) in rule.actions" :key="action.id || index">
                <span v-if="Number(index) > 0" class="arrow">→</span>
                <span class="seg" :class="{ running: isRuleActionRunning(rule, Number(index)) }">
                  <SvgIcon :name="actionIcon(action.type)" size="1em" />{{ actionLabel(action) }}
                </span>
              </template>
            </div>
          </div>
        </template>
        <template #cell-actions="{ row: rule }">
          <AdminRowActions>
            <AdminEnableToggle
              :enabled="rule.status === 'running'"
              aria-label="自动联动启用切换"
              @enable="enabled => $emit('toggle-enabled', rule, enabled)"
            />
            <AdminTableActionBtn icon="play" title="立即执行" :disabled="rule.is_running" @click="$emit('run', rule)" />
            <AdminTableActionBtn icon="edit" title="编辑" @click="$emit('edit', rule)" />
            <AdminTableActionBtn icon="delete" title="删除" danger @click="$emit('delete', rule)" />
            <template #menu>
              <button class="admin-row-actions__item" type="button" @click="$emit('toggle-enabled', rule, rule.status !== 'running')">
                {{ rule.status === 'running' ? '停用' : '启用' }}
              </button>
              <button class="admin-row-actions__item" type="button" :disabled="rule.is_running" @click="$emit('run', rule)">立即执行</button>
              <button class="admin-row-actions__item" type="button" @click="$emit('edit', rule)">编辑</button>
              <button class="admin-row-actions__item admin-row-actions__item--danger" type="button" @click="$emit('delete', rule)">删除</button>
            </template>
          </AdminRowActions>
        </template>
      </AdminList>
    </div>
  </section>
</template>

<style scoped>
.table-wrap {
  overflow-x: auto;
}

.next-cell {
  white-space: nowrap;
}

.rule-name {
  margin-bottom: 5px;
  color: var(--ink);
  font-weight: 800;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.rule-desc {
  color: var(--muted);
  font-size: 12px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.flowtext {
  position: relative;
  display: block;
  max-width: 100%;
  overflow-x: hidden;
  overflow-y: hidden;
  color: var(--muted);
  font-size: 12.5px;
  line-height: 1.6;
  white-space: nowrap;
  scrollbar-width: none;
}

.flowtext::-webkit-scrollbar {
  display: none;
}

.flow-track {
  display: inline-flex;
  align-items: center;
  white-space: nowrap;
}

.automation-run-flow {
  padding-top: 10px;
}

.automation-run-flow.is-overflowing {
  -webkit-mask-image: linear-gradient(90deg, transparent 0, #000 28px, #000 calc(100% - 28px), transparent 100%);
  mask-image: linear-gradient(90deg, transparent 0, #000 28px, #000 calc(100% - 28px), transparent 100%);
}

.automation-run-flow.is-overflowing .flow-track {
  padding-inline: 50%;
}

.flowtext .seg {
  display: inline-flex;
  flex: 0 0 auto;
  align-items: center;
  gap: 5px;
  padding: 2px 6px;
  border-radius: var(--radius-pill);
  white-space: nowrap;
  transition: background 0.18s ease, color 0.18s ease, box-shadow 0.18s ease;
}

.flowtext .seg.running {
  background: color-mix(in srgb, var(--blue) 14%, var(--panel));
  color: var(--blue);
  box-shadow: inset 0 0 0 1px rgba(47, 125, 243, 0.16);
}

.flowtext .seg.running::after {
  content: '执行中';
  margin-left: 2px;
  padding: 1px 5px;
  border-radius: var(--radius-pill);
  background: var(--blue);
  color: #fff;
  font-size: 10px;
  font-weight: 800;
}

.flowtext .arrow {
  flex: 0 0 auto;
  margin: 0 6px;
  color: var(--muted2);
}

@media (max-width: 768px) {
  .next-cell {
    font-size: 12px;
    white-space: normal;
  }

  .rule-desc { overflow-wrap: anywhere; }
}
</style>
