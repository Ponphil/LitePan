<template>
  <div class="automation-page">
    <AutomationRuleList
      :rules="rules"
      :loading="loading"
      :trigger-label="triggerLabel"
      :action-label="actionLabel"
      :action-icon="actionIcon"
      :set-flow-viewport-ref="setFlowViewportRef"
      @toggle-enabled="setRuleEnabled"
      @run="runRule"
      @edit="openBuilder"
      @delete="deleteRule"
    >
      <template v-if="$slots['head-actions']" #head-actions>
        <slot name="head-actions" />
      </template>
    </AutomationRuleList>

    <AutomationRunsDrawer v-model:open="runsDrawerVisible" :rules="rules" />
    <AutomationBuilder
      :open="viewMode === 'builder'"
      :editing-rule="editingRule"
      :form="form"
      :flow-preview-items="flowPreviewItems"
      :validation-ok="validationOk"
      :has-validation-error="hasValidationError"
      :trigger-node-title="triggerNodeTitle"
      :trigger-node-sub="triggerNodeSub"
      :sortable-action-items="sortableActionItems"
      :visible-sortable-action-items="visibleSortableActionItems"
      :action-sort-mode="actionSortMode"
      :dragging-action-index="draggingActionIndex"
      :action-drop-index="actionDropIndex"
      :drag-ghost="dragGhost"
      :saving="saving"
      :can-save="canSave"
      :action-icon="actionIcon"
      :action-node-title="actionNodeTitle"
      :action-node-sub="actionNodeSub"
      @close="backToList"
      @open-trigger-picker="openTriggerPicker"
      @open-action-picker="openActionPicker"
      @edit-action="openActionConfigFromCard"
      @toggle-sort="toggleActionSortMode"
      @action-pointerdown="startActionPointerDrag"
      @remove-action="removeAction"
      @save="saveRule"
    />
    <TimeWheelPicker
      :visible="timePickerVisible"
      :start-time="timePickerValue"
      daily-only
      @confirm="confirmTimePicker"
      @cancel="cancelTimePicker"
    />

    <AutomationChoicePicker
      :open="pickerVisible"
      :kind="pickerKind"
      :groups="pickerGroups"
      @select="selectPickerItem"
      @close="cancelPicker"
    />
    <AutomationConfigModal
      :open="configVisible"
      :config-mode="configMode"
      :config-title="configTitle"
      :config-can-apply="configCanApply"
      :form="form"
      :config-action="configAction"
      :external-event-json-example="externalEventJsonExample"
      :offline-download-directory-label="offlineDownloadDirectoryLabel"
      :trigger-time="triggerTime"
      :organize-task-options="organizeTaskOptions"
      :strm-task-options="strmTaskOptions"
      :strm-scrape-task-options="strmScrapeTaskOptions"
      :strm-scrape-write-mode-options="strmScrapeWriteModeOptions"
      :strm-scrape-failure-policy-options="strmScrapeFailurePolicyOptions"
      :emby-config-options="embyConfigOptions"
      :emby-library-options-with-all="embyLibraryOptionsWithAll"
      :fnos-library-options-with-all="fnosLibraryOptionsWithAll"
      :fnos-refresh-mode-options="fnosRefreshModeOptions"
      :options="options"
      :emby-libraries-loading="embyLibrariesLoading"
      :fnos-libraries-loading="fnosLibrariesLoading"
      :strm-run-mode-options="configStrmRunModeOptions"
      :is-emby-action="configIsEmby"
      :is-fnos-action="configIsFnos"
      @close="closeConfig"
      @apply="applyConfig"
      @open-time="openTimePicker"
      @open-offline-folder="openOfflineFolderPicker"
      @strm-task-change="onStrmTaskChange"
      @emby-config-change="onEmbyConfigChange"
      @emby-library-change="onEmbyLibraryChange"
      @fnos-library-change="onFnosLibraryChange"
      @refresh-emby-libraries="ensureEmbyLibrariesLoaded(true)"
      @refresh-fnos-libraries="ensureFnosLibrariesLoaded(true)"
    />
    <FolderPickerModal
      :open="offlineFolderPickerVisible"
      title="选择离线下载监控目录"
      confirm-text="选择当前目录"
      :selectable-account="true"
      :account-id="offlineFolderPickerAccountId"
      :accounts="accounts"
      :initial-path="form.trigger_config.path"
      @close="offlineFolderPickerVisible = false"
      @resolve="selectOfflineDownloadDirectory"
    />
  </div>
