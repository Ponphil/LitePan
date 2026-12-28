<script setup lang="ts">
import AppButton from '@/components/base/AppButton.vue'
import AppPlainModal from '@/components/base/AppPlainModal.vue'
import AppSelect from '@/components/base/AppSelect.vue'
import AutomationAdvancedSchedule from '@/components/admin/AutomationAdvancedSchedule.vue'
import SvgIcon from '@/components/icons/SvgIcon.vue'
import type { AutomationOptions } from '@/api/automation'
import type { AutomationActionDraft, AutomationForm, AutomationSelectOption } from '@/types/automation'

withDefaults(defineProps<{
  open?: boolean
  configMode?: string
  configTitle?: string
  configCanApply?: boolean
  form: AutomationForm
  configAction?: AutomationActionDraft | null
  externalEventJsonExample?: string
  offlineDownloadDirectoryLabel?: string
  triggerTime?: string
  organizeTaskOptions?: AutomationSelectOption[]
  strmTaskOptions?: AutomationSelectOption[]
  strmScrapeTaskOptions?: AutomationSelectOption[]
  strmScrapeWriteModeOptions?: AutomationSelectOption[]
  strmScrapeFailurePolicyOptions?: AutomationSelectOption[]
  embyConfigOptions?: AutomationSelectOption[]
  embyLibraryOptionsWithAll?: AutomationSelectOption[]
  fnosLibraryOptionsWithAll?: AutomationSelectOption[]
  fnosRefreshModeOptions?: AutomationSelectOption[]
  options: AutomationOptions
  embyLibrariesLoading?: boolean
  fnosLibrariesLoading?: boolean
  strmRunModeOptions?: AutomationSelectOption[]
  isEmbyAction?: boolean
  isFnosAction?: boolean
}>(), {
  open: false,
  configMode: 'trigger',
  configTitle: '',
  configCanApply: false,
  configAction: null,
  externalEventJsonExample: '',
  offlineDownloadDirectoryLabel: '',
  triggerTime: '',
  organizeTaskOptions: () => [],
  strmTaskOptions: () => [],
  strmScrapeTaskOptions: () => [],
  strmScrapeWriteModeOptions: () => [],
  strmScrapeFailurePolicyOptions: () => [],
  embyConfigOptions: () => [],
  embyLibraryOptionsWithAll: () => [],
  fnosLibraryOptionsWithAll: () => [],
  fnosRefreshModeOptions: () => [],
  embyLibrariesLoading: false,
  fnosLibrariesLoading: false,
  strmRunModeOptions: () => [],
  isEmbyAction: false,
  isFnosAction: false,
})

defineEmits<{
  close: []
  apply: []
  'open-time': []
  'open-offline-folder': []
  'strm-task-change': [action: AutomationActionDraft, taskId: string | number | boolean]
  'emby-config-change': [action: AutomationActionDraft, configId: string | number | boolean]
  'emby-library-change': [action: AutomationActionDraft, libraryId: string | number | boolean]
  'fnos-library-change': [action: AutomationActionDraft, libraryId: string | number | boolean]
  'refresh-emby-libraries': []
  'refresh-fnos-libraries': []
}>()
</script>

