import { computed, onScopeDispose, reactive, ref, watch } from 'vue'
import type { Ref } from 'vue'
import {
  ACTION_GROUP_ORDER,
  UNKNOWN_ACTION,
  advancedScheduleLabel,
  conditionLabel,
  createActionDefinitions,
  formatDelay,
  isValidRiskPercent,
  triggerGroups,
  type AutomationActionDefinition
} from '../components/admin/automationDefinitions'
import { toast } from './useToast'
import { getApiErrorMessage } from '../api/client'
import {
  createAutomationRule,
  normalizeAutomationTriggerConfig,
  serializeAutomationTriggerConfig,
  updateAutomationRule,
  validateAutomationRule
} from '../api/automation'
import { fetchEmbyLibraries, type EmbyLibrary } from '../api/emby'
import { fetchFnosLibraries, type FnosLibrary } from '../api/fnos'
import type {
  AutomationAction,
  AutomationActionType,
  AutomationOptions,
  AutomationRule,
  AutomationRuleInput,
  AutomationTriggerConfig,
  AutomationTriggerType,
  AutomationValidationIssue,
  AutomationValidationResult
} from '../api/automation'
import type {
  AutomationActionDraft,
  AutomationDragGhost,
  AutomationFlowItem,
  AutomationForm,
  AutomationSortableActionItem
} from '../types/automation'
import type { Account } from '../api/types'
import type { TimeWindowWheelPayload } from './useTimeWindowSchedule'

export interface UseAutomationBuilderOptions {
  viewMode: Ref<'list' | 'builder'>
  openingBuilder: Ref<boolean>
  options: Ref<AutomationOptions>
  accounts: Ref<Account[]>
  loadAll: () => Promise<void>
  loadOptionsOnly: () => Promise<void>
}

interface PendingActionDrag {
  index: number
  startX: number
  startY: number
  offsetX: number
  offsetY: number
}

interface TriggerSnapshot {
  type: AutomationForm['trigger_type']
  config: AutomationTriggerConfig
}

interface OfflineDownloadDirectorySelection {
  accountId: number
  accountName: string
  parentId: string
  path: string
}

