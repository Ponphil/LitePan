<script setup lang="ts">
import { formatTimeMinute } from '../../utils/format'
import AppBadge from '@/components/base/AppBadge.vue'
import AppButton from '@/components/base/AppButton.vue'
import SvgIcon from '@/components/icons/SvgIcon.vue'
import AdminEnableToggle from '@/components/admin/AdminEnableToggle.vue'
import AdminRowActions from '@/components/admin/AdminRowActions.vue'
import AdminRunStatusCell from '@/components/admin/AdminRunStatusCell.vue'
import AdminTableActionBtn from '@/components/admin/AdminTableActionBtn.vue'
import type { AdminRunStatusVariant } from '@/components/admin/adminRunStatus'
import type { ComponentPublicInstance } from 'vue'
import type { AutomationAction, AutomationRule } from '@/api/automation'
import '@/styles/admin-table.css'

withDefaults(defineProps<{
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
  'open-runs': []
  'toggle-enabled': [rule: AutomationRule, enabled: boolean]
  run: [rule: AutomationRule]
  edit: [rule: AutomationRule]
  delete: [rule: AutomationRule]
}>()

const lastStatusLabel = (rule: AutomationRule) => {
  if (rule.is_running) return '执行中'
  if (!rule.last_run_status) return '未运行'
  if (rule.last_run_status === 'success') return '成功'
  if (rule.last_run_status === 'running') return '执行中'
  return '失败'
}

const lastStatusVariant = (rule: AutomationRule): AdminRunStatusVariant => {
  if (rule.is_running || rule.last_run_status === 'running') return 'running'
  if (rule.last_run_status === 'success') return 'success'
  if (rule.last_run_status === 'failed') return 'error'
  return 'pending'
}

const isRuleActionRunning = (rule: AutomationRule, actionIndex: number) => (
  Boolean(rule?.is_running) && Number(rule?.running_step?.index) === Number(actionIndex)
)

</script>

<template>
  <section class="admin-panel-table-wrap automation-list-panel">
    <div class="panel-head">
      <div>
        <div class="panel-title">自动联动</div>
        <div class="panel-sub">示例：定时执行整理任务，质量达标后联动 STRM 和 Emby/JF 扫库。</div>
      </div>
      <div class="panel-head-actions">
        <AppButton type="button" size="sm" variant="secondary" @click="$emit('open-runs')">
          <SvgIcon name="clock-rotate-left" size="1em" />
          运行记录
        </AppButton>
        <AppBadge tone="info">{{ rules.length }} 条规则</AppBadge>
      </div>
    </div>
    <div class="table-wrap">
      <table class="admin-table automation-table">
        <thead>
          <tr>
            <th class="col-name">联动名称</th>
            <th class="col-flow">执行流程</th>
            <th class="col-last">上次结果</th>
            <th class="col-next">下次执行</th>
            <th class="col-op admin-table__actions">操作</th>
          </tr>
        </thead>
        <tbody>
          <tr v-if="loading">
            <td colspan="5" class="empty-cell">加载中...</td>
          </tr>
          <tr v-else-if="rules.length === 0">
            <td colspan="5" class="empty-cell">还没有自动联动，点击「新增联动」创建第一条规则</td>
          </tr>
          <tr v-for="rule in rules" v-else :key="rule.id" class="automation-row" :class="{ 'is-running': rule.is_running }" :data-dust-key="`automation-rule-${rule.id}`">
            <td>
              <div class="rule-name">{{ rule.name }}</div>
              <div class="rule-desc">{{ triggerLabel(rule) }}</div>
            </td>
            <td class="flow-cell flow-hover-zone">
              <div
                class="flowtext"
                :ref="el => setFlowViewportRef(rule.id, el)"
              >
                <div class="flow-track">
                  <template v-for="(action, index) in rule.actions" :key="action.id || index">
                    <span v-if="index > 0" class="arrow">→</span>
                    <span class="seg" :class="{ running: isRuleActionRunning(rule, index) }">
                      <SvgIcon :name="actionIcon(action.type)" size="1em" />{{ actionLabel(action) }}
                    </span>
                  </template>
                </div>
              </div>
              <div v-if="!rule.is_running" class="flowtext-wide">
                <template v-for="(action, index) in rule.actions" :key="`wide-${action.id || index}`">
                  <span v-if="index > 0" class="arrow">→</span>
                  <span class="seg">
                    <SvgIcon :name="actionIcon(action.type)" size="1em" />{{ actionLabel(action) }}
                  </span>
                </template>
              </div>
            </td>
            <td class="borrowable-cell status-cell">
              <AdminRunStatusCell
                :title="rule.last_run_message || lastStatusLabel(rule)"
                :primary="lastStatusLabel(rule)"
                :summary="rule.last_run_message || formatTimeMinute(rule.last_run_at)"
                :variant="lastStatusVariant(rule)"
                :live="rule.is_running"
                primary-tone="strong"
              />
            </td>
            <td class="next-cell borrowable-cell">{{ formatTimeMinute(rule.next_run_at) }}</td>
            <td class="admin-table__actions">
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
            </td>
          </tr>
        </tbody>
      </table>
    </div>
  </section>
</template>

<style scoped>
.panel-head-actions {
  display: flex;
  align-items: center;
  gap: 12px;
}

.panel-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 14px;
  padding: 16px 20px;
  border-bottom: 1px solid var(--line);
  background: var(--soft);
}