<template>
    <AppPlainModal :open="open" :title="configTitle" size="sm" body-flush @close="$emit('close')">
      <div class="automation-scope">
        <div v-if="configMode === 'trigger'" class="cfg-body">
          <template v-if="form.trigger_type === 'external_event'">
            <div class="cfg-row">
              <label>通知名称</label>
              <input v-model.trim="form.trigger_config.event" class="ctrl" type="text" placeholder="例如：download_completed">
            </div>
            <div class="cfg-row">
              <label>通知来源（可选）</label>
              <input v-model.trim="form.trigger_config.source" class="ctrl" type="text" placeholder="例如：CloudSaver，不填表示任意来源">
            </div>
            <div class="api-example">
              <div class="api-example-title">调用方式</div>
              <div class="api-example-text">把下面内容填到外部程序的 Webhook / HTTP 通知里。</div>
              <code>POST http://你的LitePan地址:5211/api/open/v1/automation/events</code>
              <code>Authorization: Bearer lpk_api_xxx</code>
              <pre>{{ externalEventJsonExample }}</pre>
            </div>
          </template>
          <template v-else-if="form.trigger_type === 'offline_download'">
            <div class="cfg-row">
              <label>监控目录</label>
              <button class="time-btn" type="button" @click="$emit('open-offline-folder')">
                <SvgIcon name="folder-tree" size="1em" />
                {{ offlineDownloadDirectoryLabel }}
              </button>
              <div class="field-tip">该账号中，目标为此目录或其任意子目录的离线任务完成后触发。</div>
            </div>
          </template>
          <template v-else-if="form.trigger_type === 'organize_completed'">
            <div class="cfg-row">
              <label>整理任务</label>
              <AppSelect v-model="form.trigger_config.task_id" :options="organizeTaskOptions" placeholder="请选择整理任务" />
            </div>
            <div class="cfg-row">
              <label>允许异常比例</label>
              <div class="input-with-suffix">
                <input v-model.number="form.trigger_config.max_risk_percent" type="number" class="ctrl" min="0" max="100">
                <span>%</span>
              </div>
              <div class="field-tip">手动整理实际产生变更，且异常比例未超过上限时触发。已整理等正常跳过不计入异常。</div>
            </div>
          </template>
          <template v-else-if="form.trigger_type === 'advanced'">
            <div class="cfg-row">
              <label>执行周期</label>
              <AutomationAdvancedSchedule
                v-model:mode="form.trigger_config.schedule_mode"
                v-model:weekdays="form.trigger_config.weekdays"
                v-model:month-days="form.trigger_config.month_days"
              />
            </div>
            <div class="cfg-row">
              <label>触发时间</label>
              <button class="time-btn" type="button" @click="$emit('open-time')">
                <SvgIcon name="clock" size="1em" />
                {{ form.trigger_config.time || '请选择时间' }}
              </button>
            </div>
          </template>
          <template v-else>
          <div class="cfg-row">
            <label>{{ form.trigger_type === 'daily' ? '每天触发时间' : '首次触发时间' }}</label>
            <button class="time-btn" type="button" @click="$emit('open-time')">
              <SvgIcon name="clock" size="1em" />
              {{ triggerTime || '请选择时间' }}
            </button>
          </div>
          <div v-if="form.trigger_type === 'interval'" class="cfg-row">
            <label>间隔小时</label>
            <input v-model.number="form.trigger_config.interval_hours" class="ctrl" type="number" min="1" max="8760">
            <div class="field-tip">24 小时及以内按当天间隔运行，跨日回到首次触发时间；超过 24 小时按填写的小时数连续推进。</div>
          </div>
          </template>
        </div>

        <div v-else-if="configAction" class="cfg-body">
          <template v-if="configAction.type === 'organize'">
            <div class="cfg-row">
              <label>整理任务</label>
              <AppSelect v-model="configAction.params.task_id" :options="organizeTaskOptions" placeholder="请选择整理任务" />
            </div>
            <div class="cfg-row">
              <label>允许异常比例</label>
              <div class="input-with-suffix">
                <input v-model.number="configAction.params.max_risk_percent" type="number" class="ctrl" min="0" max="100">
                <span>%</span>
              </div>
              <div class="field-tip">异常比例 =（失败数 + 异常跳过数）/ 需处理项目数；已整理、已是目标名等正常跳过不计入异常。</div>
            </div>
          </template>
          <template v-else-if="configAction.type === 'strm'">
            <div class="cfg-row">
              <label>STRM任务</label>
              <AppSelect v-model="configAction.params.task_id" :options="strmTaskOptions" placeholder="请选择STRM任务" @update:model-value="taskId => $emit('strm-task-change', configAction!, taskId)" />
            </div>
            <div class="cfg-row">
              <label>执行方式</label>
              <AppSelect v-model="configAction.params.run_mode" :options="strmRunModeOptions" />
            </div>
          </template>
          <template v-else-if="configAction.type === 'strm_scrape'">
            <div class="cfg-row">
              <label>STRM任务</label>
              <AppSelect v-model="configAction.params.task_id" :options="strmScrapeTaskOptions" placeholder="全部STRM任务" />
            </div>
            <div class="cfg-row">
              <label>写入策略</label>
              <AppSelect v-model="configAction.params.write_mode" :options="strmScrapeWriteModeOptions" />
            </div>
            <div class="cfg-row">
              <label>联动中断条件</label>
              <AppSelect v-model="configAction.params.failure_policy" :options="strmScrapeFailurePolicyOptions" />
            </div>
            <div class="field-tip">默认对全部 STRM 任务依次执行。仅控制单个影片刮削失败时是否继续；配置错误、任务取消或服务异常仍会中断联动。</div>
          </template>
          <template v-else-if="configAction.type === 'delay'">
            <div class="cfg-row">
              <label>等待秒数</label>
              <input v-model.number="configAction.params.seconds" type="number" class="ctrl" min="1" max="86400">
            </div>
          </template>
          <template v-else-if="configAction.type === 'notify'">
            <div class="cfg-row">
              <label>通知标题</label>
              <input v-model.trim="configAction.params.title" type="text" class="ctrl" maxlength="120" placeholder="默认留空">
            </div>
            <div class="cfg-row">
              <label>通知内容</label>
              <input v-model.trim="configAction.params.message" type="text" class="ctrl" maxlength="500" placeholder="默认留空">
              <div class="field-tip">默认无论前面成败都会发出通知；成功仅走消息推送插件，失败或警告同时写入站内铃铛。</div>
            </div>
          </template>
          <template v-else-if="isEmbyAction">
            <div class="cfg-row">
              <label>Emby/Jellyfin 配置</label>
              <AppSelect
                v-model="configAction.params.emby_id"
                :options="embyConfigOptions"
                placeholder="请选择 Emby/Jellyfin 配置"
                @update:model-value="embyId => $emit('emby-config-change', configAction!, embyId)"
              />
            </div>
            <div class="cfg-row">
              <label>媒体库</label>
              <AppSelect
                v-model="configAction.params.library_id"
                :options="embyLibraryOptionsWithAll"
                :disabled="embyLibrariesLoading || !configAction.params.emby_id"
                :placeholder="embyLibrariesLoading ? '正在加载媒体库...' : (configAction.params.emby_id ? '全部媒体库' : '请先选择 Emby/Jellyfin 配置')"
                @update:model-value="libraryId => $emit('emby-library-change', configAction!, libraryId)"
              />
              <div class="field-tip">媒体库列表从 Emby/Jellyfin 实时拉取；默认全部媒体库，也可指定单个。</div>
              <button class="inline-link-btn" type="button" :disabled="embyLibrariesLoading || !configAction.params.emby_id" @click="$emit('refresh-emby-libraries')">
                {{ embyLibrariesLoading ? '加载中...' : '刷新媒体库列表' }}
              </button>
            </div>
          </template>
          <template v-else-if="isFnosAction">
            <div class="cfg-row">
              <label>媒体库</label>
              <AppSelect
                v-model="configAction.params.library_id"
                :options="fnosLibraryOptionsWithAll"
                :disabled="fnosLibrariesLoading || !options.fnos_management_ready"
                :placeholder="fnosLibrariesLoading ? '正在加载媒体库...' : options.fnos_management_ready ? '请选择媒体库' : '请先配置飞牛管理权限'"
                @update:model-value="libraryId => $emit('fnos-library-change', configAction!, libraryId)"
              />
              <div class="field-tip">媒体库列表从飞牛影视实时拉取；默认全部媒体库，也可指定单个。管理账号只用于执行这些飞牛影视动作。</div>
              <button class="inline-link-btn" type="button" :disabled="fnosLibrariesLoading || !options.fnos_management_ready" @click="$emit('refresh-fnos-libraries')">
                {{ fnosLibrariesLoading ? '加载中...' : '刷新媒体库列表' }}
              </button>
            </div>
            <div v-if="configAction.type === 'fnos_refresh_metadata'" class="cfg-row">
              <label>刷新方式</label>
              <AppSelect v-model="configAction.params.refresh_mode" :options="fnosRefreshModeOptions" />
              <div class="field-tip">日常联动建议仅补充缺失信息；元数据错误时再替换全部。</div>
            </div>
          </template>
        </div>
      </div>

      <template #footer>
        <AppButton type="button" variant="primary" :disabled="!configCanApply" @click="$emit('apply')">确定</AppButton>
      </template>
    </AppPlainModal>