</template>

<script setup lang="ts">
import {
  computed,
  nextTick,
  onActivated,
  onBeforeUnmount,
  onDeactivated,
  onMounted,
  ref,
  watch,
  type ComponentPublicInstance
} from 'vue'
import FolderPickerModal from '@/components/file/FolderPickerModal.vue'
import AutomationRunsDrawer from '@/components/admin/AutomationRunsDrawer.vue'
import AutomationChoicePicker from '@/components/admin/AutomationChoicePicker.vue'
import AutomationConfigModal from '@/components/admin/AutomationConfigModal.vue'
import AutomationBuilder from '@/components/admin/AutomationBuilder.vue'
import AutomationRuleList from '@/components/admin/AutomationRuleList.vue'
import { computeAutomationSignalStats, type AutomationSignalStats } from '@/components/admin/automationSignal'
import TimeWheelPicker from '../base/TimeWheelPicker.vue'
import { confirm } from '../../composables/useConfirm'
import { findDustTarget, useDustRemoval } from '../../composables/useDustRemoval'
import { toast } from '../../composables/useToast'
import { getApiErrorMessage } from '../../api/client'
import { accountsApi } from '../../api/accounts'
import type { Account } from '../../api/types'
import type { AutomationOptions, AutomationRule } from '../../api/automation'
import {
  deleteAutomationRule,
  fetchAutomationOptions,
  fetchAutomationRules,
  runAutomationRule,
  toggleAutomationRule
} from '../../api/automation'
import { useAutomationBuilder } from '@/composables/useAutomationBuilder'

const viewMode = ref<'list' | 'builder'>('list')

const emit = defineEmits<{ 'signal-stats': [stats: AutomationSignalStats] }>()

const openingBuilder = ref(false)

const canOpenBuilder = computed(() => !openingBuilder.value)

const loading = ref(false)

const rules = ref<AutomationRule[]>([])

watch(
  () => computeAutomationSignalStats(rules.value),
  stats => emit('signal-stats', stats),
  { immediate: true },
)

const { removeWithDust } = useDustRemoval()

const runsDrawerVisible = ref(false)

const accounts = ref<Account[]>([])

const emptyOptions = (): AutomationOptions => ({ organize_tasks: [], strm_tasks: [], emby_configs: [], fnos_management_ready: false })

const options = ref(emptyOptions())

let rulesRefreshTimer: number | null = null

const flowViewportRefs = new Map<string, HTMLElement>()

let flowCenterFrame: number | null = null

let flowCenterTimer: number | null = null

const runningFlowSignature = computed(() => (
  rules.value
    .map(rule => `${rule.id}:${rule.is_running ? 1 : 0}:${rule.running_step?.index ?? ''}:${rule.actions?.length || 0}`)
    .join('|')
))

const loadAll = async () => {
  loading.value = true
  try {
    const [rulesData, optionsData, accountsData] = await Promise.all([
      fetchAutomationRules(),
      fetchAutomationOptions(),
      accountsApi.list()
    ])
    rules.value = rulesData || []
    options.value = { ...emptyOptions(), ...(optionsData || {}) }
    accounts.value = accountsData || []
    scheduleCenterRunningFlowSteps('auto')
  } catch (error) {
    toast.error('加载自动联动失败: ' + getApiErrorMessage(error, '请稍后重试'))
  } finally {
    loading.value = false
  }
}

const refreshRulesOnly = async () => {
  try {
    rules.value = await fetchAutomationRules()
    scheduleCenterRunningFlowSteps()
  } catch (error) {
    // 静默刷新失败不打扰用户，下一轮或手动操作会再次刷新。
  }
}

const loadOptionsOnly = async () => {
  const [data, accountsData] = await Promise.all([
    fetchAutomationOptions(),
    accountsApi.list()
  ])
  options.value = { ...emptyOptions(), ...(data || {}) }
  accounts.value = accountsData || []
}