export function useAutomationBuilder({
  viewMode,
  openingBuilder,
  options,
  loadAll,
  loadOptionsOnly
}: UseAutomationBuilderOptions) {
  const saving = ref(false)

  const editingRule = ref<AutomationRule | null>(null)

  const embyLibraries = ref<EmbyLibrary[]>([])

  const embyLibrariesLoading = ref(false)

  const embyLibrariesLoaded = ref(false)

  const embyLibrariesConfigID = ref('')

  let embyLibrariesRequestSeq = 0

  const fnosLibraries = ref<FnosLibrary[]>([])

  const fnosLibrariesLoading = ref(false)

  const fnosLibrariesLoaded = ref(false)

  const validationIssues = ref<AutomationValidationIssue[]>([])

  const validationOk = ref(false)

  const timePickerVisible = ref(false)

  const timePickerValue = ref('03:00')

  const offlineFolderPickerVisible = ref(false)

  const pickerVisible = ref(false)

  const pickerKind = ref<'trigger' | 'action'>('trigger')

  const configVisible = ref(false)

  const configMode = ref<'trigger' | 'action'>('trigger')

  const configAction = ref<AutomationActionDraft | null>(null)
  let configActionIndex = -1
  let actionInsertIndex = 0

  const actionSortMode = ref(false)

  const draggingActionIndex = ref<number | null>(null)

  const actionDropIndex = ref<number | null>(null)

  const suppressActionClick = ref(false)

  const dragGhost = reactive<AutomationDragGhost>({
    visible: false,
    type: '',
    title: '',
    sub: '',
    x: 0,
    y: 0,
    width: 0
  })

  const normalizeEmbyActionParams = (params: Record<string, unknown>) => {
    const libraryId = String(params.library_id || '').trim()
    return {
      emby_id: String(params.emby_id || defaultEmbyConfig()?.id || ''),
      mode: libraryId ? 'library' : 'global',
      library_id: libraryId,
      library_name: libraryId ? String(params.library_name || '') : ''
    }
  }

  const canApplyEmbyAction = (action: AutomationActionDraft) => Boolean(findEmbyConfig(action?.params?.emby_id)?.emby_url) && (
    action?.params?.mode !== 'library' || Boolean(String(action?.params?.library_id || '').trim())
  )

  const embyScopedActionDefinition = {
    normalize: normalizeEmbyActionParams,
    canApply: canApplyEmbyAction
  }

  let validationTimer: number | null = null

  let validationSeq = 0

  let pendingActionDrag: PendingActionDrag | null = null

  const form = reactive<AutomationForm>({
    name: '',
    trigger_type: '',
    trigger_config: normalizeAutomationTriggerConfig(),
    status: 'running',
    actions: []
  })

  const ACTION_DEFINITIONS = createActionDefinitions({
    options,
    findTaskLabel: (...args) => findTaskLabel(...args),
    embyRefreshTargetLabel: (...args) => embyRefreshTargetLabel(...args),
    formatDelay,
    embyScopedActionDefinition
  })

  const actionDefinition = (type: string): AutomationActionDefinition => ACTION_DEFINITIONS[type as AutomationActionType] || UNKNOWN_ACTION

  const actionTypeOptions = Object.entries(ACTION_DEFINITIONS).map(([value, definition]) => ({
    value,
    label: definition.optionLabel,
    desc: definition.desc,
    icon: definition.icon,
    group: definition.group || 'other'
  }))

  const organizeTaskOptions = computed(() => options.value.organize_tasks.map(task => ({
    value: String(task.id),
    label: String(task.name || task.id)
  })))

  const actionGroups = computed(() => (
    ACTION_GROUP_ORDER
      .map(group => ({ ...group, items: actionTypeOptions.filter(item => item.group === group.id) }))
      .filter(group => group.items.length > 0)
  ))

  const pickerGroups = computed(() => pickerKind.value === 'trigger' ? triggerGroups : actionGroups.value)

  const strmTaskOptions = computed(() => options.value.strm_tasks.map(task => ({
    value: Number(task.id),
    label: `${task.name || task.id}${task.branch_check_enabled ? '（分支）' : ''}`
  })))

  const strmScrapeTaskOptions = computed(() => [
    { value: 0, label: '全部STRM任务' },
    ...strmTaskOptions.value
  ])

  const strmScrapeWriteModeOptions = [
    { value: 'missing_only', label: '仅补缺（推荐）' },
    { value: 'overwrite', label: '覆盖已有 nfo / 海报' }
  ]

  const strmScrapeFailurePolicyOptions = [
    { value: 'all_failed', label: '全部失败才中断（默认，推荐）' },
    { value: 'any_failed', label: '任一失败即中断' },
    { value: 'never', label: '失败也继续' }
  ]

  const fnosRefreshModeOptions = [
    { value: 1, label: '仅补充缺失的元数据（推荐）' },
    { value: 0, label: '替换所有元数据' }
  ]

  const embyConfigOptions = computed(() => (options.value.emby_configs || []).map(item => ({
    value: item.id,
    label: item.name
  })))

  const embyLibraryOptions = computed(() => embyLibraries.value.map(item => ({
    value: item.id,
    label: item.name
  })))

  const embyLibraryOptionsWithAll = computed(() => [
    { value: '', label: '全部媒体库' },
    ...embyLibraryOptions.value
  ])

  const fnosLibraryOptions = computed(() => fnosLibraries.value.map(item => ({ value: item.id, label: item.name })))

  const fnosLibraryOptionsWithAll = computed(() => [
    { value: '', label: '全部媒体库' },
    ...fnosLibraryOptions.value
  ])

  const sortableActionItems = computed<AutomationSortableActionItem[]>(() => (
    form.actions
      .map((action, index) => ({ action, index }))
      .filter(item => item.action)
  ))

  const visibleSortableActionItems = computed(() => (
    draggingActionIndex.value === null
      ? sortableActionItems.value
      : sortableActionItems.value.filter(item => item.index !== draggingActionIndex.value)
  ))

  const isActiveDropIndex = (index: number) => {
    if (draggingActionIndex.value === null || actionDropIndex.value !== index) return false
    return index !== draggingActionIndex.value + 1
  }

  const triggerTime = computed(() => (
    form.trigger_type === 'daily' || form.trigger_type === 'advanced'
      ? form.trigger_config.time
      : form.trigger_config.start_time
  ))

  const triggerNodeTitle = computed(() => {
    if (!form.trigger_type) return '添加触发条件'
    if (form.trigger_type === 'interval') {
      return form.trigger_config.start_time
        ? `${form.trigger_config.start_time} 起，每 ${form.trigger_config.interval_hours || 24} 小时`
        : '本次触发时间 + 间隔'
    }
    if (form.trigger_type === 'advanced') return advancedScheduleLabel(form.trigger_config)
    if (form.trigger_type === 'external_event') {
      return form.trigger_config.event ? `收到通知：${form.trigger_config.event}` : '第三方通知'
    }
    if (form.trigger_type === 'offline_download') {
      return triggerReady.value ? `离线下载完成：${offlineDownloadDirectoryLabel.value}` : '离线下载完成'
    }
    if (form.trigger_type === 'organize_completed') {
      return form.trigger_config.task_id
        ? `整理完成：${findTaskLabel('organize', form.trigger_config.task_id)}`
        : '整理完成'
    }
    if (form.trigger_type === 'strm_updated') return 'STRM 更新'
    return form.trigger_config.time ? `每天 ${form.trigger_config.time}` : '每天定时'
  })

  const triggerNodeSub = computed(() => (
    !form.trigger_type
      ? '时间 / 间隔触发'
      : form.trigger_type === 'interval'
      ? '从指定时间开始按间隔轮询执行'
      : form.trigger_type === 'advanced'
      ? '按选择的星期或日期自动启动联动'
      : form.trigger_type === 'external_event'
      ? externalEventSubtitle.value
      : form.trigger_type === 'offline_download'
      ? '任务目标位于所选目录或其子目录时触发'
      : form.trigger_type === 'organize_completed'
      ? `允许异常比例 ${form.trigger_config.max_risk_percent}%`
      : form.trigger_type === 'strm_updated'
      ? '任意 STRM 任务有新增或更新时触发'
      : '每天到点自动启动联动'
  ))

  const offlineDownloadDirectoryLabel = computed(() => {
    const path = String(form.trigger_config.path || '').trim()
    if (!path) return '请选择账号和目录'
    const accountName = String(form.trigger_config.account_name || '').trim() || '网盘'
    return `${accountName} · ${path}`
  })

  const offlineFolderPickerAccountId = computed(() => {
    const accountId = Number(form.trigger_config.account_id || 0)
    return accountId > 0 ? accountId : null
  })

  const externalEventSubtitle = computed(() => {
    const parts = ['外部程序发来同名通知时触发']
    if (form.trigger_config.source) parts.push(`来源：${form.trigger_config.source}`)
    return parts.join(' · ')
  })

  const externalEventNameForExample = computed(() => String(form.trigger_config.event || '').trim() || 'download_completed')

  const externalEventSourceForExample = computed(() => String(form.trigger_config.source || '').trim())

  const externalEventPayloadForExample = computed(() => {
    const payload: { event: string; message: string; source?: string } = {
      event: externalEventNameForExample.value,
      message: `${externalEventNameForExample.value}，请执行联动`
    }
    if (externalEventSourceForExample.value) {
      payload.source = externalEventSourceForExample.value
    }
    return payload
  })

  const externalEventJsonExample = computed(() => JSON.stringify(externalEventPayloadForExample.value, null, 2))

  const hasValidationError = computed(() => validationIssues.value.some(issue => issue.level === 'error'))

  const triggerReady = computed(() => {
    if (form.trigger_type === 'daily') return Boolean(form.trigger_config.time)
    if (form.trigger_type === 'interval') return Boolean(form.trigger_config.start_time) && Number(form.trigger_config.interval_hours || 0) > 0
    if (form.trigger_type === 'advanced') {
      const values = form.trigger_config.schedule_mode === 'monthly' ? form.trigger_config.month_days : form.trigger_config.weekdays
      return Boolean(form.trigger_config.time) && values.length > 0
    }
    if (form.trigger_type === 'external_event') return Boolean(String(form.trigger_config.event || '').trim())
    if (form.trigger_type === 'offline_download') {
      return Number(form.trigger_config.account_id || 0) > 0 && Boolean(String(form.trigger_config.path || '').trim())
    }
    if (form.trigger_type === 'organize_completed') {
      const { task_id, max_risk_percent } = form.trigger_config
      return organizeTaskOptions.value.some(task => task.value === task_id) &&
        isValidRiskPercent(max_risk_percent)
    }
    if (form.trigger_type === 'strm_updated') return true
    return false
  })

  const primaryActionReady = computed(() => Boolean(form.actions[0]))

  const canSave = computed(() => Boolean(form.name.trim() && triggerReady.value && primaryActionReady.value && !hasValidationError.value))

  const configCanApply = computed(() => {
    if (configMode.value === 'trigger') return triggerReady.value
    const action = configAction.value
    return !!action && actionDefinition(action.type).canApply(action)
  })

  const configTitle = computed(() => {
    if (configMode.value === 'trigger') {
      if (form.trigger_type === 'daily') return '每天定时'
      if (form.trigger_type === 'advanced') return '高级定时'
      if (form.trigger_type === 'external_event') return '第三方通知'
      if (form.trigger_type === 'offline_download') return '离线下载完成'
      if (form.trigger_type === 'organize_completed') return '整理完成'
      return '本次触发时间 + 间隔'
    }
    return configAction.value ? actionLabel(configAction.value) : '配置动作'
  })

  const configStrmRunModeOptions = computed(() => configAction.value ? getStrmRunModeOptions(configAction.value) : [])

  const configIsEmby = computed(() => isEmbyScopedAction(configAction.value))

  const configIsFnos = computed(() => isFnosAction(configAction.value))

  const issueForAction = (actionIndex: number) => (
    validationIssues.value.find(issue => Number(issue.action_index) === Number(actionIndex)) || null
  )

  const triggerPreviewKind = computed(() => (
    triggerGroups.find(group => group.items.some(item => item.value === form.trigger_type))?.name || ''
  ))

  const flowPreviewItems = computed<AutomationFlowItem[]>(() => {
    const items: AutomationFlowItem[] = []
    if (form.trigger_type) {
      items.push({
        type: 'trigger',
        order: 1,
        title: triggerNodeTitle.value,
        meta: triggerReady.value ? triggerPreviewKind.value : '等待设置时间',
        condition: '',
        issue: null
      })
    }
    if (!form.actions[0] && sortableActionItems.value.length > 0) {
      items.push({
        type: 'action',
        actionIndex: 0,
        order: items.length + 1,
        title: '请选择要执行的任务',
        meta: '',
        condition: '',
        issue: {
          level: 'error',
          message: '缺少执行动作，保存前需要重新选择一个任务'
        }
      })
    }
    form.actions.forEach((action, index) => {
      if (!action) return
      items.push({
        type: 'action',
        actionIndex: index,
        order: items.length + 1,
        title: actionLabel(action),
        meta: previewActionMeta(action),
        condition: conditionLabel(action.condition, index),
        issue: issueForAction(index)
      })
    })
    const unplacedIssue = validationIssues.value.find(issue => issue.level === 'error' && issue.action_index === undefined)
    if (unplacedIssue && items.length > 0) {
      items[items.length - 1].issue = items[items.length - 1].issue || unplacedIssue
    }
    return items
  })

  const resetForm = () => {
    form.name = ''
    form.trigger_type = ''
    form.trigger_config = normalizeAutomationTriggerConfig()
    form.status = 'running'
    form.actions = []
    embyLibrariesRequestSeq += 1
    embyLibraries.value = []
    embyLibrariesLoading.value = false
    embyLibrariesLoaded.value = false
    embyLibrariesConfigID.value = ''
    fnosLibraries.value = []
    fnosLibrariesLoaded.value = false
    validationIssues.value = []
    validationOk.value = false
    actionSortMode.value = false
    cancelActionPointerDrag()
  }

  const openBuilder = async (rule: AutomationRule | null = null) => {
    if (viewMode.value === 'builder' || openingBuilder.value) return
    openingBuilder.value = true
    try {
      await loadOptionsOnly()
    } catch (error) {
      toast.error('加载联动选项失败: ' + getApiErrorMessage(error, '请稍后重试'))
      return
    } finally {
      openingBuilder.value = false
    }
    editingRule.value = rule
    resetForm()
    if (rule) {
      form.name = rule.name || ''
      form.trigger_type = rule.trigger_type === 'webhook' ? 'external_event' : (rule.trigger_type || '')
      form.trigger_config = normalizeAutomationTriggerConfig(rule.trigger_config)
      form.status = rule.status || 'running'
      form.actions = normalizeActions(rule.actions || [])
    }
    form.actions.forEach(action => ensureStrmRunMode(action))
    normalizeActionConditions()
    scheduleValidation()
    viewMode.value = 'builder'
  }

  const backToList = async () => {
    viewMode.value = 'list'
    editingRule.value = null
    resetForm()
    await loadAll()
  }

  const setTriggerType = (type: AutomationForm['trigger_type']) => {
    form.trigger_type = type
    if (type === 'daily') {
      form.trigger_config.start_time = ''
    } else if (type === 'advanced') {
      form.trigger_config.start_time = ''
    } else if (type === 'interval') {
      form.trigger_config.time = ''
    } else if (type === 'external_event') {
      form.trigger_config.time = ''
      form.trigger_config.start_time = ''
    } else if (type === 'offline_download' || type === 'organize_completed') {
      form.trigger_config.time = ''
      form.trigger_config.start_time = ''
    }
  }

  const openOfflineFolderPicker = () => {
    offlineFolderPickerVisible.value = true
  }

  const selectOfflineDownloadDirectory = (selection: OfflineDownloadDirectorySelection) => {
    form.trigger_config.account_id = Number(selection.accountId || 0)
    form.trigger_config.account_name = String(selection.accountName || '')
    form.trigger_config.parent_id = String(selection.parentId || '')
    form.trigger_config.path = String(selection.path || '/')
    offlineFolderPickerVisible.value = false
  }

  // 触发器未确认前不落地：进入选择/配置前快照，确认才提交，取消则还原（与执行动作的待确认机制对齐）
  let triggerSnapshot: TriggerSnapshot | null = null

  const snapshotTrigger = () => {
    triggerSnapshot = { type: form.trigger_type, config: { ...form.trigger_config } }
  }

  const restoreTrigger = () => {
    if (!triggerSnapshot) return
    form.trigger_type = triggerSnapshot.type
    form.trigger_config = { ...triggerSnapshot.config }
    triggerSnapshot = null
  }

  const commitTrigger = () => { triggerSnapshot = null }

  const openTriggerPicker = () => {
    snapshotTrigger()
    pickerKind.value = 'trigger'
    pickerVisible.value = true
  }

  const openActionPicker = (insertIndex = form.actions.length) => {
    actionInsertIndex = Math.max(0, Math.min(Number(insertIndex) || 0, form.actions.length))
    pickerKind.value = 'action'
    pickerVisible.value = true
  }

  // 取消选择（X）：触发器选择被放弃时还原，不落地任何条件
  const cancelPicker = () => {
    const wasTrigger = pickerKind.value === 'trigger'
    pickerVisible.value = false
    if (wasTrigger) restoreTrigger()
  }

  const openActionConfig = (action: AutomationActionDraft, index = -1) => {
    configMode.value = 'action'
    configActionIndex = index
    configAction.value = action
    ensureStrmRunMode(action)
    if (isEmbyScopedAction(action)) {
      normalizeEmbyScopedAction(action)
      void ensureEmbyLibrariesLoaded()
    }
    if (isFnosAction(action)) void ensureFnosLibrariesLoaded()
    configVisible.value = true
  }

  const closeConfig = () => {
    // 触发器配置未确认就关闭：还原到打开前的状态（commitTrigger 后 snapshot 已清空，此处为安全兜底）
    if (configMode.value === 'trigger') restoreTrigger()
    configVisible.value = false
    embyLibrariesRequestSeq += 1
    embyLibrariesLoading.value = false
    configAction.value = null
  }

  const chooseTrigger = (type: AutomationForm['trigger_type']) => {
    setTriggerType(type)
    pickerVisible.value = false
    if (type === 'daily') {
      openTimePicker()
      return
    }
    if (type === 'strm_updated') {
      commitTrigger()
      scheduleValidation()
      return
    }
    configMode.value = 'trigger'
    configVisible.value = true
  }

  const insertAction = (action: AutomationActionDraft) => {
    form.actions.splice(actionInsertIndex, 0, action)
    normalizeActionConditions()
  }

  const chooseAction = (type: AutomationActionType) => {
    const action = createAction(type)
    pickerVisible.value = false
    if (type !== 'cache_clear') return openActionConfig(action)
    insertAction(action)
    scheduleValidation()
  }

  const selectPickerItem = (value: string) => {
    if (pickerKind.value === 'trigger') chooseTrigger(value as AutomationForm['trigger_type'])
    else chooseAction(value as AutomationActionType)
  }

  const openActionConfigFromCard = (index: number) => {
    if (suppressActionClick.value || draggingActionIndex.value !== null) return
    const action = form.actions[index]
    if (!action || action.type === 'cache_clear') return
    openActionConfig({ ...action, params: { ...action.params } }, index)
  }

  const toggleActionSortMode = () => {
    actionSortMode.value = !actionSortMode.value
    if (!actionSortMode.value) cancelActionPointerDrag()
  }

  const startActionPointerDrag = (index: number, event: PointerEvent) => {
    if (!actionSortMode.value || sortableActionItems.value.length <= 1) return
    if (event.pointerType === 'mouse' && event.button !== 0) return
    if (event.target instanceof Element && event.target.closest('button, input, textarea, select, .node-del')) return
    const action = form.actions[index]
    if (!action) return
    const rect = event.currentTarget instanceof HTMLElement ? event.currentTarget.getBoundingClientRect() : null
    pendingActionDrag = {
      index,
      startX: event.clientX,
      startY: event.clientY,
      offsetX: rect ? event.clientX - rect.left : 18,
      offsetY: rect ? event.clientY - rect.top : 18
    }
    dragGhost.type = action.type
    dragGhost.title = actionNodeTitle(action)
    dragGhost.sub = actionNodeSub(action)
    dragGhost.width = rect?.width || 520
    dragGhost.x = rect?.left || event.clientX
    dragGhost.y = rect?.top || event.clientY
    dragGhost.visible = false
    document.addEventListener('pointermove', handleActionPointerMove)
    document.addEventListener('pointerup', finishActionPointerDrag, { once: true })
    document.addEventListener('pointercancel', cancelActionPointerDrag, { once: true })
  }

  const updateDragGhostPosition = (event: PointerEvent) => {
    if (!pendingActionDrag) return
    dragGhost.x = event.clientX - pendingActionDrag.offsetX
    dragGhost.y = event.clientY - pendingActionDrag.offsetY
  }

  const showActionDragGhost = (event: PointerEvent) => {
    updateDragGhostPosition(event)
    dragGhost.visible = true
  }

  const hideActionDragGhost = () => {
    dragGhost.visible = false
    dragGhost.type = ''
    dragGhost.title = ''
    dragGhost.sub = ''
    dragGhost.width = 0
    dragGhost.x = 0
    dragGhost.y = 0
  }

  const handleActionPointerMove = (event: PointerEvent) => {
    if (!pendingActionDrag) return
    const dx = Math.abs(event.clientX - pendingActionDrag.startX)
    const dy = Math.abs(event.clientY - pendingActionDrag.startY)
    if (draggingActionIndex.value === null) {
      if (dx < 4 && dy < 4) return
      draggingActionIndex.value = pendingActionDrag.index
      actionDropIndex.value = pendingActionDrag.index
      suppressActionClick.value = true
      showActionDragGhost(event)
      document.body.classList.add('automation-action-dragging')
    }
    event.preventDefault()
    updateDragGhostPosition(event)
    updateActionDropFromPoint(event.clientX, event.clientY)
  }

  const updateActionDropFromPoint = (clientX: number, clientY: number) => {
    const dropEl = document.elementFromPoint(clientX, clientY)?.closest?.('[data-action-drop-index]')
    if (dropEl instanceof HTMLElement && dropEl.dataset.actionDropIndex !== undefined) {
      actionDropIndex.value = Math.max(0, Math.min(Number(dropEl.dataset.actionDropIndex) || 0, form.actions.length))
      return
    }

    const actionEls = Array.from(document.querySelectorAll<HTMLElement>('.automation-builder-frame [data-action-index]'))
    let target = form.actions.length
    for (const el of actionEls) {
      const rect = el.getBoundingClientRect()
      const index = Number(el.dataset.actionIndex)
      if (clientY < rect.top + rect.height / 2) {
        target = index
        break
      }
    }
    actionDropIndex.value = Math.max(0, Math.min(target, form.actions.length))
  }

  const dropActionAt = (insertIndex: number) => {
    if (draggingActionIndex.value === null) return
    const fromIndex = draggingActionIndex.value
    const targetIndex = Math.max(0, Math.min(Number(insertIndex) || 0, form.actions.length))
    if (targetIndex === fromIndex || targetIndex === fromIndex + 1) {
      endActionDrag()
      return
    }
    const moved = form.actions.splice(fromIndex, 1)[0]
    if (!moved) {
      endActionDrag()
      return
    }
    const normalizedTarget = fromIndex < targetIndex ? targetIndex - 1 : targetIndex
    form.actions.splice(normalizedTarget, 0, moved)
    normalizeActionConditions()
    scheduleValidation()
    endActionDrag()
  }

  const endActionDrag = () => {
    pendingActionDrag = null
    draggingActionIndex.value = null
    actionDropIndex.value = null
    hideActionDragGhost()
    document.removeEventListener('pointermove', handleActionPointerMove)
    document.removeEventListener('pointerup', finishActionPointerDrag)
    document.removeEventListener('pointercancel', cancelActionPointerDrag)
    document.body.classList.remove('automation-action-dragging')
    if (suppressActionClick.value) {
      window.setTimeout(() => {
        suppressActionClick.value = false
      }, 0)
    }
  }

  const finishActionPointerDrag = () => {
    if (draggingActionIndex.value !== null) {
      dropActionAt(actionDropIndex.value ?? draggingActionIndex.value)
      return
    }
    endActionDrag()
  }

  const cancelActionPointerDrag = () => {
    endActionDrag()
  }

  const applyConfig = () => {
    if (!configCanApply.value) {
      if (configMode.value === 'trigger' && form.trigger_type === 'external_event') {
        toast.warning('请输入通知名称')
      } else if (configMode.value === 'trigger' && form.trigger_type === 'offline_download') {
        toast.warning('请选择离线下载监控目录')
      } else if (configMode.value === 'trigger' && form.trigger_type === 'organize_completed') {
        toast.warning('请选择整理任务，并填写 0 到 100 的异常比例')
      } else if (configMode.value === 'trigger' && form.trigger_type === 'advanced') {
        toast.warning('请选择执行周期和触发时间')
      } else if (configMode.value === 'action') {
        toast.warning('请完善动作配置')
      }
      return
    }
    const action = configAction.value
    if (action) {
      ensureStrmRunMode(action)
      if (isEmbyScopedAction(action)) normalizeEmbyScopedAction(action)
      if (isFnosAction(action)) onFnosLibraryChange(action, action.params.library_id)
      if (configActionIndex < 0) insertAction(action)
      else form.actions[configActionIndex] = action
    } else {
      commitTrigger()
    }
    scheduleValidation()
    closeConfig()
  }

  const openTimePicker = () => {
    timePickerValue.value = triggerTime.value || '00:00'
    timePickerVisible.value = true
  }

  const confirmTimePicker = (payload: TimeWindowWheelPayload) => {
    const value = payload?.startTime || '00:00'
    if (form.trigger_type === 'daily' || form.trigger_type === 'advanced') {
      form.trigger_config.time = value
    } else {
      form.trigger_config.start_time = value
    }
    timePickerVisible.value = false
    // 每天定时是直接经时间选择器确认的（无配置弹窗），此处即提交
    if (!configVisible.value) {
      commitTrigger()
      scheduleValidation()
    }
  }

  // 取消时间选择：若是“每天定时”的直接选择（未经配置弹窗），放弃则还原触发器
  const cancelTimePicker = () => {
    timePickerVisible.value = false
    if (!configVisible.value) restoreTrigger()
  }

  const findStrmTask = (taskId: unknown) => (
    options.value.strm_tasks.find(task => Number(task.id) === Number(taskId)) || null
  )

  const getStrmRunModeOptions = (action: AutomationActionDraft | null) => {
    const modes = [
      { value: 'full', label: '完整扫描' }
    ]
    const task = action ? findStrmTask(action.params.task_id) : null
    if (task?.branch_check_enabled) {
      modes.push({ value: 'branch', label: '分支执行' })
    }
    return modes
  }

  const ensureStrmRunMode = (action: AutomationActionDraft | null) => {
    if (!action || action.type !== 'strm') return
    const task = findStrmTask(action.params.task_id)
    if (!action.params.run_mode || action.params.run_mode === 'auto') {
      action.params.run_mode = 'full'
    }
    if (action.params.run_mode === 'branch' && !task?.branch_check_enabled) {
      action.params.run_mode = 'full'
    }
  }

  const onStrmTaskChange = (action: AutomationActionDraft, taskId: unknown) => {
    action.params.task_id = Number(taskId)
    ensureStrmRunMode(action)
  }

  const findEmbyLibraryName = (libraryId: unknown, embyId: unknown) => (
    String(embyId || '') === embyLibrariesConfigID.value
      ? embyLibraries.value.find(item => String(item.id) === String(libraryId))?.name || ''
      : ''
  )

  const defaultEmbyConfig = () => (
    (options.value.emby_configs || [])[0] || null
  )

  const findEmbyConfig = (embyId: unknown) => (
    (options.value.emby_configs || []).find(item => String(item.id) === String(embyId)) || null
  )

  const isEmbyScopedAction = (action: AutomationActionDraft | null | undefined): action is AutomationActionDraft => (
    ['emby_refresh', 'emby_complete_media_info'].includes(action?.type || '')
  )

  const normalizeEmbyScopedAction = (action: AutomationActionDraft | null) => {
    if (!isEmbyScopedAction(action)) return
    if (!findEmbyConfig(action.params.emby_id)) action.params.emby_id = defaultEmbyConfig()?.id || ''
    action.params.library_id = String(action.params.library_id || '').trim()
    action.params.mode = action.params.library_id ? 'library' : 'global'
    if (!action.params.library_id) {
      action.params.library_id = ''
      action.params.library_name = ''
      return
    }
    action.params.library_name = findEmbyLibraryName(action.params.library_id, action.params.emby_id) || String(action.params.library_name || '').trim()
  }

  const ensureEmbyLibrariesLoaded = async (force = false) => {
    const action = configAction.value
    const embyId = String(action?.params?.emby_id || '').trim()
    if (embyLibrariesConfigID.value !== embyId) {
      // 另一个动作/配置留下的库列表不能继续给当前动作选择；同时作废仍在返回的旧请求。
      embyLibrariesRequestSeq += 1
      embyLibrariesLoading.value = false
      embyLibraries.value = []
      embyLibrariesLoaded.value = false
      embyLibrariesConfigID.value = ''
    }
    if (!findEmbyConfig(embyId)?.emby_url) return
    if (embyLibrariesLoaded.value && embyLibrariesConfigID.value === embyId && !force) return
    const requestSeq = ++embyLibrariesRequestSeq
    embyLibrariesLoading.value = true
    try {
      const libraries = await fetchEmbyLibraries(embyId)
      if (requestSeq !== embyLibrariesRequestSeq) return
      if (!isEmbyScopedAction(configAction.value) || String(configAction.value?.params?.emby_id || '').trim() !== embyId) return
      embyLibraries.value = libraries
      embyLibrariesLoaded.value = true
      embyLibrariesConfigID.value = embyId
    } catch (error) {
      if (requestSeq !== embyLibrariesRequestSeq) return
      embyLibraries.value = []
      embyLibrariesLoaded.value = false
      embyLibrariesConfigID.value = ''
      if (force || !embyLibrariesLoaded.value) {
        toast.error('加载 Emby/Jellyfin 媒体库失败: ' + getApiErrorMessage(error, '请检查 Emby/Jellyfin 配置'))
      }
    } finally {
      if (requestSeq === embyLibrariesRequestSeq) embyLibrariesLoading.value = false
    }
  }

  const onEmbyConfigChange = (action: AutomationActionDraft, embyId: unknown) => {
    if (!isEmbyScopedAction(action)) return
    action.params.emby_id = String(embyId || '')
    action.params.library_id = ''
    action.params.library_name = ''
    action.params.mode = 'global'
    embyLibrariesRequestSeq += 1
    embyLibrariesLoading.value = false
    embyLibraries.value = []
    embyLibrariesLoaded.value = false
    embyLibrariesConfigID.value = ''
    void ensureEmbyLibrariesLoaded()
  }

  const onEmbyLibraryChange = (action: AutomationActionDraft, libraryId: unknown) => {
    if (!isEmbyScopedAction(action)) return
    action.params.library_id = String(libraryId || '').trim()
    action.params.mode = action.params.library_id ? 'library' : 'global'
    action.params.library_name = findEmbyLibraryName(action.params.library_id, action.params.emby_id)
  }

  const isFnosAction = (action: AutomationActionDraft | null | undefined): action is AutomationActionDraft => (
    ['fnos_scan', 'fnos_refresh_metadata', 'fnos_complete_media_info'].includes(action?.type || '')
  )

  const ensureFnosLibrariesLoaded = async (force = false) => {
    if (!options.value.fnos_management_ready || fnosLibrariesLoading.value || (fnosLibrariesLoaded.value && !force)) return
    fnosLibrariesLoading.value = true
    try {
      fnosLibraries.value = await fetchFnosLibraries()
      fnosLibrariesLoaded.value = true
    } catch (error) {
      toast.error('加载飞牛影视媒体库失败: ' + getApiErrorMessage(error, '请检查管理权限配置'))
    } finally {
      fnosLibrariesLoading.value = false
    }
  }

  const onFnosLibraryChange = (action: AutomationActionDraft, libraryId: unknown) => {
    if (!isFnosAction(action)) return
    action.params.library_id = String(libraryId || '')
    if (!action.params.library_id) {
      action.params.library_name = '全部媒体库'
      return
    }
    action.params.library_name = fnosLibraries.value.find(item => String(item.id) === action.params.library_id)?.name || String(action.params.library_name || '')
  }

  const normalizeActions = (actions: AutomationAction[]): AutomationActionDraft[] => actions.map((action, index) => ({
    id: action.id || `${Date.now()}-${index}`,
    type: action.type,
    name: action.name || '',
    condition: index === 0 ? 'always' : (action.condition || 'prev_success'),
    params: normalizeParams(action.type, action.params || {})
  }))

  const normalizeParams = (type: AutomationActionType, params: Record<string, unknown> = {}): Record<string, unknown> => actionDefinition(type).normalize(params)

  const createAction = (type: AutomationActionType): AutomationActionDraft => ({
    id: `${Date.now()}-${Math.random().toString(16).slice(2)}`,
    type,
    name: '',
    condition: form.actions.length === 0 ? 'always' : 'prev_success',
    params: normalizeParams(type)
  })

  const removeAction = (index: number) => {
    form.actions.splice(index, 1)
    if (sortableActionItems.value.length <= 1) {
      actionSortMode.value = false
    }
    normalizeActionConditions()
    scheduleValidation()
  }

  const normalizeActionConditions = () => {
    // 首步无条件执行，其余步骤保留有效条件，缺失或非法时回落 prev_success。
    form.actions.forEach((action, index) => {
      if (!action) return
      if (index === 0) {
        action.condition = 'always'
      } else if (!['prev_success', 'prev_failed', 'always'].includes(action.condition)) {
        action.condition = 'prev_success'
      }
    })
  }

  const buildPayload = (): AutomationRuleInput => ({
    name: form.name.trim(),
    trigger_type: (form.trigger_type === 'external_event' ? 'webhook' : form.trigger_type) as AutomationTriggerType,
    trigger_config: serializeAutomationTriggerConfig(form.trigger_config, form.trigger_type),
    status: form.status,
    actions: form.actions.filter(Boolean).map((action, index) => ({
      id: action.id,
      type: action.type,
      name: action.name || '',
      condition: index === 0 ? 'always' : action.condition,
      params: normalizeParams(action.type, action.params)
    }))
  })

  const applyValidationResult = (response: AutomationValidationResult | null | undefined) => {
    validationIssues.value = response?.issues || []
    validationOk.value = response?.ok === true
  }

  const runRealtimeValidation = async () => {
    if (form.actions.filter(Boolean).length === 0) {
      validationIssues.value = []
      validationOk.value = false
      return
    }
    const seq = ++validationSeq
    try {
      const payload = buildPayload()
      const response = await validateAutomationRule(payload.actions, payload.trigger_type, payload.trigger_config)
      if (seq !== validationSeq) return
      applyValidationResult(response)
    } catch (error) {
      if (seq !== validationSeq) return
      validationIssues.value = [{ level: 'error', message: getApiErrorMessage(error, '联动性检查失败') }]
      validationOk.value = false
    }
  }

  const scheduleValidation = () => {
    if (validationTimer) clearTimeout(validationTimer)
    validationTimer = window.setTimeout(runRealtimeValidation, 350)
  }

  const saveRule = async () => {
    if (!form.name.trim()) {
      toast.warning('请输入联动名称')
      return
    }
    if (!triggerReady.value) {
      toast.warning('请完善触发条件')
      return
    }
    if (!form.actions[0]) {
      toast.warning('请先选择执行动作')
      return
    }
    saving.value = true
    try {
      const payload = buildPayload()
      const validateRes = await validateAutomationRule(payload.actions, payload.trigger_type, payload.trigger_config)
      applyValidationResult(validateRes)
      if (validateRes?.ok === false) {
        toast.error('当前联动不可保存，请检查联动条件')
        return
      }
      if (editingRule.value) {
        await updateAutomationRule(editingRule.value.id, payload)
      } else {
        await createAutomationRule(payload)
      }
      toast.success('自动联动已保存')
      await backToList()
    } catch (error) {
      toast.error('保存失败: ' + getApiErrorMessage(error, '请稍后重试'))
    } finally {
      saving.value = false
    }
  }

  const embyDisplayLabel = (action: AutomationActionDraft | null | undefined) => {
    const config = findEmbyConfig(action?.params?.emby_id) || defaultEmbyConfig()
    return config?.name || '未选择 Emby/Jellyfin'
  }

  const embyRefreshTargetLabel = (action: AutomationActionDraft | null | undefined) => {
    const embyName = embyDisplayLabel(action)
    const libraryId = String(action?.params?.library_id || '').trim()
    if (libraryId) {
      const libraryName = findEmbyLibraryName(libraryId, action?.params?.emby_id) || String(action?.params?.library_name || '').trim() || '未选择媒体库'
      return `${embyName} · ${libraryName}`
    }
    return `${embyName} · 全部媒体库`
  }

  const findTaskLabel = (type: string, id: unknown) => {
    if (!id) return '未选择'
    if (type === 'organize') {
      return options.value.organize_tasks.find(task => String(task.id) === String(id))?.name || '整理任务'
    }
    if (type === 'strm') {
      return options.value.strm_tasks.find(task => Number(task.id) === Number(id))?.name || 'STRM任务'
    }
    return ''
  }

  const triggerLabel = (rule: AutomationRule) => {
    const config = rule.trigger_config || {}
    const triggerType: string = rule.trigger_type
    if (rule.trigger_type === 'interval') {
      return `${config.start_time || '00:00'} 起，每 ${config.interval_hours || 24} 小时`
    }
    if (rule.trigger_type === 'advanced') return advancedScheduleLabel(config)
    if (triggerType === 'external_event' || triggerType === 'webhook') {
      return `收到通知：${config.event || '-'}`
    }
    if (rule.trigger_type === 'offline_download') {
      const accountName = String(config.account_name || '').trim() || '网盘'
      return `离线下载完成：${accountName} · ${config.path || '/'}`
    }
    if (rule.trigger_type === 'organize_completed') {
      return `整理完成：${findTaskLabel('organize', config.task_id)}`
    }
    if (rule.trigger_type === 'strm_updated') return 'STRM 更新'
    return `每天 ${config.time || '00:00'}`
  }

  const actionLabel = (action: AutomationActionDraft) => actionDefinition(action.type).label

  const actionIcon = (type: string) => actionDefinition(type).icon

  const actionNodeTitle = (action: AutomationActionDraft) => actionDefinition(action.type).nodeTitle(action)

  const actionNodeSub = (action: AutomationActionDraft) => actionDefinition(action.type).desc

  const previewActionMeta = (action: AutomationActionDraft) => {
    const params = action.params || {}
    if (action.type === 'organize') return findTaskLabel('organize', params.task_id)
    if (action.type === 'strm') return findTaskLabel('strm', params.task_id)
    if (action.type === 'strm_scrape') {
      const task = Number(params.task_id) > 0 ? findTaskLabel('strm', params.task_id) : '全部STRM任务'
      return `${task} · ${params.write_mode === 'overwrite' ? '覆盖已有' : '仅补缺'}`
    }
    if (action.type === 'delay') return `等待 ${formatDelay(params.seconds)}`
    if (action.type === 'emby_refresh' || action.type === 'emby_complete_media_info') return embyRefreshTargetLabel(action)
    if (action.type === 'fnos_scan' || action.type === 'fnos_refresh_metadata' || action.type === 'fnos_complete_media_info') {
      return params.library_name || '未选择'
    }
    if (action.type === 'cache_clear') return '清理目录缓存'
    return ''
  }

  watch(() => form.actions, () => {
    scheduleValidation()
  }, { deep: true })

  onScopeDispose(() => {
    if (validationTimer) clearTimeout(validationTimer)
    validationTimer = null
    cancelActionPointerDrag()
  })

  return {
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
    isActiveDropIndex,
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
  }
}
