<script setup lang="ts">
import { ref, watch } from 'vue'
import SvgIcon from '@/components/icons/SvgIcon.vue'
import { confirm } from '../../composables/useConfirm'
import { toast } from '../../composables/useToast'
import { getApiErrorMessage } from '../../api/client'
import { clearAutomationRuns, fetchAutomationRuns } from '../../api/automation'
import type { AutomationRule, AutomationRun } from '../../api/automation'
import { formatTimeMinute } from '../../utils/format'

interface AutomationRunStep {
  index: number
  name?: string
  status?: string
  message?: string
}

const open = defineModel<boolean>('open', { required: true })
const props = withDefaults(defineProps<{ rules?: AutomationRule[] }>(), { rules: () => [] })

const runs = ref<AutomationRun[]>([])
const expandedRunIds = ref<Set<string>>(new Set())
const runsLoading = ref(false)

const loadRuns = async () => {
  runs.value = []
  expandedRunIds.value = new Set()
  runsLoading.value = true
  try {
    runs.value = await fetchAutomationRuns(undefined, 20)
    expandedRunIds.value = runs.value[0]?.id ? new Set([String(runs.value[0].id)]) : new Set()
  } catch (error) {
    toast.error('加载运行记录失败: ' + getApiErrorMessage(error, '请稍后重试'))
  } finally {
    runsLoading.value = false
  }
}

watch(open, visible => {
  if (visible) {
    void loadRuns()
  } else {
    runs.value = []
    expandedRunIds.value = new Set()
    runsLoading.value = false
  }
}, { immediate: true })

const runStepItems = (run: AutomationRun): AutomationRunStep[] => {
  const steps = run?.result?.steps
  return Array.isArray(steps) ? steps as AutomationRunStep[] : []
}

const stepStatusText = (status?: string) => {
  if (status === 'success') return '完成'
  if (status === 'partial') return '部分完成'
  if (status === 'failed') return '失败'
  if (status === 'skipped') return '已跳过'
  return '执行中'
}

const runStatusText = (status: string) => {
  if (status === 'success') return '成功'
  if (status === 'partial') return '部分完成'
  if (status === 'running') return '执行中'
  return '失败'
}

const runSourceLabel = (source: string) => {
  if (source === 'manual') return '手动'
  if (source === 'external_event' || source === 'webhook') return '第三方'
  if (source === 'offline_download') return '离线下载'
  if (source === 'organize_completed') return '整理完成'
  if (source === 'strm_updated') return 'STRM 更新'
  return '定时'
}

const ruleNameById = (ruleId: number) => {
  const target = String(ruleId || '')
  const hit = props.rules.find(rule => String(rule.id) === target)
  return hit?.name || '已删除的联动'
}

const isRunExpanded = (runId: number | string) => expandedRunIds.value.has(String(runId || ''))

const toggleRunExpanded = (runId: number | string) => {
  const key = String(runId || '')
  if (!key) return
  const next = new Set(expandedRunIds.value)
  if (next.has(key)) {
    next.delete(key)
  } else {
    next.add(key)
  }
  expandedRunIds.value = next
}

const clearRuns = async () => {
  if (runsLoading.value || runs.value.length === 0) return
  try {
    await confirm({
      title: '清空运行记录',
      message: '确认清空全部自动联动运行记录？该操作不会删除联动规则。',
      confirmText: '清空',
      danger: true,
      icon: 'trash'
    })
    await clearAutomationRuns()
    runs.value = []
    expandedRunIds.value = new Set()
    toast.success('运行记录已清空')
  } catch (error) {
    if (error instanceof Error && error.message === 'Modal closed') return
    toast.error('清空运行记录失败: ' + getApiErrorMessage(error, '请稍后重试'))
  }
}

const closeDrawer = () => {
  open.value = false
}

</script>