const runRule = async (rule: AutomationRule) => {
  try {
    await runAutomationRule(rule.id)
    toast.success('自动联动已开始执行')
    await loadAll()
  } catch (error) {
    toast.error('执行失败: ' + getApiErrorMessage(error, '请稍后重试'))
  }
}

const setRuleEnabled = async (rule: AutomationRule, enabled: boolean) => {
  if ((rule.status === 'running') === enabled) return
  try {
    await toggleAutomationRule(rule.id)
    toast.success('状态已更新')
    await loadAll()
  } catch (error) {
    toast.error('状态更新失败: ' + getApiErrorMessage(error, '请稍后重试'))
  }
}

const deleteRule = async (rule: AutomationRule) => {
  try {
    await confirm({
      title: '删除自动联动',
      message: `确认删除「${rule.name}」？运行记录也会一并清理。`,
      confirmText: '删除',
      danger: true,
      icon: 'trash'
    })
    const target = findDustTarget(document.documentElement, `automation-rule-${rule.id}`)
    await removeWithDust({
      target,
      container: target?.closest('tbody') || null,
      remove: async () => {
        await deleteAutomationRule(rule.id)
        rules.value = rules.value.filter(item => item.id !== rule.id)
      }
    })
    toast.success('自动联动已删除')
    scheduleCenterRunningFlowSteps('auto')
  } catch (error) {
    if (!(error instanceof Error && error.message === 'Modal closed')) {
      toast.error('删除失败: ' + getApiErrorMessage(error, '请稍后重试'))
    }
  }
}

const setFlowViewportRef = (ruleId: number, el: Element | ComponentPublicInstance | null) => {
  const key = String(ruleId || '')
  if (!key) return
  if (el instanceof HTMLElement) {
    flowViewportRefs.set(key, el)
    scheduleCenterRunningFlowSteps('auto')
  } else {
    flowViewportRefs.delete(key)
  }
}

const centerRunningFlowSteps = (behavior: ScrollBehavior = 'smooth') => {
  rules.value.forEach(rule => {
    const el = flowViewportRefs.get(String(rule.id || ''))
    if (!el) return
    el.classList.remove('is-overflowing')
    if (el.scrollWidth > el.clientWidth + 1) el.classList.add('is-overflowing')
    if (!rule.is_running) {
      el.scrollLeft = 0
      return
    }
    const current = el.querySelector<HTMLElement>('.seg.running')
    if (!current) return
    const target = current.offsetLeft + current.offsetWidth / 2 - el.clientWidth / 2
    const maxScroll = Math.max(0, el.scrollWidth - el.clientWidth)
    el.scrollTo({
      left: Math.max(0, Math.min(maxScroll, target)),
      behavior
    })
  })
}

const scheduleCenterRunningFlowSteps = (behavior: ScrollBehavior = 'smooth') => {
  if (flowCenterFrame) {
    window.cancelAnimationFrame(flowCenterFrame)
    flowCenterFrame = null
  }
  if (flowCenterTimer) {
    window.clearTimeout(flowCenterTimer)
    flowCenterTimer = null
  }
  flowCenterFrame = window.requestAnimationFrame(async () => {
    flowCenterFrame = null
    await nextTick()
    centerRunningFlowSteps(behavior)
    flowCenterTimer = window.setTimeout(() => {
      flowCenterTimer = null
      centerRunningFlowSteps('auto')
    }, 120)
  })
}

const refreshAndCenterRunningFlowSteps = () => {
  if (viewMode.value !== 'list') return
  refreshRulesOnly()
  scheduleCenterRunningFlowSteps('auto')
}

const handleVisibilityChange = () => {
  if (document.visibilityState === 'visible') refreshAndCenterRunningFlowSteps()
}

const handleWindowResize = () => {
  if (viewMode.value === 'list') scheduleCenterRunningFlowSteps('auto')
}

const startPageActivity = () => {
  if (rulesRefreshTimer) return
  rulesRefreshTimer = window.setInterval(() => {
    if (viewMode.value === 'list') {
      refreshRulesOnly()
    }
  }, 5000)
  document.addEventListener('visibilitychange', handleVisibilityChange)
  window.addEventListener('focus', refreshAndCenterRunningFlowSteps)
  window.addEventListener('resize', handleWindowResize)
}