.panel-title {
  font-size: 15.5px;
  font-weight: 800;
}

.panel-sub {
  margin-top: 3px;
  color: var(--muted);
  font-size: 12.5px;
  line-height: 1.5;
}

.table-wrap {
  overflow-x: auto;
}

.automation-table {
  min-width: 980px;
  table-layout: fixed;
}

.automation-row {
  position: relative;
}

.col-name { width: 15%; }
.col-flow { width: 42%; }
.col-last { width: 10%; }
.col-next { width: 13%; }
.col-op { width: 20%; }

.next-cell {
  white-space: nowrap;
}

.status-cell {
  min-width: 0;
}

.borrowable-cell {
  transform-origin: right center;
  transition: opacity 0.22s ease, transform 0.22s ease, filter 0.22s ease;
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
  scroll-behavior: smooth;
  scrollbar-width: none;
  -webkit-mask-image: linear-gradient(90deg, #000 0, #000 calc(100% - 28px), transparent 100%);
  mask-image: linear-gradient(90deg, #000 0, #000 calc(100% - 28px), transparent 100%);
}

.flowtext::-webkit-scrollbar {
  display: none;
}

.flow-cell {
  position: relative;
  overflow: visible;
}

.flow-track {
  display: inline-flex;
  align-items: center;
  white-space: nowrap;
}

.flowtext-wide {
  position: absolute;
  left: 18px;
  top: 50%;
  z-index: 5;
  display: flex;
  align-items: center;
  width: calc(177.142% - 36px);
  height: 36px;
  padding: 0;
  overflow: hidden;
  color: var(--muted);
  font-size: 12.5px;
  line-height: 1;
  white-space: nowrap;
  opacity: 0;
  pointer-events: none;
  transform: translateY(-50%) scaleX(0.94);
  transform-origin: left center;
  transition: opacity 0.24s ease, transform 0.28s cubic-bezier(0.2, 0.76, 0.2, 1);
  -webkit-mask-image: linear-gradient(90deg, #000 0, #000 calc(100% - 28px), transparent 100%);
  mask-image: linear-gradient(90deg, #000 0, #000 calc(100% - 28px), transparent 100%);
}

.automation-row:not(.is-running):has(.flow-hover-zone:hover) .borrowable-cell {
  opacity: 0;
  filter: blur(1px);
  transform: translateX(18px) scaleX(0.82);
}

.automation-row:not(.is-running) .flow-hover-zone:hover .flowtext-wide {
  opacity: 1;
  transform: translateY(-50%) scaleX(1);
}

.automation-row:not(.is-running) .flow-hover-zone:hover .flowtext {
  opacity: 0;
}

.automation-row.is-running .flowtext {
  -webkit-mask-image: linear-gradient(90deg, transparent 0, #000 28px, #000 calc(100% - 28px), transparent 100%);
  mask-image: linear-gradient(90deg, transparent 0, #000 28px, #000 calc(100% - 28px), transparent 100%);
}

.flowtext .seg {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  padding: 2px 6px;
  border-radius: var(--radius-pill);
  transition: background 0.18s ease, color 0.18s ease, box-shadow 0.18s ease;
}

.flowtext-wide .seg {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  flex: 0 0 auto;
  padding: 2px 6px;
  border-radius: var(--radius-pill);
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
  margin: 0 6px;
  color: var(--muted2);
}

.flowtext-wide .arrow {
  flex: 0 0 auto;
  margin: 0 6px;
  color: var(--muted2);
}

.empty-cell {
  padding: 34px 16px !important;
  color: var(--muted2) !important;
  text-align: center !important;
}

@media (max-width: 768px) {
  .automation-table {
    min-width: 0;
  }

  .automation-table .col-flow,
  .automation-row .flow-cell {
    display: none;
  }

  .automation-table :is(th, td):not(.admin-table__actions) {
    padding-inline: 7px;
  }

  .col-name { width: auto; }
  .col-last { width: 31%; }
  .col-next { width: 29%; }

  .next-cell {
    font-size: 12px;
    white-space: normal;
  }

  .rule-desc { overflow-wrap: anywhere; }
}
</style>