<template>
      <Teleport to="body">
        <div v-if="open" class="runs-drawer-overlay" @click.self="closeDrawer">
          <div class="runs-drawer">
            <div class="runs-drawer-head">
              <div>
                <div class="runs-drawer-title">运行记录</div>
                <div class="runs-drawer-sub">全部联动最近 20 条执行记录</div>
              </div>
              <div class="runs-drawer-actions">
                <button type="button" class="runs-clear-btn" :disabled="runsLoading || runs.length === 0" @click="clearRuns">
                  <SvgIcon name="trash" size="1em" />
                  清空
                </button>
                <button type="button" class="runs-drawer-close" title="关闭" @click="closeDrawer">
                  <SvgIcon name="xmark" :size="14" />
                </button>
              </div>
            </div>
            <div class="runs-drawer-body">
              <div v-if="runsLoading" class="runs-drawer-empty">加载中...</div>
              <div v-else-if="runs.length === 0" class="runs-drawer-empty">暂无运行记录</div>
              <ul v-else class="runs-list">
                <li v-for="run in runs" :key="run.id" class="runs-item" :class="run.status">
                  <button type="button" class="runs-card-head" :title="run.message" @click="toggleRunExpanded(run.id)">
                    <span class="runs-item-name">{{ ruleNameById(run.rule_id) }}</span>
                    <span class="runs-status-mini" :class="run.status">{{ runStatusText(run.status) }}</span>
                    <SvgIcon name="chevron-down" size="1em" class="runs-expand-ico" :class="{ open: isRunExpanded(run.id) }" />
                    <span class="runs-item-meta-line">{{ runSourceLabel(run.trigger_source) }} · {{ formatTimeMinute(run.started_at) }}</span>
                  </button>
                  <ul v-if="isRunExpanded(run.id) && runStepItems(run).length" class="runs-steps">
                    <li v-for="step in runStepItems(run)" :key="step.index" class="runs-step" :class="step.status">
                      <span class="runs-step-dot" :class="step.status"></span>
                      <div class="runs-step-body">
                        <div class="runs-step-title">
                          <strong>{{ step.name || '未知动作' }}</strong>
                          <span>第 {{ Number(step.index || 0) + 1 }} 步</span>
                        </div>
                        <div class="runs-step-msg">{{ step.message || stepStatusText(step.status) }}</div>
                      </div>
                    </li>
                  </ul>
                  <p v-else-if="isRunExpanded(run.id) && run.message" class="runs-steps runs-step-msg">{{ run.message }}</p>
                </li>
              </ul>
            </div>
          </div>
        </div>
      </Teleport>
</template>

<style scoped>
.runs-drawer-overlay {
  --panel: var(--surface);
  --soft: var(--surface-sunken);
  --line: var(--border);
  --line2: color-mix(in srgb, var(--border) 82%, var(--text-muted));
  --ink: var(--text);
  --muted: var(--text-muted);
  --muted2: color-mix(in srgb, var(--text-muted) 72%, transparent);
  --ok: var(--success);
  --bad: var(--danger);
  --blue: var(--brand);
  position: fixed;
  inset: 0;
  background: rgba(15, 23, 42, 0.42);
  backdrop-filter: blur(3px);
  display: flex;
  justify-content: flex-end;
  z-index: 2800;
}

.runs-drawer {
  width: 420px;
  max-width: 92vw;
  height: 100%;
  background: var(--panel);
  display: flex;
  flex-direction: column;
  box-shadow: var(--shadow-pop);
  animation: runsDrawerIn 0.22s ease-out;
}

@keyframes runsDrawerIn {
  from { transform: translateX(24px); opacity: 0.6; }
  to { transform: translateX(0); opacity: 1; }
}

.runs-drawer-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding: 18px 20px;
  border-bottom: 1px solid var(--line);
  background: var(--soft);
}

.runs-drawer-title {
  font-size: 16px;
  font-weight: 700;
  color: var(--ink);
}

.runs-drawer-sub {
  margin-top: 4px;
  font-size: 13px;
  color: var(--muted);
}

.runs-drawer-actions {
  display: inline-flex;
  align-items: center;
  gap: 8px;
}

.runs-clear-btn {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  gap: 6px;
  height: 32px;
  padding: 0 10px;
  border: 1px solid var(--line);
  border-radius: var(--radius-sm);
  background: var(--panel);
  color: var(--muted);
  cursor: pointer;
  font-size: 12px;
  font-weight: 800;
}

.runs-clear-btn:hover:not(:disabled) {
  color: var(--bad);
  border-color: color-mix(in srgb, var(--bad) 28%, var(--line));
  background: color-mix(in srgb, var(--bad) 8%, var(--panel));
}

.runs-clear-btn:disabled {
  cursor: not-allowed;
  opacity: 0.45;
}

.runs-drawer-close {
  width: 32px;
  height: 32px;
  border: 1px solid var(--line);
  border-radius: var(--radius-sm);
  background: var(--panel);
  color: var(--muted);
  cursor: pointer;
}

.runs-drawer-close:hover {
  color: var(--ink);
  border-color: var(--line2);
}

.runs-drawer-body {
  flex: 1;
  overflow-y: auto;
  padding: 16px 18px 22px;
}

.runs-drawer-empty {
  padding: 40px 0;
  text-align: center;
  color: var(--muted2);
  font-size: 13.5px;
}

.runs-list {
  list-style: none;
  margin: 0;
  padding: 0;
  display: flex;
  flex-direction: column;
  gap: 10px;
}

