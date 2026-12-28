import type { Ref } from "vue";
import type { AutomationActionType, AutomationOptions, AutomationTriggerConfig } from "@/api/automation";
import type { AutomationActionDraft, AutomationChoiceItem } from "@/types/automation";

export type AutomationActionGroupId = "media" | "organize" | "flow" | "other";

export function isValidRiskPercent(value: number): boolean {
    return Number.isInteger(value) && value >= 0 && value <= 100
}

export interface AutomationActionDefinition {
    group?: AutomationActionGroupId;
    label: string;
    optionLabel: string;
    icon: string;
    desc: string;
    normalize: (params: Record<string, unknown>) => Record<string, unknown>;
    canApply: (action: AutomationActionDraft) => boolean;
    nodeTitle: (action: AutomationActionDraft) => string;
    previewTitle: (action: AutomationActionDraft) => string;
}

interface TriggerGroup {
    name: string;
    items: AutomationChoiceItem[];
}

export interface AutomationActionDefinitionFactoryOptions {
    options: Ref<AutomationOptions>;
    findTaskLabel: (kind: string, id: unknown) => string;
    embyRefreshTargetLabel: (action: AutomationActionDraft) => string;
    formatDelay: (seconds: unknown) => string;
    embyScopedActionDefinition: Pick<AutomationActionDefinition, "normalize" | "canApply">;
}

// 自动联动的动作/触发定义。依赖运行时数据的能力通过工厂注入。
export const triggerGroups: TriggerGroup[] = [
    {
      name: '时间触发',
      items: [
        { value: 'daily', label: '每天定时', icon: 'clock', desc: '每天在指定时间自动启动联动' },
        { value: 'interval', label: '时间 + 间隔', icon: 'rotate', desc: '从指定时间开始，按小时周期循环执行' },
        { value: 'advanced', label: '高级定时', icon: 'clock-rotate-left', desc: '按每周星期或每月日期，在指定时间执行' }
      ]
    },
    {
      name: '事件触发',
      items: [
        { value: 'external_event', label: '第三方通知', icon: 'plug', desc: '外部程序调用 Webhook 接口时触发' },
        { value: 'offline_download', label: '离线下载完成', icon: 'cloud-arrow-down', desc: '指定目录或其子目录中的离线任务完成后触发' },
        { value: 'organize_completed', label: '整理完成', icon: 'folder-tree', desc: '手动完成指定整理任务且结果达标后触发' },
        { value: 'strm_updated', label: 'STRM 更新', icon: 'rotate', desc: '任意 STRM 任务完成且有新增或更新时触发' }
      ]
    }
  ]

export const UNKNOWN_ACTION = {
    label: '未知动作',
    optionLabel: '未知动作',
    icon: 'circle',
    desc: '',
    normalize: () => ({}),
    canApply: () => true,
    nodeTitle: () => '未知动作',
    previewTitle: () => '未知动作'
  }

  // 动作分组：新增动作时在 ACTION_DEFINITIONS 里标 group，未标的一律落入「其他」

export const ACTION_GROUP_ORDER: { id: AutomationActionGroupId; name: string }[] = [
    { id: 'media', name: '媒体库' },
    { id: 'organize', name: '文件整理' },
    { id: 'flow', name: '流程控制' },
    { id: 'other', name: '其他' }
  ]