</template>

<style scoped>
.ctrl,
.time-btn {
  width: 100%;
  height: 40px;
  padding: 0 12px;
  border: 1.5px solid var(--line);
  border-radius: var(--radius-md);
  background: var(--panel);
  color: var(--ink);
  outline: none;
  font-size: 14px;
}

.time-btn {
  display: inline-flex;
  align-items: center;
  gap: 8px;
  cursor: pointer;
  text-align: left;
}

.input-with-suffix {
  position: relative;
}

.input-with-suffix .ctrl {
  padding-right: 36px;
}

.input-with-suffix span {
  position: absolute;
  top: 50%;
  right: 12px;
  color: var(--muted);
  transform: translateY(-50%);
}

.automation-scope {
  --panel: var(--surface);
  --soft: var(--surface-sunken);
  --line: var(--border);
  --ink: var(--text);
  --muted: var(--text-muted);
  --muted2: color-mix(in srgb, var(--text-muted) 72%, transparent);
  --blue: var(--brand);
  --ok: var(--success);
  --warn: var(--warning);
}

.cfg-body {
  display: grid;
  gap: 16px;
  padding: 8px 20px 18px;
  overflow-y: auto;
}

.cfg-row label {
  display: block;
  margin-bottom: 8px;
  color: var(--text-regular);
  font-size: 13px;
  font-weight: 700;
}

.field-tip {
  margin-top: 7px;
  color: var(--muted);
  font-size: 12px;
  line-height: 1.45;
}

.inline-link-btn {
  margin-top: 10px;
  padding: 0;
  border: 0;
  background: transparent;
  color: var(--blue);
  cursor: pointer;
  font-size: 12px;
  font-weight: 700;
}

.inline-link-btn:disabled {
  color: var(--muted2);
  cursor: not-allowed;
}

.api-example {
  display: grid;
  gap: 7px;
  padding: 12px;
  border: 1px solid var(--line);
  border-radius: var(--radius-md);
  background: var(--soft);
}

.api-example-title {
  color: var(--text);
  font-size: 13px;
  font-weight: 800;
}

.api-example-text {
  color: var(--muted);
  font-size: 12px;
  line-height: 1.6;
}

.api-example code,
.api-example pre {
  display: block;
  margin: 0;
  padding: 8px 10px;
  border-radius: var(--radius-sm);
  background: color-mix(in srgb, var(--soft) 88%, var(--line));
  color: var(--ink);
  font-size: 12px;
  line-height: 1.35;
  white-space: pre-wrap;
  word-break: break-all;
}
</style>