.runs-item {
  border: 1px solid var(--line);
  border-radius: var(--radius-control);
  padding: 12px;
  background: var(--panel);
  box-shadow: var(--shadow-card);
}

.runs-card-head {
  width: 100%;
  display: grid;
  grid-template-columns: minmax(0, 1fr) auto auto;
  align-items: center;
  gap: 9px;
  padding: 0;
  border: 0;
  background: transparent;
  color: inherit;
  cursor: pointer;
  text-align: left;
}

.runs-item-name {
  min-width: 0;
  font-size: 13.5px;
  color: var(--ink);
  font-weight: 850;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.runs-item-meta-line {
  grid-column: 1 / -1;
  margin-top: -2px;
  font-size: 12px;
  color: var(--muted2);
  white-space: nowrap;
}

.runs-status-mini {
  display: inline-flex;
  align-items: center;
  height: 22px;
  padding: 0 8px;
  border-radius: var(--radius-pill);
  font-size: 11.5px;
  font-weight: 850;
  white-space: nowrap;
}

.runs-status-mini.success {
  background: color-mix(in srgb, var(--ok) 12%, var(--panel));
  color: var(--ok);
}

.runs-status-mini.running {
  background: color-mix(in srgb, var(--blue) 12%, var(--panel));
  color: var(--blue);
}

.runs-status-mini.failed {
  background: color-mix(in srgb, var(--bad) 12%, var(--panel));
  color: var(--bad);
}

.runs-expand-ico {
  color: var(--muted2);
  font-size: 11px;
  transition: transform 0.18s ease, color 0.18s ease;
}

.runs-expand-ico.open {
  color: var(--ink);
  transform: rotate(180deg);
}

.runs-steps {
  position: relative;
  display: grid;
  gap: 0;
  margin: 12px 0 0;
  padding: 12px 0 0;
  border-top: 1px solid var(--line);
  list-style: none;
}

.runs-step {
  position: relative;
  display: grid;
  grid-template-columns: 22px 1fr;
  gap: 9px;
  padding: 0 0 12px;
}

.runs-step::before {
  content: '';
  position: absolute;
  left: 10px;
  top: 21px;
  bottom: -1px;
  width: 2px;
  border-radius: var(--radius-pill);
  background: var(--line);
}

.runs-step:last-child {
  padding-bottom: 0;
}

.runs-step:last-child::before {
  display: none;
}

.runs-step-dot {
  position: relative;
  z-index: 1;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 22px;
  height: 22px;
  margin-top: 0;
  border: 0;
  border-radius: 50%;
  background: var(--soft);
  color: var(--muted2);
  box-shadow: inset 0 0 0 1px var(--line);
}

.runs-step-dot::after {
  font-size: 11px;
  font-weight: 900;
  line-height: 1;
}

.runs-step-dot.success {
  background: color-mix(in srgb, var(--ok) 14%, var(--panel));
  color: var(--ok);
  box-shadow: inset 0 0 0 1px rgba(16, 185, 129, 0.18);
}

.runs-step-dot.success::after { content: '✓'; }

.runs-step-dot.failed {
  background: color-mix(in srgb, var(--bad) 10%, var(--panel));
  color: var(--bad);
  box-shadow: inset 0 0 0 1px rgba(239, 68, 68, 0.16);
}

.runs-step-dot.failed::after { content: '!'; }

.runs-status-mini.partial,
.runs-step-dot.partial {
  background: color-mix(in srgb, var(--warn) 14%, var(--panel));
  color: var(--warn);
  box-shadow: inset 0 0 0 1px color-mix(in srgb, var(--warn) 24%, transparent);
}

.runs-step-dot.partial::after { content: '!'; }

.runs-step-dot.skipped {
  background: var(--soft);
  color: var(--muted2);
}

.runs-step-dot.skipped::after { content: '·'; }

.runs-step-body {
  min-width: 0;
  padding: 1px 0 2px;
}

.runs-step.failed .runs-step-body {
  margin: -5px 0 0 -4px;
  padding: 6px 8px 7px;
  border-radius: var(--radius-sm);
  background: rgba(239, 68, 68, 0.025);
}

.runs-step-title {
  display: flex;
  align-items: baseline;
  gap: 6px;
  color: var(--ink);
  font-size: 12.5px;
  font-weight: 760;
}

.runs-step-title span {
  order: 2;
  color: var(--muted2);
  font-size: 11px;
  font-weight: 760;
}

.runs-step-title strong {
  min-width: 0;
  order: 1;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.runs-step-msg {
  margin-top: 2px;
  color: var(--muted);
  font-size: 11.8px;
  line-height: 1.45;
  word-break: break-all;
}

.runs-step.failed .runs-step-msg {
  color: var(--muted);
}
</style>