export function createActionDefinitions({
    options,
    findTaskLabel,
    embyRefreshTargetLabel,
    formatDelay,
    embyScopedActionDefinition,
}: AutomationActionDefinitionFactoryOptions): Record<AutomationActionType, AutomationActionDefinition> {
  return {
    cache_clear: {
      group: 'organize',
      label: '刷新目录',
      optionLabel: '刷新目录',
      icon: 'broom',
      desc: '清理后续任务涉及账号的全部目录缓存',
      normalize: () => ({}),
      canApply: () => true,
      nodeTitle: () => '刷新目录',
      previewTitle: () => '刷新目录'
    },
    organize: {
      group: 'organize',
      label: '整理任务',
      optionLabel: '执行整理任务',
      icon: 'folder-tree',
      desc: '生成计划并执行整理，结果会经过质量门槛判断',
      normalize: params => ({
        task_id: params.task_id ? String(params.task_id) : '',
        max_risk_percent: Number(params.max_risk_percent ?? 30)
      }),
      canApply: action => Boolean(String(action.params.task_id || '').trim()) && isValidRiskPercent(action.params.max_risk_percent),
      nodeTitle: action => `整理「${findTaskLabel('organize', action.params.task_id)}」`,
      previewTitle: action => `整理任务[${findTaskLabel('organize', action.params.task_id)}]`
    },
    strm: {
      group: 'media',
      label: 'STRM任务',
      optionLabel: '执行STRM任务',
      icon: 'film',
      desc: '触发已有 STRM 任务，扫描范围遵循任务自身配置',
      normalize: params => ({
        task_id: params.task_id ? Number(params.task_id) : '',
        run_mode: params.run_mode && params.run_mode !== 'auto' ? params.run_mode : 'full'
      }),
      canApply: action => Number(action.params.task_id || 0) > 0,
      nodeTitle: action => `STRM「${findTaskLabel('strm', action.params.task_id)}」`,
      previewTitle: action => `执行STRM任务[${findTaskLabel('strm', action.params.task_id)}]`
    },
    strm_scrape: {
      group: 'media',
      label: '生成本地STRM元数据',
      optionLabel: '生成本地STRM元数据',
      icon: 'images',
      desc: '对 STRM 任务执行本地元数据刮削；默认全部 STRM 任务',
      normalize: params => {
        const failurePolicy = typeof params.failure_policy === 'string' ? params.failure_policy : ''
        return {
          task_id: params.task_id ? Number(params.task_id) : 0,
          write_mode: params.write_mode === 'overwrite' ? 'overwrite' : 'missing_only',
          failure_policy: ['any_failed', 'never'].includes(failurePolicy) ? failurePolicy : 'all_failed'
        }
      },
      canApply: () => true,
      nodeTitle: action => `刮削「${Number(action.params.task_id) > 0 ? findTaskLabel('strm', action.params.task_id) : '全部STRM任务'}」`,
      previewTitle: action => `生成本地STRM元数据[${Number(action.params.task_id) > 0 ? findTaskLabel('strm', action.params.task_id) : '全部STRM任务'}]`
    },
    delay: {
      group: 'flow',
      label: '延迟',
      optionLabel: '延迟等待',
      icon: 'clock',
      desc: '等待一段时间后再继续下一步',
      normalize: params => ({ seconds: Number(params.seconds || 60) }),
      canApply: action => Number(action.params.seconds || 0) > 0,
      nodeTitle: action => `延迟 ${Number(action.params.seconds || 60)} 秒`,
      previewTitle: action => `延迟${formatDelay(action.params.seconds)}`
    },
    notify: {
      group: 'flow',
      label: '发送通知',
      optionLabel: '发送通知',
      icon: 'bell',
      desc: '汇总前面步骤的执行结果并发送通知',
      normalize: params => ({
        title: typeof params.title === 'string' ? params.title.trim() : '',
        message: typeof params.message === 'string' ? params.message.trim() : ''
      }),
      canApply: () => true,
      nodeTitle: action => {
        const title = String(action.params.title || '').trim()
        return title ? `通知「${title}」` : '发送通知'
      },
      previewTitle: action => {
        const title = String(action.params.title || '').trim()
        return title ? `发送通知[${title}]` : '发送通知'
      }
    },
    emby_refresh: {
      group: 'media',
      label: 'Emby/JF 扫库',
      optionLabel: 'Emby/JF 扫库',
      icon: 'server',
      desc: '通知 Emby/Jellyfin 扫描全部媒体库，或只扫描指定媒体库',
      ...embyScopedActionDefinition,
      nodeTitle: action => `Emby/JF 扫库「${embyRefreshTargetLabel(action)}」`,
      previewTitle: action => `Emby/JF 扫库[${embyRefreshTargetLabel(action)}]`
    },
    emby_complete_media_info: {
      group: 'media',
      label: 'Emby/JF 补媒体信息',
      optionLabel: 'Emby/JF 补媒体信息',
      icon: 'circle-info',
      desc: '检查媒体流信息缺失的条目，并通知 Emby/Jellyfin 重新提取',
      ...embyScopedActionDefinition,
      nodeTitle: action => `Emby/JF 补媒体信息「${embyRefreshTargetLabel(action)}」`,
      previewTitle: action => `Emby/JF 补媒体信息[${embyRefreshTargetLabel(action)}]`
    },
    fnos_scan: {
      group: 'media',
      label: '飞牛影视扫库',
      optionLabel: '飞牛影视扫库',
      icon: 'server',
      desc: '通知飞牛影视扫描媒体库，让新增影片入库（默认全部）',
      normalize: params => {
        const libraryId = String(params.library_id || '').trim()
        return { library_id: libraryId, library_name: libraryId ? String(params.library_name || '') : '全部媒体库' }
      },
      canApply: () => Boolean(options.value.fnos_management_ready),
      nodeTitle: action => `飞牛影视扫库「${action.params.library_name || '未选择'}」`,
      previewTitle: action => `飞牛影视扫库[${action.params.library_name || '未选择'}]`
    },
    fnos_refresh_metadata: {
      group: 'media',
      label: '飞牛影视刷新元数据',
      optionLabel: '飞牛影视刷新元数据',
      icon: 'rotate',
      desc: '通知飞牛影视刷新媒体库的元数据（默认全部）',
      normalize: params => ({
        library_id: String(params.library_id || '').trim(),
        library_name: String(params.library_id || '').trim() ? String(params.library_name || '') : '全部媒体库',
        refresh_mode: Number(params.refresh_mode) === 0 ? 0 : 1
      }),
      canApply: () => Boolean(options.value.fnos_management_ready),
      nodeTitle: action => `飞牛影视刷新元数据「${action.params.library_name || '未选择'}」`,
      previewTitle: action => `飞牛影视刷新元数据[${action.params.library_name || '未选择'}]`
    },
    fnos_complete_media_info: {
      group: 'media',
      label: '飞牛影视补媒体信息',
      optionLabel: '飞牛影视补媒体信息',
      icon: 'circle-info',
      desc: '检查飞牛影视媒体库中缺少媒体流的电影/剧集（默认全部），调用播放探测补齐信息',
      normalize: params => {
        const libraryId = String(params.library_id || '').trim()
        return {
          library_id: libraryId,
          library_name: libraryId ? String(params.library_name || '') : '全部媒体库'
        }
      },
      canApply: () => Boolean(options.value.fnos_management_ready),
      nodeTitle: action => `飞牛影视补媒体信息「${action.params.library_name || '未选择'}」`,
      previewTitle: action => `飞牛影视补媒体信息[${action.params.library_name || '未选择'}]`
    }
  }
}

export const advancedScheduleLabel = (config: Partial<AutomationTriggerConfig>) => {
  const time = config.time || '00:00'
  if (config.schedule_mode === 'monthly') {
    const days = (config.month_days || []).map(Number).sort((a, b) => a - b).join('、')
    return `每月 ${days || '-'} 日 ${time}`
  }
  const names = ['一', '二', '三', '四', '五', '六', '日']
  const days = (config.weekdays || []).map(value => names[Number(value) - 1]).filter(Boolean).join('、')
  return `每周${days || '-'} ${time}`
}

export const formatDelay = (seconds: unknown) => {
  const value = Number(seconds || 60)
  if (value >= 60 && value % 60 === 0) return `${value / 60}分钟`
  return `${value}秒`
}

export const conditionLabel = (condition: string | undefined, index: number) => {
  if (index === 0) return '触发后立即'
  if (condition === 'prev_failed') return '前序失败时'
  if (condition === 'always') return '无论前序结果'
  return '前序成功后'
}