const stopPageActivity = () => {
  if (rulesRefreshTimer) clearInterval(rulesRefreshTimer)
  rulesRefreshTimer = null
  document.removeEventListener('visibilitychange', handleVisibilityChange)
  window.removeEventListener('focus', refreshAndCenterRunningFlowSteps)
  window.removeEventListener('resize', handleWindowResize)
}

onMounted(() => {
  loadAll()
  startPageActivity()
})

let activatedOnce = false

onActivated(() => {
  startPageActivity()
  if (activatedOnce) void Promise.all([refreshRulesOnly(), loadOptionsOnly()])
  activatedOnce = true
})

onDeactivated(stopPageActivity)

watch(runningFlowSignature, () => {
  scheduleCenterRunningFlowSteps()
}, { flush: 'post' })

watch(viewMode, mode => {
  if (mode === 'list') refreshAndCenterRunningFlowSteps()
}, { flush: 'post' })

onBeforeUnmount(() => {
  stopPageActivity()
  if (flowCenterFrame) cancelAnimationFrame(flowCenterFrame)
  if (flowCenterTimer) clearTimeout(flowCenterTimer)
  flowViewportRefs.clear()
})

const {
  actionDropIndex,
  actionIcon,
  actionLabel,
  actionNodeSub,
  actionNodeTitle,
  actionSortMode,
  applyConfig,
  backToList,
  canSave,
  cancelPicker,
  cancelTimePicker,
  closeConfig,
  configAction,
  configCanApply,
  configIsEmby,
  configIsFnos,
  configMode,
  configStrmRunModeOptions,
  configTitle,
  configVisible,
  confirmTimePicker,
  dragGhost,
  draggingActionIndex,
  editingRule,
  embyConfigOptions,
  embyLibrariesLoading,
  embyLibraryOptionsWithAll,
  ensureEmbyLibrariesLoaded,
  ensureFnosLibrariesLoaded,
  externalEventJsonExample,
  flowPreviewItems,
  fnosLibrariesLoading,
  fnosLibraryOptionsWithAll,
  fnosRefreshModeOptions,
  form,
  hasValidationError,
  offlineDownloadDirectoryLabel,
  offlineFolderPickerAccountId,
  offlineFolderPickerVisible,
  onEmbyConfigChange,
  onEmbyLibraryChange,
  onFnosLibraryChange,
  onStrmTaskChange,
  openActionConfigFromCard,
  openActionPicker,
  openBuilder,
  openOfflineFolderPicker,
  openTimePicker,
  openTriggerPicker,
  organizeTaskOptions,
  pickerGroups,
  pickerKind,
  pickerVisible,
  removeAction,
  saveRule,
  saving,
  selectOfflineDownloadDirectory,
  selectPickerItem,
  sortableActionItems,
  startActionPointerDrag,
  strmScrapeFailurePolicyOptions,
  strmScrapeTaskOptions,
  strmScrapeWriteModeOptions,
  strmTaskOptions,
  timePickerValue,
  timePickerVisible,
  toggleActionSortMode,
  triggerLabel,
  triggerNodeSub,
  triggerNodeTitle,
  triggerTime,
  validationOk,
  visibleSortableActionItems
} = useAutomationBuilder({
  viewMode,
  openingBuilder,
  options,
  accounts,
  loadAll,
  loadOptionsOnly
})

defineExpose({
  canOpenBuilder,
  openCreate: () => openBuilder(),
  openRuns: () => {
    runsDrawerVisible.value = true
  }
})</script>

<style scoped>
.automation-page {
  --panel: var(--surface);
  --soft: var(--surface-sunken);
  --line: var(--border);
  --line2: color-mix(in srgb, var(--border) 82%, var(--text-muted));
  --ink: var(--text);
  --muted: var(--text-muted);
  --muted2: color-mix(in srgb, var(--text-muted) 72%, transparent);
  --blue: var(--brand);
  --ok: var(--success);
  --warn: var(--warning);
  --bad: var(--danger);
  --shadow: var(--shadow-card);
  color: var(--ink);
}

</style>
