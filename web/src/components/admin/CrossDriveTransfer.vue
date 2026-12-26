<template>
  <div class="cross-transfer">
    <div v-if="routesLoading" class="route-state">
      <BusySpinner :size="24" color="var(--primary-color)" />
      <strong>正在加载秒传线路…</strong>
      <span>读取服务器优先路线和浏览器兜底路线</span>
    </div>

    <div v-else-if="routesError" class="route-state">
      <SvgIcon name="triangle-exclamation" size="24" />
      <strong>线路加载失败</strong>
      <span>{{ routesError }}</span>
      <button type="button" class="route-state__btn" @click="loadRoutes">重试</button>
    </div>

    <div v-else-if="!routes.length" class="route-state">
      <SvgIcon name="filter-circle-xmark" size="24" />
      <strong>暂无可用秒传线路</strong>
      <span>请先在存储管理中添加可用网盘账号，再刷新线路</span>
      <button type="button" class="route-state__btn" @click="loadRoutes">刷新线路</button>
    </div>

    <div v-else-if="!hasRoute" class="route-onboarding">
      <div class="mx-shell mx-shell--inline mx-shell--light">
        <div class="mx-bar">
          <div class="mx-title">秒传星图</div>
          <div class="mx-status">{{ statusText }}</div>
        </div>
        <div class="mx-scroll">
          <CrossDriveTopologyView
            :routes="routes"
            :selected-id="mxSelected ? mxSelected.route.id : null"
            :selected-dir="selectedView ? { from: selectedView.from.driver, to: selectedView.to.driver } : null"
            theme="light"
            @select="onMatrixPatchSelect"
            @reselect="mxSelected = null"
          />
        </div>
        <div class="mx-foot">
          <button type="button" class="mx-btn go" :disabled="!mxSelected" @click="applyMatrixSelection">
            使用此线路
          </button>
        </div>
      </div>
    </div>

    <div v-else class="transfer-shell">
      <div class="transfer-topbar">
        <button
          type="button"
          class="tb-side tb-src"
          title="更改源盘目录"
          :aria-label="`更改源盘目录，${srcHeaderName}`"
          :disabled="!!running"
          @click="openPicker('src')"
        >
          <span class="logo-chip s26"><img v-if="srcPan.logo" :src="srcPan.logo" :alt="srcPan.name" @error="hideImg"></span>
          <div class="tb-main">
            <div class="tb-name-row">
              <strong class="tb-name" :title="srcHeaderName">{{ srcHeaderName }}</strong>
              <span class="panel-role">源盘</span>
            </div>
            <div class="tb-meta">
              <span class="tb-path" :title="srcPathTitle">{{ srcPathLabel }}</span>
              <span class="tb-change"><span>更改目录</span><SvgIcon name="chevron-right" size="10" /></span>
            </div>
          </div>
        </button>
        <div class="tb-mid">
          <button
            v-if="routeBidirectional"
            type="button"
            class="tb-swap"
            title="交换源与目标"
            :disabled="!!running"
            @click="swap"
          >
            <SvgIcon name="right-left" size="1em" />
          </button>
          <span v-else class="tb-flow" title="单向线路，不可交换">
            <SvgIcon name="arrow-right-long" size="1em" />
          </span>
          <span v-if="routeBidirectional" class="tb-swap-hint">可交换</span>
        </div>
        <button
          type="button"
          class="tb-side tb-dst"
          title="更改落盘目录"
          :aria-label="`更改落盘目录，${dstHeaderName}`"
          :disabled="!!running"
          @click="openPicker('dst')"
        >
          <div class="tb-main">
            <div class="tb-name-row">
              <span class="panel-role dst-role">落盘</span>
              <strong class="tb-name" :title="dstHeaderName">{{ dstHeaderName }}</strong>
            </div>
            <div class="tb-meta">
              <span class="tb-change"><SvgIcon name="chevron-right" size="10" /><span>更改目录</span></span>
              <span class="tb-path" :title="dstPathLabel">{{ dstPathLabel }}</span>
            </div>
          </div>
          <span class="logo-chip s26"><img v-if="dstPan.logo" :src="dstPan.logo" :alt="dstPan.name" @error="hideImg"></span>
        </button>
      </div>

      <div class="transfer-body">
      <div class="panel src">
        <button
          type="button"
          class="tb-side tb-src mobile-endpoint"
          title="更改源盘目录"
          :aria-label="`更改源盘目录，${srcHeaderName}`"
          :disabled="!!running"
          @click="openPicker('src')"
        >
          <span class="logo-chip s26"><img v-if="srcPan.logo" :src="srcPan.logo" :alt="srcPan.name" @error="hideImg"></span>
          <div class="tb-main">
            <div class="tb-name-row">
              <strong class="tb-name" :title="srcHeaderName">{{ srcHeaderName }}</strong>
              <span class="panel-role">源盘</span>
            </div>
            <div class="tb-meta">
              <span class="tb-path" :title="srcPathTitle">{{ srcPathLabel }}</span>
              <span class="tb-change"><span>更改目录</span><SvgIcon name="chevron-right" size="10" /></span>
            </div>
          </div>
        </button>
        <div class="tree tree-host" ref="srcTreeRef">
          <div v-if="scanSummary && !phaseStatus" class="tree-scan-banner" :class="{ warn: scanSummary.warn }">
            <SvgIcon :name="scanSummary.warn ? 'triangle-exclamation' : 'circle-check'" size="1em" />
            <span>{{ scanSummary.text }}</span>
          </div>
          <CrossTransferTree v-if="srcTree && srcTree.length" :nodes="srcTree" mode="src" :depth="0" />
          <div v-else-if="!phaseStatus" class="tree-empty">选择源目录后，扫描/试探会在此显示文件与秒传状态</div>
          <div v-if="phaseStatus && (!srcTree || !srcTree.length)" class="tree-phase-fill">
            <div class="tree-phase-card">
              <BusySpinner class="tree-phase-spin" :size="22" color="var(--primary-color)" />
              <p class="tree-phase-title">{{ phaseStatus }}</p>
              <p v-if="isScanPhase" class="tree-phase-sub">{{ isBaiduMd5Route ? '扫描仅列目录，指纹在试探阶段从下载响应头获取' : '子目录较多时需等待片刻，请勿关闭页面' }}</p>
              <div v-if="isScanPhase" class="tree-phase-bar"><div class="tree-phase-bar-indeterminate"></div></div>
            </div>
          </div>
        </div>
      </div>

      <div class="mobile-swap-row">
        <template v-if="routeBidirectional">
          <button type="button" class="tb-swap" title="交换源与目标" :disabled="!!running" @click="swap">
            <SvgIcon name="right-left" size="1em" />
          </button>
          <span class="tb-swap-hint">可交换</span>
        </template>
        <span v-else class="tb-flow" title="单向线路，不可交换"><SvgIcon name="arrow-right-long" size="1em" /></span>
      </div>

      <div class="panel dst">
        <button
          type="button"
          class="tb-side tb-dst mobile-endpoint"
          title="更改落盘目录"
          :aria-label="`更改落盘目录，${dstHeaderName}`"
          :disabled="!!running"
          @click="openPicker('dst')"
        >
          <div class="tb-main">
            <div class="tb-name-row">
              <span class="panel-role dst-role">落盘</span>
              <strong class="tb-name" :title="dstHeaderName">{{ dstHeaderName }}</strong>
            </div>
            <div class="tb-meta">
              <span class="tb-change"><SvgIcon name="chevron-right" size="10" /><span>更改目录</span></span>
              <span class="tb-path" :title="dstPathLabel">{{ dstPathLabel }}</span>
            </div>
          </div>
          <span class="logo-chip s26"><img v-if="dstPan.logo" :src="dstPan.logo" :alt="dstPan.name" @error="hideImg"></span>
        </button>
        <div class="tree">
          <div v-if="!dstTree || !dstTree.length" class="tree-empty">秒传完成后显示已转存文件</div>
          <CrossTransferTree v-else :nodes="dstTree" mode="dst" :depth="0" />
        </div>
      </div>
      </div>

    <div class="ct-footer">
      <div class="ct-footer-bar">
        <div class="ct-footer-left">
          <div class="ft-stats">
            <span class="ft-item"><span class="n">{{ metrics.total }}</span><span class="l">扫描</span></span>
            <span class="ft-sep" aria-hidden="true"></span>
            <span class="ft-item"><span class="n ok">{{ metrics.ok }}</span><span class="l">可秒传</span></span>
            <span class="ft-sep" aria-hidden="true"></span>
            <span class="ft-item"><span class="n no">{{ metrics.no }}</span><span class="l">不可</span></span>
            <span class="ft-sep" aria-hidden="true"></span>
            <span class="ft-item"><span class="n">{{ metrics.done }}</span><span class="l">已转存</span></span>
            <template v-if="relayNotice">
              <span class="ft-sep" aria-hidden="true"></span>
              <span class="ft-item"><span class="n relay">{{ relayNotice.relayQueued }}</span><span class="l">兜底排队</span></span>
            </template>
          </div>
        </div>

        <div class="ct-footer-center">
          <div v-if="showProgressBar" class="ft-center-progress">
            <p v-if="running === 'probe'" class="ft-prog-hint">正在检测落盘；支持预判时不会实际转存</p>
            <div class="ft-prog-row">
              <div class="ft-track"><i :style="{ width: barWidth + '%' }"></i></div>
              <span class="ft-pct">{{ barWidth }}%</span>
            </div>
          </div>
          <div
            v-else-if="showFooterScrollTips"
            class="ct-footer-scroll-hint"
            :class="{ 'is-clickable': currentFooterTip.action === 'probe-notice' }"
            @click="onFooterTipClick"
          >
            <transition name="ct-tip-fade" mode="out-in">
              <span :key="footerTipIndex" class="ct-footer-scroll-text">
                <SvgIcon name="circle-info" size="1em" />
                {{ currentFooterTip.text }}
              </span>
            </transition>
          </div>
          <a
            v-else-if="relayNotice"
            class="ct-relay-inline-hint"
            :href="relayTasksHref"
            target="_blank"
            rel="noopener"
          >
            <SvgIcon name="circle-info" size="1em" />
            <span>点击查看兜底传输跨盘任务进度</span>
            <SvgIcon name="arrow-up-right-from-square" size="1em" class="ct-relay-inline-arrow" />
          </a>
        </div>

        <div class="footer-island">
          <div ref="settingsMenuRef" class="ct-settings-menu">
            <button
              ref="settingsTriggerRef"
              type="button"
              class="ct-settings-trigger"
              title="传输设置"
              @click="toggleSettingsMenu"
            >
              <SvgIcon name="sliders" size="1em" />
            </button>
            <Teleport to="body">
              <div
                v-if="settingsOpen"
                ref="settingsDropdownRef"
                class="ct-settings-dropdown ct-settings-dropdown-portal"
                :style="settingsDropdownStyle"
              >
                <div class="ct-settings-panel">
                  <div class="ct-settings-block">
                    <div class="ct-settings-label">冲突策略</div>
                    <div class="ct-settings-seg" role="group" aria-label="冲突策略">
                      <button
                        type="button"
                        class="ct-settings-opt"
                        :class="{ active: effectiveConflict === 'skip' }"
                        title="目标已有同名文件时不再传输"
                        @click="conflict = 'skip'"
                      >跳过</button>
                      <button
                        type="button"
                        class="ct-settings-opt"
                        :class="{ active: effectiveConflict === 'rename' }"
                        :disabled="targetRenameUnsupported"
                        :title="targetRenameUnsupported ? `${dstName}不支持自动重命名` : ''"
                        @click="targetRenameUnsupported ? null : (conflict = 'rename')"
                      >重命名</button>
                      <button
                        type="button"
                        class="ct-settings-opt"
                        :class="{ active: effectiveConflict === 'overwrite' }"
                        :disabled="targetOverwriteUnsupported"
                        :title="targetOverwriteUnsupported ? `${dstName}不支持覆盖` : ''"
                        @click="targetOverwriteUnsupported ? null : (conflict = 'overwrite')"
                      >覆盖</button>
                    </div>
                    <p v-if="effectiveConflict === 'skip'" class="ct-settings-fallback-hint">
                      同名文件不再传输。
                    </p>
                    <p v-else-if="effectiveConflict === 'rename'" class="ct-settings-fallback-hint">
                      同名文件自动改名。
                    </p>
                    <p v-else-if="effectiveConflict === 'overwrite'" class="ct-settings-fallback-hint">
                      同名文件直接覆盖。
                    </p>
                  </div>
                  <div class="ct-settings-block">
                    <div class="ct-settings-label">兜底传输</div>
                    <div class="ct-settings-seg" role="group" aria-label="兜底传输">
                      <button
                        type="button"
                        class="ct-settings-opt"
                        :class="{ active: fallback === 'off' }"
                        @click="fallback = 'off'"
                      >关闭</button>
                      <button
                        type="button"
                        class="ct-settings-opt"
                        :class="{ active: fallback === 'on' }"
                        @click="fallback = 'on'"
                      >开启</button>
                    </div>
                    <p class="ct-settings-fallback-hint">
                      {{ fallback === 'on' ? '未命中时中转上传。' : '只执行秒传匹配。' }}
                    </p>
                  </div>
                </div>
              </div>
            </Teleport>
          </div>
          <div class="ct-action-group">
            <button
              class="ct-btn ct-action-probe"
              :class="{ 'ct-btn-danger': running === 'probe' }"
              :disabled="running === 'probe' ? false : !canProbe"
              @click="running === 'probe' ? stopRun() : probe()"
            >
              <SvgIcon :name="running === 'probe' ? 'stop' : 'magnifying-glass'" size="1em" />
              {{ running === 'probe' ? '停止试探' : '试探秒传' }}
            </button>
            <button
              class="ct-btn ct-action-transfer"
              :class="{ 'ct-btn-danger': running === 'exec' }"
              :disabled="running === 'exec' ? false : !canStart"
              @click="running === 'exec' ? stopRun() : start()"
            >
              <SvgIcon :name="running === 'exec' ? 'stop' : 'bolt'" size="1em" />
              {{ running === 'exec' ? '停止' : '开始传输' }}
            </button>
          </div>
        </div>
      </div>
    </div>
    </div>

    <FolderPickerModal
      :open="pickerOpen"
      selectable-account
      :accounts="pickerAccounts"
      :account-id="pickerInitialAccountId"
      :initial-path="pickerInitialPath"
      :multi-select="pickerMode === 'src'"
      :initial-location-mode="pickerMode === 'src' ? 'root' : 'preserve'"
      :selection-restore-mode="pickerMode === 'src' ? 'reset' : 'preserve'"
      :title="pickerMode === 'src' ? '选择源目录' : '选择落盘目录'"
      :confirm-text="pickerMode === 'src' ? '确认选择' : '选择当前目录'"
      show-refresh
      @close="pickerOpen = false"
      @resolve="onPickerResolve"
    />

    <AppModal :open="matrixOpen" bare @close="matrixOpen = false">
      <div class="mx-shell">
        <div class="mx-bar">
          <div class="mx-title">秒传星图</div>
          <div class="mx-status">{{ statusText }}</div>
          <button type="button" class="mx-x" title="关闭" aria-label="关闭" @click="matrixOpen = false"><SvgIcon name="xmark" :size="14" /></button>
        </div>
        <div class="mx-scroll">
          <CrossDriveTopologyView
            :routes="routes"
            :selected-id="mxSelected ? mxSelected.route.id : null"
            :selected-dir="selectedView ? { from: selectedView.from.driver, to: selectedView.to.driver } : null"
            @select="onMatrixPatchSelect"
            @reselect="mxSelected = null"
          />
        </div>
        <div class="mx-foot">
          <button type="button" class="mx-btn go" :disabled="!mxSelected" @click="applyMatrixSelection">
            使用此线路
          </button>
        </div>
      </div>
    </AppModal>

  </div>
</template>

<script setup lang="ts">
import {
  ref,
  reactive,
  computed,
  onMounted,
  onUnmounted,
  onActivated,
  onDeactivated,
  nextTick,
  watch,
} from "vue";
import { useRouter } from "vue-router";
import CrossTransferTree from "./CrossTransferTree.vue";
import BusySpinner from "@/components/base/BusySpinner.vue";
import AppModal from "@/components/base/AppModal.vue";
import CrossDriveTopologyView from "./CrossDriveTopologyView.vue";
import FolderPickerModal from "@/components/file/FolderPickerModal.vue";
import { accountsApi } from "@/api/accounts";
import {
  executeCrossTransferStream,
  getCrossTransferLastRoute,
  listCrossTransferRoutes,
  probeCrossTransferStream,
  saveCrossTransferLastRoute,
  scanCrossTransferSourceStream,
} from "@/api/crossTransfer";
import { useConfirm } from "@/composables/useConfirm";
import { toast } from "@/composables/useToast";
import SvgIcon from "@/components/icons/SvgIcon.vue";
import type { CSSProperties } from "vue";
import type {
  CrossTransferPanMeta,
  CrossTransferRoute,
  CrossTransferRouteDirection,
} from "@/api/crossTransfer";
import type { Account } from "@/api/types";
import type { CrossTransferTreeNode } from "@/types/crossTransfer";
import type { ToastKind } from "@/composables/useToast";
import type { FolderSelection } from "@/utils/folderSelection";

const { confirm, showConfirm } = useConfirm();

type PickerMode = "src" | "dst";
type ConflictPolicy = "skip" | "rename" | "overwrite";
type FallbackPolicy = "on" | "off";
type TransferMode = "rapid" | "relay" | "skip" | "error";

interface TransferSourceRoot {
  parentId: string;
  path: string;
  ancestorIds: string[];
}

interface SourceSelection {
  accId: number;
  accName: string;
  sources: TransferSourceRoot[];
}

interface DestinationSelection {
  accId: number;
  accName: string;
  parentId: string;
  path: string;
}

interface PickerResolvePayload {
  accountId: number;
  accountName: string;
  parentId: string;
  path: string;
  dirs?: string[];
  selections?: FolderSelection[];
}

interface ProbeFile {
  source_file_id: string;
  rel_path: string;
  rel_dir: string;
  name: string;
  size: number;
  hash: string;
  eligible: boolean;
}

interface ScanResult {
  tree: CrossTransferTreeNode[];
  total: number;
  directories: number;
  shallow_dirs: number;
  truncated: boolean;
  truncated_reason?: string;
  files: ProbeFile[];
}

interface ScanSummary {
  text: string;
  warn: boolean;
}

interface StreamErrorEvent {
  event: "error";
  message: string;
}

interface ScanStartEvent {
  event: "start";
  max_files: number;
}

interface ScanProgressEvent {
  event: "progress";
  directories: number;
  files: number;
  current: string;
}

interface ScanEndEvent {
  event: "end";
  directories: number;
  files: number;
  truncated: boolean;
  result: ScanResult;
}

type ScanStreamEvent = ScanStartEvent | ScanProgressEvent | ScanEndEvent | StreamErrorEvent;

interface ProbeStartEvent {
  event: "start";
  total: number;
}

interface ProbeHashingEvent {
  event: "hashing";
  rel_path: string;
  name: string;
}

interface ProbeItemEvent {
  event: "item";
  rel_path: string;
  reuse: boolean;
  hash: string;
  error: string;
}

interface ProbeEndEvent {
  event: "end";
  ok: number;
  no: number;
}

type ProbeStreamEvent = ProbeStartEvent | ProbeHashingEvent | ProbeItemEvent | ProbeEndEvent | StreamErrorEvent;

interface TransferResult {
  rel_path: string;
  name: string;
  success: boolean;
  mode: TransferMode;
  file_id: string;
  error: string;
}

interface ExecuteItemEvent extends TransferResult {
  event: "item";
}

interface ExecuteStartEvent {
  event: "start";
  total: number;
}

interface ExecuteEndEvent {
  event: "end";
  done: number;
  total: number;
  rapid_done: number;
  relay_queued: number;
  results?: TransferResult[];
}

type ExecuteStreamEvent = ExecuteStartEvent | ExecuteItemEvent | ExecuteEndEvent | StreamErrorEvent;

interface MatrixRoute {
  id: string;
  from: Pick<CrossTransferPanMeta, "driver" | "name" | "logo" | "color">;
  to: Pick<CrossTransferPanMeta, "driver" | "name" | "logo" | "color">;
  method: string;
  method_label: string;
  bidirectional: boolean;
}

const SOFT_FOLDER_LIMIT = 10
const router = useRouter()

const CT_SETTINGS_STORAGE_KEY = 'litepan:cross-transfer:settings'
const CT_LAST_ROUTE_STORAGE_KEY = 'litepan:cross-transfer:last-route'
const CT_PROBE_NOTICE_KEY = 'litepan:cross-transfer:probe-notice-dismissed'
const FOOTER_TIP_INTERVAL_MS = 6000
const footerScrollTips: { text: string; action?: string }[] = [
  { text: '支持预判的网盘只查询命中；其余网盘通过临时目录试传。点击查看说明。', action: 'probe-notice' },
  { text: '建议每次只选一部影片、一季或少量文件夹，子目录多请分批传输。' },
  { text: '大部分网盘接口不返回sha1或其他哈希值，暂时无法匹配秒传方案。' },
]

const routes = ref<CrossTransferRoute[]>([])
const routesLoading = ref(true)
const routesError = ref("")
const activeId = ref('')
const swapped = ref(false)
let pendingRouteSave: Promise<void> = Promise.resolve()

const src = ref<SourceSelection | null>(null)
const dst = ref<DestinationSelection | null>(null)
const srcTree = ref<CrossTransferTreeNode[] | null>(null)
const dstTree = ref<CrossTransferTreeNode[] | null>(null)
const probeFiles = ref<ProbeFile[]>([])

const conflict = ref<ConflictPolicy>('skip')
const fallback = ref<FallbackPolicy>('off')
const settingsOpen = ref(false)
const settingsMenuRef = ref<HTMLDivElement | null>(null)
const settingsTriggerRef = ref<HTMLButtonElement | null>(null)
const settingsDropdownRef = ref<HTMLDivElement | null>(null)
const settingsDropdownStyle = ref<CSSProperties>({})
const SETTINGS_DROPDOWN_WIDTH = 304
const footerTipIndex = ref(0)
let footerTipTimer: ReturnType<typeof setInterval> | null = null
let uiActive = false
const running = ref<'' | 'probe' | 'exec'>('')
const abortCtrl = ref<AbortController | null>(null)
const barWidth = ref(0)
const metrics = reactive({ total: 0, ok: 0, no: 0, done: 0 })
const relayNotice = ref<{ relayQueued: number } | null>(null)
const phaseStatus = ref('')
const scanSummary = ref<ScanSummary | null>(null)
const scanLimitReason = ref('')

const pickerOpen = ref(false)
const pickerMode = ref<PickerMode>('src')
const pickerAccounts = ref<Account[]>([])
const pickerInitialAccountId = ref<number | null>(null)
const pickerInitialPath = ref('')

const relayTasksHref = computed(() => (
  router.resolve({ path: '/', query: { taskPanel: 'relay' } }).href
))

const showProgressBar = computed(() => Boolean(running.value))
const showFooterScrollTips = computed(() => !showProgressBar.value && !relayNotice.value)
const currentFooterTip = computed(() => footerScrollTips[footerTipIndex.value] || footerScrollTips[0])
const isScanPhase = computed(() => phaseStatus.value.includes('扫描'))
const isBaiduMd5Route = computed(() => curRoute.value?.method === 'md5' && srcPan.value.driver === 'baidu_open')
const sourceRoots = computed(() => Array.isArray(src.value?.sources) ? src.value.sources : [])
const srcPathLabel = computed(() => {
  if (!src.value) return '选择源盘账号 · 目录'
  if (sourceRoots.value.length === 1) return sourceRoots.value[0].path || '/'
  return `已选 ${sourceRoots.value.length} 个目录`
})
const srcPathTitle = computed(() => (
  src.value ? sourceRoots.value.map(item => item.path).join('\n') : '选择源盘账号 · 目录'
))
const dstPathLabel = computed(() => dst.value?.path || '选择落盘账号 · 目录')

const accounts = ref<Account[]>([])
const srcTreeRef = ref<HTMLDivElement | null>(null)

const curRoute = computed(() => routes.value.find(r => r.id === activeId.value) || null)
const hasRoute = computed(() => Boolean(curRoute.value))
const routeBusy = computed(() => Boolean(running.value))
const routeBidirectional = computed(() => !!curRoute.value?.bidirectional)
const EMPTY_PAN: CrossTransferPanMeta = { driver: "", name: "", logo: "", color: "", conflict_policies: [] }
const srcPan = computed(() => (swapped.value ? curRoute.value?.to : curRoute.value?.from) ?? EMPTY_PAN)
const dstPan = computed(() => (swapped.value ? curRoute.value?.from : curRoute.value?.to) ?? EMPTY_PAN)
const srcHeaderName = computed(() => src.value?.accName || srcPan.value.name || '源网盘')
const dstHeaderName = computed(() => dst.value?.accName || dstPan.value.name || '目标盘')

const dstName = computed(() => dstPan.value.name || '落盘')
const dstConflictPolicies = computed(() => {
  const p = dstPan.value.conflict_policies
  return Array.isArray(p) && p.length ? p : ['skip', 'rename', 'overwrite']
})
const targetOverwriteUnsupported = computed(() => !dstConflictPolicies.value.includes('overwrite'))
const targetRenameUnsupported = computed(() => !dstConflictPolicies.value.includes('rename'))
const effectiveConflict = computed(() => {
  if (conflict.value === 'overwrite' && targetOverwriteUnsupported.value) return 'rename'
  if (conflict.value === 'rename' && targetRenameUnsupported.value) return 'overwrite'
  return conflict.value
})

const canProbe = computed(() => !!src.value && !!dst.value && !running.value)
const canStart = computed(() => !!src.value && !!dst.value && !!curRoute.value && !running.value)

function accountsFor(driver: string): Account[] {
  return accounts.value.filter(a => a.driver_type === driver && a.is_active !== false)
}

const hideImg = (e: Event) => {
  if (e.target instanceof HTMLElement) e.target.style.display = 'none'
}
const notify = (type: ToastKind, msg: string) => { toast[type](msg) }
const errorName = (e: unknown): string => (
  typeof e === "object" && e !== null && "name" in e && typeof e.name === "string" ? e.name : ""
)
const errorMessage = (e: unknown): string => (
  typeof e === "object" && e !== null && "message" in e && typeof e.message === "string"
    ? (e.message || String(e))
    : String(e)
)
const isAbortError = (e: unknown): boolean => errorName(e) === "AbortError"

function clearRelayNotice() {
  relayNotice.value = null
}

function clearSourceSelection() {
  src.value = null
  srcTree.value = null
  probeFiles.value = []
  scanSummary.value = null
  scanLimitReason.value = ''
  phaseStatus.value = ''
  metrics.total = 0
  metrics.ok = 0
  metrics.no = 0
  metrics.done = 0
}

function buildScanSummary(scan: ScanResult | null | undefined): ScanSummary | null {
  const files = scan?.total || 0
  const folders = scan?.shallow_dirs || 0
  if (files <= 0) return null
  const warn = Boolean(scan?.truncated) || folders > SOFT_FOLDER_LIMIT
  const pending = (scan?.files || []).filter(f => !f.hash && f.source_file_id).length
  let text = `已扫描 ${files} 个文件`
  if (folders) text += `、${folders} 个子文件夹（一至二级合计）`
  if (pending && isBaiduMd5Route.value) text += `，${pending} 个待试探时计算指纹`
  if (scan?.truncated) {
    text += `。${scan.truncated_reason || '扫描结果不完整'}，已禁止继续试探或传输。`
  } else {
    text += warn ? '。子文件夹较多，扫描较慢，建议缩小范围或分批传输。' : '。'
  }
  return { text, warn }
}

function ensureCompleteScan(): boolean {
  const reason = scanLimitReason.value
  if (!reason) return true
  notify('error', `${reason}，已禁止继续试探或传输，请选择更小的源目录`)
  return false
}

function isProbeNoticeDismissed() {
  try {
    return localStorage.getItem(CT_PROBE_NOTICE_KEY) === '1'
  } catch {
    return false
  }
}

function markProbeNoticeSkipped() {
  try {
    localStorage.setItem(CT_PROBE_NOTICE_KEY, '1')
  } catch {
  }
}

function clearProbeNoticeSkipped() {
  try {
    localStorage.removeItem(CT_PROBE_NOTICE_KEY)
  } catch {
  }
}

async function openProbeNoticeDialog() {
  try {
    const result = await showConfirm({
      title: "试探秒传流程：",
      preset: "cross-transfer-probe-notice",
      checkboxLabel: "不再提示",
      checkboxDefault: isProbeNoticeDismissed(),
      showCancel: false,
      danger: false,
      actions: [{ id: "confirm", label: "我知道了，继续", variant: "primary" }],
    })
    if (result.checked) markProbeNoticeSkipped()
    else clearProbeNoticeSkipped()
    return result.action === "confirm"
  } catch {
    return false
  }
}

async function confirmProbeNotice() {
  if (isProbeNoticeDismissed()) return true
  return openProbeNoticeDialog()
}

function onFooterTipClick() {
  if (currentFooterTip.value?.action !== 'probe-notice') return
  openProbeNoticeDialog()
}

function startFooterTipTimer() {
  stopFooterTipTimer()
  footerTipTimer = setInterval(() => {
    footerTipIndex.value = (footerTipIndex.value + 1) % footerScrollTips.length
  }, FOOTER_TIP_INTERVAL_MS)
}

function stopFooterTipTimer() {
  if (!footerTipTimer) return
  clearInterval(footerTipTimer)
  footerTipTimer = null
}

async function confirmLargeBatch(scan: ScanResult): Promise<boolean> {
  const files = scan?.total || 0
  const folders = scan?.shallow_dirs || 0
  if (folders <= SOFT_FOLDER_LIMIT) return true
  try {
    await confirm({
      title: "子文件夹较多",
      message: `所选目录下一至二级共有 ${folders} 个子文件夹（共 ${files} 个文件）。递归扫描需逐个目录请求，继续可能较慢。建议每次只选一部影片或一个子目录。`,
      confirmText: "继续",
      cancelText: "取消",
      danger: false,
    });
    return true
  } catch {
    return false
  }
}

function createFileRunContext(fileList: ProbeFile[]) {
  const nodeMap: Record<string, CrossTransferTreeNode> = {}
  const walk = (nodes: CrossTransferTreeNode[] | null | undefined) => {
    for (const n of nodes || []) {
      if (n.type === 'dir') walk(n.children)
      else if (n.rel_path) nodeMap[n.rel_path] = n
    }
  }
  walk(srcTree.value)
  const orderedPaths = fileList.map(f => f.rel_path)
  const setNodeRun = (relPath: string, run: boolean) => {
    const node = nodeMap[relPath]
    if (!node) return
    if (run) node.state = 'run'
    else delete node.state
  }
  const clearAllRun = () => {
    for (const p of orderedPaths) setNodeRun(p, false)
  }
  const scrollToFile = (relPath: string) => {
    nextTick(() => {
      const root = srcTreeRef.value
      if (!root || !relPath) return
      const el = root.querySelector(`[data-rel-path="${CSS.escape(relPath)}"]`)
      if (el) el.scrollIntoView({ block: 'nearest', behavior: 'smooth' })
    })
  }
  return { nodeMap, orderedPaths, setNodeRun, clearAllRun, scrollToFile }
}

const matrixOpen = ref(false)
const mxSelected = ref<{ route: MatrixRoute; reversed: boolean } | null>(null)
const statusText = computed(() => {
  if (!selectedView.value) return "请选择线路";
  return `已选：${selectedView.value.from.name} → ${selectedView.value.to.name}（${selectedView.value.method_label}）`;
})
const selectedView = computed(() => {
  const sel = mxSelected.value
  if (!sel) return null
  const r = sel.route
  return sel.reversed
    ? { from: r.to, to: r.from, method_label: r.method_label }
    : { from: r.from, to: r.to, method_label: r.method_label }
})
function openMatrix() {
  if (running.value || !curRoute.value) return
  mxSelected.value = { route: curRoute.value, reversed: swapped.value }
  matrixOpen.value = true
}
function onMatrixPatchSelect(route: MatrixRoute, reversed: boolean) {
  mxSelected.value = { route, reversed: Boolean(reversed) }
}
function applyMatrixSelection() {
  const sel = mxSelected.value
  if (!sel || running.value) return
  const reversed = Boolean(sel.route.bidirectional && sel.reversed)
  if (activeId.value !== sel.route.id || swapped.value !== reversed) reset()
  activeId.value = sel.route.id
  swapped.value = reversed
  rememberCurrentRoute()
  matrixOpen.value = false
}
defineExpose({ openMatrix, hasRoute, routeBusy })
function swap() {
  if (running.value || !routeBidirectional.value) return
  swapped.value = !swapped.value
  reset()
  rememberCurrentRoute()
  notify('success', `已交换方向：${srcPan.value.name} → ${dstPan.value.name}`)
}

function stopRun() {
  if (!running.value) return
  phaseStatus.value = ''
  try { abortCtrl.value?.abort() } catch {}
}

function openPicker(mode: PickerMode) {
  const { driver, name } = mode === "src" ? srcPan.value : dstPan.value;
  const accs = accountsFor(driver);
  if (!accs.length) {
    notify("warning", `没有可用的${name || driver}账号，请先到「存储管理」添加`);
    return;
  }
  const cur = mode === "src" ? src.value : dst.value;
  pickerMode.value = mode;
  pickerAccounts.value = accs;
  pickerInitialAccountId.value = Number(cur?.accId || accs[0]?.id || 0) || null;
  pickerInitialPath.value = mode === 'src' ? '' : (dst.value?.path || '');
  pickerOpen.value = true;
}

function onPickerResolve(payload: PickerResolvePayload) {
  pickerOpen.value = false;
  const mode = pickerMode.value;
  // 同驱动（自环/同盘）线路不允许源与目标是同一个账号
  const selfDriver = Boolean(
    curRoute.value && curRoute.value.from.driver === curRoute.value.to.driver,
  );
  const other = mode === "src" ? dst.value : src.value;
  if (selfDriver && other && other.accId === payload.accountId) {
    notify("warning", "同盘秒传请选择两个不同的账号（源与目标不能是同一账号）");
    return;
  }
  if (mode === "src") {
    const selected = Array.isArray(payload.selections) && payload.selections.length
      ? payload.selections
      : [{
        id: payload.parentId,
        path: payload.path,
        ancestorIds: [],
      }]
    src.value = {
      accId: payload.accountId,
      accName: payload.accountName,
      sources: selected.map(item => ({
        parentId: item.id,
        path: item.path || '/',
        ancestorIds: [...(item.ancestorIds || [])],
      })),
    };
    srcTree.value = null;
    probeFiles.value = [];
    scanSummary.value = null;
    scanLimitReason.value = '';
  } else {
    dst.value = {
      accId: payload.accountId,
      accName: payload.accountName,
      parentId: payload.parentId,
      path: payload.path,
    };
  }
  dstTree.value = null;
  resetMetrics();
}

async function scanSource(clearTree = true): Promise<ScanResult | null> {
  if (!src.value || !curRoute.value) return null
  // 重扫失败或取消时，不能让旧清单带着已清除的截断标记进入执行。
  probeFiles.value = []
  if (clearTree) {
    srcTree.value = null
    resetMetrics()
    scanSummary.value = null
    scanLimitReason.value = ''
  }
  phaseStatus.value = '正在扫描源目录…'
  let scan: ScanResult | null = null
  let streamError = ''
  try {
    for await (const msg of scanCrossTransferSourceStream({
      source_account_id: Number(src.value.accId),
      sources: sourceRoots.value.map(item => ({
        parent_id: item.parentId,
        display_path: item.path || '/',
        ancestor_ids: item.ancestorIds || [],
      })),
      method: curRoute.value.method,
    }, abortCtrl.value?.signal) as AsyncGenerator<ScanStreamEvent>) {
      if (msg.event === 'progress') {
        const directories = Number(msg.directories || 0)
        const files = Number(msg.files || 0)
        phaseStatus.value = `正在扫描源目录…已扫描 ${directories} 个目录、${files} 个文件`
      } else if (msg.event === 'end') {
        scan = msg.result
      } else if (msg.event === 'error') {
        streamError = String(msg.message || '扫描失败')
      }
    }
    if (streamError) throw new Error(streamError)
    if (!scan) throw new Error('扫描未返回结果')
    decorateTree(scan.tree)
    srcTree.value = scan.tree
    probeFiles.value = scan.files || []
    scanLimitReason.value = scan.truncated ? (scan.truncated_reason || '扫描结果不完整') : ''
    metrics.total = scan.total
    if (clearTree) {
      metrics.ok = 0
      metrics.no = 0
      metrics.done = 0
    }
    scanSummary.value = buildScanSummary(scan)
    return scan
  } catch (e) {
    if (isAbortError(e)) return null
    notify('error', '扫描失败: ' + errorMessage(e))
    return null
  } finally {
    phaseStatus.value = ''
  }
}

async function probe() {
  if (!src.value || !dst.value || !curRoute.value) return
  if (!(await confirmProbeNotice())) return
  running.value = 'probe'
  abortCtrl.value = new AbortController()
  barWidth.value = 8

  const scan = await scanSource(true)
  if (!scan || !ensureCompleteScan()) {
    running.value = ''
    barWidth.value = 0
    return
  }
  if (!(await confirmLargeBatch(scan))) {
    clearSourceSelection()
    running.value = ''
    barWidth.value = 0
    return
  }

  const orderedProbeFiles = probeFiles.value
  const { nodeMap, orderedPaths, setNodeRun, clearAllRun, scrollToFile } = createFileRunContext(orderedProbeFiles)
  if (orderedPaths.length) {
    setNodeRun(orderedPaths[0], true)
    scrollToFile(orderedPaths[0])
  }

  let processed = 0
  const probeErrors = new Set<string>()
  let streamError = ''
  try {
    for await (const msg of probeCrossTransferStream({
      source_account_id: src.value.accId,
      target_account_id: dst.value.accId,
      target_parent_id: dst.value.parentId,
      method: curRoute.value.method,
      files: orderedProbeFiles.map((f) => ({
        source_file_id: f.source_file_id,
        rel_path: f.rel_path,
        name: f.name,
        size: f.size,
        hash: f.hash,
      })),
    }, abortCtrl.value?.signal) as AsyncGenerator<ProbeStreamEvent>) {
      if (msg.event === "hashing") {
        const relPath = String(msg.rel_path || "");
        if (relPath) {
          setNodeRun(relPath, true);
          scrollToFile(relPath);
        }
      } else if (msg.event === "item") {
        const relPath = String(msg.rel_path || "");
        const node = nodeMap[relPath];
        if (msg.hash) {
          // ProbeStream 按请求顺序逐项返回，同路径的文件不能共用一条哈希记录。
          const file = orderedProbeFiles[processed];
          if (file?.rel_path === relPath) file.hash = String(msg.hash);
          if (node) node.hash = String(msg.hash);
        }
        setNodeRun(relPath, false);
        if (node) {
          node.reuse = msg.reuse;
          delete node.state;
        }
        if (msg.error) probeErrors.add(String(msg.error));
        if (msg.reuse) metrics.ok++;
        else metrics.no++;
        processed++;
        barWidth.value = metrics.total ? Math.round((processed / metrics.total) * 100) : 0;
        const nextPath = orderedPaths[processed];
        if (nextPath) {
          setNodeRun(nextPath, true);
          scrollToFile(nextPath);
        }
      } else if (msg.event === "end") {
        metrics.ok = Number(msg.ok || 0);
        metrics.no = Number(msg.no || 0);
      } else if (msg.event === "error") {
        streamError = String(msg.message || "试探失败")
        notify("error", streamError)
      }
    }
    if (streamError) {
      return
    } else if (probeErrors.size) {
      const detail = Array.from(probeErrors).slice(0, 2).join('；')
      notify('warning', `落盘试探报错：${detail}（可秒传 ${metrics.ok}/${metrics.total}，其余可能为未命中或受落盘限制）`)
    } else {
      notify('success', `试探完成，可秒传 ${metrics.ok}/${metrics.total}`)
    }
  } catch (e) {
    if (isAbortError(e)) notify('warning', '已停止试探')
    else notify('error', '试探失败: ' + errorMessage(e))
  } finally {
    abortCtrl.value = null
    clearAllRun()
    phaseStatus.value = ''
    running.value = ''
    setTimeout(() => { barWidth.value = 0 }, 500)
  }
}

async function start() {
  if (!src.value || !dst.value || !curRoute.value) return
  clearRelayNotice()
  running.value = 'exec'
  abortCtrl.value = new AbortController()
  barWidth.value = 12

  if (!probeFiles.value.length) {
    const scan = await scanSource(false)
    if (!scan || !ensureCompleteScan()) {
      running.value = ''
      barWidth.value = 0
      return
    }
    if (!(await confirmLargeBatch(scan))) {
      clearSourceSelection()
      running.value = ''
      barWidth.value = 0
      return
    }
  } else if (!ensureCompleteScan()) {
    running.value = ''
    barWidth.value = 0
    return
  }

  const files = probeFiles.value
  if (!files.length) {
    notify('warning', '没有可处理的文件')
    running.value = ''
    barWidth.value = 0
    return
  }

  const { nodeMap, orderedPaths, setNodeRun, clearAllRun, scrollToFile } = createFileRunContext(files)
  if (orderedPaths.length) {
    setNodeRun(orderedPaths[0], true)
    scrollToFile(orderedPaths[0])
  }

  const allResults: TransferResult[] = []
  let processed = 0
  barWidth.value = 20
  try {
    for await (const msg of executeCrossTransferStream({
      source_account_id: src.value.accId,
      source_account_name: src.value.accName,
      source_driver_type: srcPan.value.driver,
      target_account_id: dst.value.accId,
      target_account_name: dst.value.accName,
      target_driver_type: dstPan.value.driver,
      target_parent_id: dst.value.parentId,
      target_display_path: dst.value.path,
      method: curRoute.value.method,
      files: files.map(f => ({
        source_file_id: f.source_file_id,
        rel_path: f.rel_path,
        rel_dir: f.rel_dir,
        name: f.name,
        size: f.size,
        hash: f.hash,
      })),
      conflict: effectiveConflict.value,
      fallback: fallback.value === 'on',
    }, abortCtrl.value?.signal) as AsyncGenerator<ExecuteStreamEvent>) {
      if (msg.event === 'start') {
        metrics.done = 0
      } else if (msg.event === 'item') {
        const relPath = msg.rel_path
        allResults.push({
          rel_path: msg.rel_path,
          name: msg.name,
          success: msg.success,
          mode: msg.mode,
          file_id: msg.file_id,
          error: msg.error,
        })
        setNodeRun(relPath, false)
        const node = nodeMap[relPath]
        if (node) {
          if (msg.mode === 'rapid' && msg.success) {
            node.reuse = true
            node.transferred = true
            delete node.relay
            delete node.skipped
            delete node.transferError
          } else if (msg.mode === 'rapid') {
            node.reuse = false
            delete node.transferred
            delete node.relay
            delete node.skipped
            delete node.transferError
          } else if (msg.mode === 'relay') {
            node.relay = true
            delete node.skipped
            delete node.transferError
          } else if (msg.mode === 'skip' && msg.success) {
            node.skipped = true
            delete node.relay
            delete node.transferError
          } else if (msg.mode === 'error') {
            node.transferError = String(msg.error || '传输失败')
            delete node.transferred
            delete node.relay
            delete node.skipped
          }
          delete node.state
        }
        if (msg.mode === 'rapid' && msg.success) {
          metrics.done++
          applyTransferResults([msg])
        }
        processed++
        barWidth.value = files.length ? Math.round(20 + processed / files.length * 75) : 100
        const nextPath = orderedPaths[processed]
        if (nextPath) {
          setNodeRun(nextPath, true)
          scrollToFile(nextPath)
        }
      } else if (msg.event === 'end') {
        metrics.done = msg.rapid_done ?? msg.done ?? metrics.done
        metrics.ok = metrics.done
        const skipped = allResults.filter(r => r.mode === 'skip' && r.success).length
        metrics.no = Math.max(0, files.length - metrics.done - (msg.relay_queued || 0) - skipped)
        const rapidResults = allResults.filter(r => r.mode === 'rapid' && r.success)
        buildDstTree(rapidResults, files)
        markRelayQueued(allResults)
        barWidth.value = 100
        const relayQueued = msg.relay_queued || 0
        const skipText = skipped > 0 ? `，跳过 ${skipped}` : ''
        const message = `秒传完成 ${metrics.done}/${files.length}${skipText}`
        if (relayQueued > 0) {
          relayNotice.value = {
            relayQueued,
          }
        } else {
          notify(metrics.done === files.length ? 'success' : 'warning', message)
        }
      } else if (msg.event === 'error') {
        notify('error', msg.message || '传输失败')
      }
    }
  } catch (e) {
    if (isAbortError(e)) notify('warning', '已停止传输（已处理的文件保留，未处理的已中止）')
    else notify('error', '传输失败: ' + errorMessage(e))
  } finally {
    abortCtrl.value = null
    clearAllRun()
    phaseStatus.value = ''
    running.value = ''
    setTimeout(() => { barWidth.value = 0 }, 600)
  }
}

function decorateTree(nodes: CrossTransferTreeNode[] | null | undefined) {
  for (const n of nodes || []) {
    if (n.type === 'dir') {
      n.open = true
      decorateTree(n.children)
    } else {
      n.transferred = false
      delete n.skipped
      if (n.eligible && n.reuse == null) delete n.reuse
    }
  }
}
function markRelayQueued(results: TransferResult[]) {
  const relayPaths = new Set(results.filter(r => r.mode === 'relay').map(r => r.rel_path))
  const walk = (nodes: CrossTransferTreeNode[] | null | undefined) => {
    for (const n of nodes || []) {
      if (n.type === 'dir') walk(n.children)
      else if (n.rel_path && relayPaths.has(n.rel_path)) {
        n.reuse = false
        n.relay = true
      }
    }
  }
  walk(srcTree.value)
}

function applyTransferResults(results: TransferResult[]) {
  const okPaths = new Set(results.filter(r => r.success).map(r => r.rel_path))
  const walk = (nodes: CrossTransferTreeNode[] | null | undefined) => {
    for (const n of nodes || []) {
      if (n.type === 'dir') walk(n.children)
      else if (n.rel_path && okPaths.has(n.rel_path)) n.transferred = true
    }
  }
  walk(srcTree.value)
}
function buildDstTree(results: TransferResult[], files: ProbeFile[]) {
  const fileByPath = Object.fromEntries(files.map(f => [f.rel_path, f]))
  const tree: CrossTransferTreeNode[] = []
  const ensureDir = (segments: string[]): CrossTransferTreeNode[] => {
    let list = tree
    let parent: CrossTransferTreeNode | null = null
    for (const seg of segments) {
      let node = list.find(x => x.type === 'dir' && x.name === seg)
      if (!node) { node = { id: 'd_' + seg + '_' + list.length, type: 'dir', name: seg, open: true, children: [] }; list.push(node) }
      parent = node
      list = node.children!
    }
    return parent ? parent.children! : tree
  }
  results.filter(r => r.success).forEach((r, idx) => {
    const f = fileByPath[r.rel_path] || {}
    const segments = (f.rel_dir || '').split('/').filter(Boolean)
    const bucket = ensureDir(segments)
    bucket.push({ id: 'f_' + idx, type: 'file', name: r.name, size: f.size || 0 })
  })
  dstTree.value = tree.length ? tree : null
}

function resetMetrics() { metrics.total = 0; metrics.ok = 0; metrics.no = 0; metrics.done = 0 }
function reset() {
  if (running.value) return
  clearRelayNotice()
  phaseStatus.value = ''
  scanSummary.value = null
  scanLimitReason.value = ''
  src.value = null
  dst.value = null
  srcTree.value = null
  dstTree.value = null
  probeFiles.value = []
  barWidth.value = 0
  resetMetrics()
}

function normalizeRouteDirection(route: CrossTransferRoute): CrossTransferRoute {
  if (!route?.bidirectional || route.from?.driver !== '123_open') return route
  return { ...route, from: route.to, to: route.from }
}

async function loadRoutes() {
  routesLoading.value = true
  routesError.value = ""
  const savedRoute = getCrossTransferLastRoute().catch(() => null)
  try {
    routes.value = (await listCrossTransferRoutes()).map(normalizeRouteDirection)
    const direction = (await savedRoute) ?? readCachedRoute()
    if (!direction) return

    const { source_driver: source, target_driver: target } = direction
    const route = routes.value.find(({ from, to, bidirectional }) => (
      (from.driver === source && to.driver === target)
      || (bidirectional && to.driver === source && from.driver === target)
    ))
    if (!route) {
      cacheRoute(null)
      notify('warning', '上次使用的线路已不可用，请重新选择')
      return
    }
    activeId.value = route.id
    swapped.value = route.from.driver !== source
    cacheRoute(direction)
  } catch (e) {
    routesError.value = e instanceof Error ? e.message : String(e)
    notify('error', '获取线路失败: ' + routesError.value)
  } finally {
    routesLoading.value = false
  }
}

function readCachedRoute(): CrossTransferRouteDirection | null {
  try {
    const raw: unknown = JSON.parse(localStorage.getItem(CT_LAST_ROUTE_STORAGE_KEY) || 'null')
    if (raw && typeof raw === 'object') {
      const direction = raw as Partial<CrossTransferRouteDirection>
      if (typeof direction.source_driver === 'string' && typeof direction.target_driver === 'string') {
        return { source_driver: direction.source_driver, target_driver: direction.target_driver }
      }
    }
  } catch {}
  return null
}

function cacheRoute(direction: CrossTransferRouteDirection | null) {
  try {
    if (direction) localStorage.setItem(CT_LAST_ROUTE_STORAGE_KEY, JSON.stringify(direction))
    else localStorage.removeItem(CT_LAST_ROUTE_STORAGE_KEY)
  } catch {}
}

function rememberCurrentRoute() {
  const direction = { source_driver: srcPan.value.driver, target_driver: dstPan.value.driver }
  cacheRoute(direction)
  // 按确认顺序提交，避免快速切换时较早的请求覆盖后续选择。
  pendingRouteSave = pendingRouteSave.then(() => saveCrossTransferLastRoute(direction)).catch(() => {})
}

async function loadAccounts() {
  try {
    accounts.value = await accountsApi.list()
  } catch (e) {
    notify('error', '获取账号失败: ' + (e instanceof Error ? e.message : String(e)))
  }
}

function loadCtSettings() {
  try {
    const raw = localStorage.getItem(CT_SETTINGS_STORAGE_KEY)
    if (!raw) return
    const parsed: unknown = JSON.parse(raw)
    if (!parsed || typeof parsed !== 'object') return
    const data = parsed as { conflict?: unknown; fallback?: unknown }
    if (data.conflict === 'skip' || data.conflict === 'rename' || data.conflict === 'overwrite') conflict.value = data.conflict
    if (data.fallback === 'on' || data.fallback === 'off') fallback.value = data.fallback
  } catch {
  }
}

function saveCtSettings() {
  try {
    localStorage.setItem(CT_SETTINGS_STORAGE_KEY, JSON.stringify({
      conflict: conflict.value,
      fallback: fallback.value,
    }))
  } catch {
  }
}

function updateSettingsDropdownPos() {
  const trigger = settingsTriggerRef.value
  if (!trigger) return
  const rect = trigger.getBoundingClientRect()
  const gap = 8
  const center = rect.left + rect.width / 2
  const left = Math.min(
    Math.max(8, center - SETTINGS_DROPDOWN_WIDTH / 2),
    window.innerWidth - SETTINGS_DROPDOWN_WIDTH - 8
  )
  settingsDropdownStyle.value = {
    position: 'fixed',
    left: `${left}px`,
    top: `${rect.top - gap}px`,
    transform: 'translateY(-100%)',
    width: `${SETTINGS_DROPDOWN_WIDTH}px`,
    zIndex: '100000',
  }
}

function toggleSettingsMenu(e?: Event) {
  e?.stopPropagation()
  settingsOpen.value = !settingsOpen.value
  if (settingsOpen.value) nextTick(() => updateSettingsDropdownPos())
}

function onDocPointerDown(e: Event) {
  if (!settingsOpen.value) return
  const menu = settingsMenuRef.value
  const panel = settingsDropdownRef.value
  const target = e.target instanceof Node ? e.target : null
  if (menu?.contains(target) || panel?.contains(target)) return
  settingsOpen.value = false
}

function onSettingsReposition() {
  if (settingsOpen.value) updateSettingsDropdownPos()
}

watch([conflict, fallback], saveCtSettings)
watch(targetOverwriteUnsupported, (unsupported) => {
  if (unsupported && conflict.value === 'overwrite') conflict.value = 'rename'
})
watch(targetRenameUnsupported, (unsupported) => {
  if (unsupported && conflict.value === 'rename') conflict.value = 'overwrite'
})
watch(showFooterScrollTips, (show) => {
  if (!uiActive) return
  if (show) startFooterTipTimer()
  else stopFooterTipTimer()
})

function activateUi() {
  if (uiActive) return
  uiActive = true
  window.addEventListener('scroll', onSettingsReposition, true)
  window.addEventListener('resize', onSettingsReposition)
  if (showFooterScrollTips.value) startFooterTipTimer()
}

function deactivateUi() {
  if (!uiActive) return
  uiActive = false
  settingsOpen.value = false
  pickerOpen.value = false
  stopFooterTipTimer()
  window.removeEventListener('scroll', onSettingsReposition, true)
  window.removeEventListener('resize', onSettingsReposition)
}

onMounted(() => {
  loadCtSettings()
  loadRoutes()
  loadAccounts()
  document.addEventListener('pointerdown', onDocPointerDown, true)
})
onActivated(activateUi)
onDeactivated(deactivateUi)
onUnmounted(() => {
  abortCtrl.value?.abort()
  deactivateUi()
  document.removeEventListener('pointerdown', onDocPointerDown, true)
})
</script>

<style scoped>
.cross-transfer {
  height: 100%;
  min-height: 0;
  display: flex;
  flex-direction: column;
  color: var(--text);
  --card-bg: var(--surface);
  --app-bg: var(--bg);
  --border-color: var(--border);
  --text-main: var(--text);
  --text-secondary: var(--text-muted);
  --text-regular: var(--text-regular);
  --primary-color: var(--brand);
  --primary-color-end: var(--brand-end);
}.logo-chip { display: inline-flex; align-items: center; justify-content: center; flex: 0 0 auto; }.logo-chip img { object-fit: contain; border-radius: var(--radius-sm); }.logo-chip.s26 { width: 26px; height: 26px; }.logo-chip.s26 img { width: 26px; height: 26px; }.transfer-topbar .logo-chip.s26 { width: 36px; height: 36px; }.transfer-topbar .logo-chip.s26 img { width: 36px; height: 36px; }.transfer-shell {
  margin-top: 0;
  flex: 1;
  display: flex;
  flex-direction: column;
  min-height: 0;
  background: var(--card-bg);
  border: 1px solid var(--border-color);
  border-radius: var(--radius-lg);
  box-shadow: var(--shadow-soft);
  overflow: hidden;
}.transfer-topbar {
  display: grid;
  grid-template-columns: 1fr auto 1fr;
  align-items: center;
  gap: 10px;
  padding: 10px 14px;
  background: color-mix(in srgb, var(--app-bg) 55%, var(--card-bg));
  border-bottom: 1px solid var(--border-color);
}.tb-side { position: relative; isolation: isolate; display: flex; align-items: center; gap: 8px; min-width: 0; padding: 0; border: 0; background: transparent; color: inherit; font: inherit; text-align: left; cursor: pointer; }
.tb-side:disabled { cursor: not-allowed; }
.tb-side:disabled .tb-change { color: var(--text-muted); }
.tb-side.tb-dst { justify-content: flex-end; text-align: right; }.tb-side:focus-visible { outline: 2px solid var(--primary-color); outline-offset: 3px; border-radius: var(--radius-sm); }.tb-side::before { content: ""; position: absolute; inset: -8px -10px; z-index: 0; border-radius: var(--radius-md); background: transparent; transition: background-color .15s ease; pointer-events: none; }.tb-side > * { position: relative; z-index: 1; }.tb-side:enabled:hover::before, .tb-side:focus-visible::before { background: color-mix(in srgb, var(--primary-color) 7%, transparent); }.tb-main { flex: 1; min-width: 0; display: grid; gap: 3px; }.tb-name-row { display: flex; align-items: center; gap: 8px; min-width: 0; }.tb-dst .tb-name-row { justify-content: flex-end; }.tb-name { min-width: 0; display: block; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; font-size: 15px; font-weight: 700; line-height: 1.25; }.tb-meta { display: flex; align-items: center; gap: 7px; min-width: 0; color: var(--text-secondary); font-size: 11px; line-height: 1.35; }.tb-path { min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }.tb-dst .tb-main { text-align: right; }.tb-dst .tb-meta { justify-content: flex-end; }.tb-change { display: inline-flex; align-items: center; gap: 5px; flex: none; margin-left: 8px; color: var(--primary-color); font-size: 11px; line-height: 1; white-space: nowrap; }.tb-change .lp-svg-icon { width: 10px; height: 10px; }.tb-dst .tb-change { margin-left: 0; margin-right: 8px; }.tb-dst .tb-change .lp-svg-icon { transform: rotate(180deg); }.panel-role { flex-shrink: 0; display: inline-flex; align-items: center; padding: 2px 7px; border: 1px solid transparent; border-radius: 6px; font-size: 10.5px; font-weight: 650; line-height: 1.45; letter-spacing: .02em; }.tb-src .panel-role { background: rgba(76,116,223,.09); border-color: rgba(76,116,223,.1); color: #315cc8; }.dst-role { background: rgba(255,140,66,.1); border-color: rgba(194,65,12,.1); color: #b45309; }.tb-mid {
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: 3px;
  flex-shrink: 0;
  padding: 0 4px;
  min-height: 46px;
}.tb-flow {
  width: 32px;
  height: 32px;
  border-radius: var(--radius-md);
  display: grid;
  place-items: center;
  font-size: 12px;
  color: var(--primary-color);
  background: rgba(76,116,223,.08);
  border: 1px solid rgba(76,116,223,.14);
}.tb-swap {
  width: 32px;
  height: 32px;
  border-radius: var(--radius-md);
  border: 1px solid rgba(76,116,223,.14);
  background: rgba(76,116,223,.08);
  color: var(--primary-color);
  font-size: 12px;
  cursor: pointer;
  display: grid;
  place-items: center;
  transition: background .2s ease, border-color .2s ease;
}.tb-swap:hover {
  background: rgba(76,116,223,.16);
  border-color: rgba(76,116,223,.3);
}.tb-swap-hint { font-size: 10px; color: var(--text-secondary); white-space: nowrap; line-height: 1; }.transfer-body { flex: 1; min-height: 0; display: grid; grid-template-columns: 1fr 1fr; align-items: stretch; }.panel { background: var(--card-bg); min-width: 0; overflow: hidden; display: flex; flex-direction: column; }.panel.src { border-right: 1px solid var(--border-color); }.tree { flex: 1; min-height: 0; height: auto; padding: 6px; overflow: auto; }.tree-host { position: relative; }.tree-empty { color: var(--text-secondary); padding: 28px 12px; text-align: center; }.tree-scan-banner {
  display: flex; align-items: flex-start; gap: 8px;
  margin: 4px 6px 8px; padding: 8px 10px; border-radius: var(--radius-md);
  font-size: 12px; line-height: 1.45; color: var(--text-secondary);
  background: rgba(76,116,223,.06); border: 1px solid rgba(76,116,223,.12);
}.tree-scan-banner i { margin-top: 2px; color: var(--primary-color); flex-shrink: 0; }.tree-scan-banner.warn { color: #b45309; background: rgba(245,158,11,.08); border-color: rgba(245,158,11,.22); }.tree-scan-banner.warn i { color: #d97706; }.tree-phase-fill {
  position: absolute; inset: 0; z-index: 2;
  display: flex; align-items: center; justify-content: center;
  background: color-mix(in srgb, var(--card-bg) 88%, transparent);
}.tree-phase-card {
  display: flex; flex-direction: column; align-items: center; gap: 8px;
  width: min(520px, calc(100% - 24px)); padding: 8px 12px; text-align: center;
}.tree-phase-spin { color: var(--primary-color); }.tree-phase-title { margin: 0; max-width: 100%; white-space: nowrap; font-size: 14px; font-weight: 600; color: var(--text-main); }.tree-phase-sub { margin: 0; font-size: 12px; line-height: 1.45; color: var(--text-secondary); }.tree-phase-bar {
  width: 160px; height: 4px; border-radius: var(--radius-pill); overflow: hidden;
  background: var(--app-bg); border: 1px solid var(--border-color);
}.tree-phase-bar-indeterminate {
  width: 40%; height: 100%; border-radius: var(--radius-pill);
  background: linear-gradient(90deg, var(--primary-color), var(--primary-color-end));
  animation: ct-scan-bar 1.2s ease-in-out infinite;
}@keyframes ct-scan-bar {
  0% { transform: translateX(-120%); }
  100% { transform: translateX(320%); }
}.ct-footer {
  margin-top: 0;
  background: linear-gradient(180deg, var(--card-bg), color-mix(in srgb, var(--app-bg) 40%, var(--card-bg)));
  border: 0;
  border-top: 1px solid var(--border-color);
  border-radius: 0;
  box-shadow: none;
  overflow: visible;
}.ct-footer-bar {
  display: flex;
  align-items: center;
  gap: 14px;
  padding: 12px 16px;
}.ct-footer-left {
  flex: 0 0 auto;
  min-width: 0;
}.ct-footer-center {
  flex: 1 1 auto;
  min-width: 0;
  display: flex;
  align-items: center;
  justify-content: flex-start;
  padding: 0 6px;
}.ft-center-progress {
  width: 100%;
  display: flex;
  flex-direction: column;
  gap: 4px;
}.ft-prog-hint {
  margin: 0;
  font-size: 12px;
  line-height: 1.35;
  color: var(--text-secondary);
}.ct-footer-center .ft-prog-row {
  width: 100%;
  max-width: none;
  margin-top: 0;
}.ct-footer-scroll-hint {
  flex: 1;
  width: 100%;
  min-width: 0;
  border: 1px solid rgba(76,116,223,.14);
  background: rgba(76,116,223,.06);
  border-radius: var(--radius-md);
  padding: 6px 10px;
  color: var(--text-secondary);
  font-size: 13px;
  line-height: 1.35;
  text-align: left;
}.ct-footer-scroll-hint.is-clickable {
  cursor: pointer;
  transition: background .15s ease, border-color .15s ease;
}.ct-footer-scroll-hint.is-clickable:hover {
  background: rgba(76,116,223,.1);
  border-color: rgba(76,116,223,.28);
}.ct-footer-scroll-text {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  min-width: 0;
}.ct-footer-scroll-text i {
  color: var(--primary-color);
  flex-shrink: 0;
}.ct-tip-fade-enter-active,
.ct-tip-fade-leave-active {
  transition: opacity .28s ease;
}.ct-tip-fade-enter-from,
.ct-tip-fade-leave-to {
  opacity: 0;
}.ct-footer-center .ct-relay-inline-hint {
  flex: 1;
  width: 100%;
  min-width: 0;
  white-space: normal;
}.ct-footer-center .ct-relay-inline-hint > span {
  white-space: normal;
  line-height: 1.35;
}.ft-stats { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; }.ft-item { display: inline-flex; align-items: baseline; gap: 4px; white-space: nowrap; }.ft-item .n {
  font-size: 22px; font-weight: 700; letter-spacing: -.02em;
  font-variant-numeric: tabular-nums; color: var(--text-main); line-height: 1;
}.ft-item .n.ok { color: #16a34a; }.ft-item .n.no { color: #94a3b8; }.ft-item .n.relay { color: #2563eb; }.ft-item .l { font-size: 11px; color: var(--text-secondary); }.ft-sep { width: 2px; height: 2px; border-radius: 50%; background: #cbd5e1; flex-shrink: 0; }.ft-prog-row {
  display: flex;
  align-items: center;
  gap: 8px;
}.ft-track {
  flex: 1;
  height: 2px;
  border-radius: var(--radius-pill);
  background: #dde3ea;
  overflow: hidden;
}.ft-track > i {
  display: block;
  height: 100%;
  border-radius: var(--radius-pill);
  background: #16a34a;
  transition: width .18s ease;
}.ft-pct {
  font-size: 12px;
  font-weight: 700;
  color: #16a34a;
  min-width: 36px;
  text-align: right;
  font-variant-numeric: tabular-nums;
}.footer-island {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 0;
  flex-shrink: 0;
  border: 0;
  background: transparent;
  box-shadow: none;
}

.ct-action-group {
  display: flex;
  flex: none;
  width: 176px;
  height: 38px;
  border-radius: 10px;
  overflow: hidden;
}
.ct-action-group .ct-btn {
  justify-content: center;
  flex: 1 1 50%;
  min-width: 0;
  height: 38px;
  padding: 0 8px;
  border: 0;
  border-radius: 0;
  font-size: 12px;
}
.ct-action-group .ct-btn:first-child { border-radius: 10px 0 0 10px; }
.ct-action-group .ct-btn:last-child { border-radius: 0 10px 10px 0; }
.ct-action-probe:not(:disabled):not(.ct-btn-danger) { background: linear-gradient(135deg, var(--primary-color), var(--primary-color-end)); color: #fff; }
.ct-action-transfer:not(:disabled):not(.ct-btn-danger) { background: linear-gradient(135deg, #16a34a, #22c55e); color: #fff; }
.ct-action-group .ct-btn + .ct-btn { box-shadow: inset 1px 0 0 rgba(255,255,255,.28); }
.ct-action-probe:not(:disabled):not(.ct-btn-danger):hover,
.ct-action-transfer:not(:disabled):not(.ct-btn-danger):hover { filter: brightness(.96); }
.ct-action-group .ct-btn:disabled { opacity: 1; background: var(--surface-sunken); border: 1px solid var(--border); color: var(--text-muted); box-shadow: none; filter: none; }
.ct-action-group .ct-btn:disabled + .ct-btn:disabled { border-left-color: var(--border); }.footer-island .ct-settings-trigger { border: none; background: transparent; box-shadow: none; }.ct-relay-inline-hint {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  padding: 6px 10px;
  border-radius: var(--radius-md);
  border: 1px solid rgba(37, 99, 235, .18);
  background: rgba(37, 99, 235, .06);
  color: #2563eb;
  font-size: 13px;
  line-height: 1.35;
  text-decoration: none;
  transition: background .15s ease, border-color .15s ease;
}.ct-relay-inline-hint:hover {
  background: rgba(37, 99, 235, .1);
  border-color: rgba(37, 99, 235, .32);
}.ct-relay-inline-hint > span {
  color: var(--text-secondary);
}.ct-relay-inline-arrow {
  flex-shrink: 0;
  font-size: 11px;
  opacity: .75;
}.ct-settings-menu { position: relative; flex: 0 0 auto; }.ct-settings-trigger {
  width: 38px; height: 38px; border: 1px solid var(--border-color); border-radius: var(--radius-md);
  background: var(--card-bg); color: var(--text-secondary); cursor: pointer;
  display: inline-flex; align-items: center; justify-content: center;
}.ct-settings-trigger:hover { color: var(--primary-color); border-color: rgba(76,116,223,.35); }.ct-settings-dropdown {
  padding: 12px;
  border-radius: var(--radius-lg);
  background:
    linear-gradient(180deg, color-mix(in srgb, var(--surface) 92%, #fff), var(--surface));
  border: 1px solid var(--border);
  box-shadow: 0 14px 34px rgba(15,23,42,.14), 0 2px 8px rgba(15,23,42,.07);
}.ct-settings-dropdown-portal {
  position: fixed;
  z-index: 2000;
}.ct-settings-panel {
  display: flex;
  flex-direction: column;
  gap: 10px;
}.ct-settings-block {
  display: flex;
  flex-direction: column;
  gap: 6px;
}.ct-settings-label {
  font-size: 12px;
  font-weight: 700;
  color: var(--text-muted);
}.ct-settings-seg {
  display: flex;
  gap: 3px;
  padding: 3px;
  border-radius: var(--radius-md);
  background: color-mix(in srgb, var(--bg) 86%, var(--surface));
  border: 1px solid var(--border);
}.ct-settings-opt {
  flex: 1;
  height: 32px;
  border: none;
  border-radius: var(--radius-sm);
  background: transparent;
  color: var(--text-muted);
  font-size: 12px;
  font-weight: 600;
  cursor: pointer;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  transition: background .15s ease, color .15s ease, box-shadow .15s ease;
}.ct-settings-opt:hover:not(.active) {
  color: var(--text);
  background: color-mix(in srgb, var(--surface) 70%, transparent);
}.ct-settings-opt.active {
  background: var(--surface);
  color: var(--brand);
  box-shadow: 0 1px 5px rgba(15,23,42,.1);
}.ct-settings-opt:disabled {
  cursor: not-allowed;
  opacity: .45;
}.ct-settings-fallback-hint {
  margin: 0;
  font-size: 11px;
  line-height: 1.4;
  color: var(--text-muted);
}.ct-btn { display: inline-flex; align-items: center; gap: 8px; padding: 10px 16px; border: 1px solid var(--border-color); border-radius: var(--radius-md); background: var(--card-bg); color: var(--text-regular); font-size: 14px; font-weight: 600; cursor: pointer; transition: filter .2s, opacity .2s; white-space: nowrap; }.ct-btn:disabled { opacity: .5; cursor: not-allowed; }.ct-btn-danger { background: rgba(239,68,68,.1); border-color: rgba(239,68,68,.3); color: #dc2626; }.ct-btn-danger:not(:disabled):hover { background: rgba(239,68,68,.18); }:global(:root[data-theme="dark"]) .cross-transfer {
}:global(:root[data-theme="dark"]) .ct-settings-dropdown-portal {
  background:
    linear-gradient(180deg, color-mix(in srgb, var(--surface) 92%, #1f2937), var(--surface));
  border-color: color-mix(in srgb, var(--border) 80%, #fff);
  box-shadow: 0 18px 42px rgba(0,0,0,.42), 0 2px 8px rgba(0,0,0,.24);
}:global(:root[data-skin="brutal"]) .ct-settings-dropdown-portal {
  border: var(--brutal-bw) solid var(--brutal-ink);
  border-radius: 0;
  background: #fff;
  color: var(--brutal-ink);
  box-shadow: 4px 4px 0 var(--brutal-ink);
}:global(:root[data-skin="brutal"]) .ct-settings-label,
:global(:root[data-skin="brutal"]) .ct-settings-fallback-hint {
  color: var(--brutal-ink);
}:global(:root[data-skin="brutal"]) .ct-settings-seg {
  border: var(--brutal-bw) solid var(--brutal-ink);
  border-radius: 0;
  background: var(--brutal-ink);
  padding: 0;
  gap: 0;
}:global(:root[data-skin="brutal"]) .ct-settings-opt {
  border-radius: 0;
  color: var(--brutal-yellow);
  font-weight: 800;
  box-shadow: none;
}:global(:root[data-skin="brutal"]) .ct-settings-opt + .ct-settings-opt {
  border-left: var(--brutal-bw) solid var(--brutal-ink);
}:global(:root[data-skin="brutal"]) .ct-settings-opt:hover:not(.active) {
  background: color-mix(in srgb, #fff 12%, var(--brutal-ink));
  color: var(--brutal-yellow);
}:global(:root[data-skin="brutal"]) .ct-settings-opt.active {
  background: var(--brutal-yellow);
  color: var(--brutal-ink);
  box-shadow: none;
}.route-state {
  flex: 1;
  min-height: 0;
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: 8px;
  padding: 28px;
  border: 1px solid var(--border-color);
  border-radius: var(--radius-lg);
  background: var(--card-bg);
  color: var(--text-secondary);
  text-align: center;
}
.route-state strong { color: var(--text-main); font-size: 14px; }
.route-state span { max-width: 420px; font-size: 12px; line-height: 1.55; }
.route-state__btn { margin-top: 6px; padding: 8px 14px; border: 1px solid var(--border-color); border-radius: 8px; background: var(--card-bg); color: var(--text-regular); font-size: 12px; font-weight: 600; cursor: pointer; }
.route-state__btn:hover { border-color: color-mix(in srgb, var(--primary-color) 35%, var(--border-color)); color: var(--primary-color); }
.route-onboarding { flex: 1; min-height: 0; display: flex; }
.route-onboarding .mx-shell--inline { width: 100%; max-height: none; height: 100%; border-radius: var(--radius-lg); box-shadow: none; }
.route-onboarding .mx-shell--light {
  color: var(--text);
  background: #f8fbff;
  border: 1px solid var(--border-color);
  box-shadow: none;
}
.mx-shell--light .mx-bar { color: var(--text); border-bottom: 1px solid var(--border-color); padding-bottom: 12px; }
.mx-shell--light .mx-title { color: var(--text); }
.mx-shell--light .mx-status { color: var(--text-secondary); }
.mx-shell--light .mx-scroll { color: var(--text); }
.mx-shell--light .mx-foot { border-top: 1px solid var(--border-color); }
.mx-shell--light .mx-btn { border-color: var(--border-color); background: var(--card-bg); color: var(--text-secondary); }
.mx-shell--light .mx-btn.go { border-color: transparent; background: linear-gradient(135deg, var(--primary-color), var(--primary-color-end)); color: #fff; box-shadow: 0 5px 14px rgba(76, 116, 223, 0.22); }
.mx-shell--light .mx-btn.go:disabled { opacity: 1; background: var(--surface-sunken); border-color: var(--border-color); color: var(--text-muted); box-shadow: none; }
.route-onboarding .mx-scroll {
  flex: 1;
  min-height: 0;
  display: flex;
  flex-direction: column;
}
/* 有剩余高度时上下均分；星图高于容器时 auto margin 归零，仍从顶部开始滚动。 */
.route-onboarding .mx-scroll > * { width: 100%; margin-block: auto; }

.tb-side.mobile-endpoint,
.mobile-swap-row { display: none; }

@media (max-width: 1080px) {
  .transfer-topbar { display: none; }
  .tb-side.mobile-endpoint {
    display: flex;
    width: 100%;
    min-height: 58px;
    padding: 10px 14px;
    border-bottom: 1px solid var(--border-color);
    background: var(--card-bg);
  }
  .mobile-swap-row {
    display: flex;
    align-items: center;
    justify-content: center;
    gap: 6px;
    min-height: 42px;
    padding: 3px 0;
    border-bottom: 1px solid var(--border-color);
    background: var(--card-bg);
  }
  .mobile-swap-row .tb-swap .lp-svg-icon,
  .mobile-swap-row .tb-flow .lp-svg-icon {
    transform: rotate(90deg);
  }
  .transfer-shell { flex: none; }
  .transfer-body { flex: none; }
  .tree { flex: none; height: 300px; }
  .cross-transfer { height: auto; }
  .tb-side.tb-src, .tb-side.tb-dst { justify-content: flex-start; }
  .tb-dst { text-align: left; }
  .tb-dst .logo-chip { order: 1; }
  .tb-dst .tb-main { order: 2; text-align: left; }
  .tb-dst .tb-name-row { justify-content: flex-start; }
  .tb-dst .tb-name { order: 1; }
  .tb-dst .panel-role { order: 2; }
  .tb-dst .tb-meta { justify-content: flex-start; }
  .tb-dst .tb-path { order: 1; }
  .tb-dst .tb-change { order: 2; margin-left: 8px; margin-right: 0; }
  .tb-dst .tb-change .lp-svg-icon { transform: none; }
  .tb-swap-hint { display: none; }
  .transfer-body { grid-template-columns: 1fr; }
  .panel.src { border-right: none; border-bottom: 1px solid var(--border-color); }
  .ct-footer-bar {
    display: grid;
    grid-template-columns: minmax(0, 1fr);
    gap: 10px;
    padding: 11px 14px;
  }
  .ct-footer-left { width: 100%; }
  .ft-stats { width: 100%; justify-content: space-between; gap: 6px; }
  .ct-footer-center {
    width: 100%;
    padding: 0;
    order: initial;
  }
  .ct-footer-center .ft-prog-row { max-width: 100%; }
  .footer-island {
    display: flex;
    width: 100%;
    margin-left: 0;
    justify-content: flex-end;
    flex-wrap: nowrap;
  }
  .footer-island .ct-settings-menu { margin-right: auto; }
}/* ===== 秒传航线图弹层：整套深色（与航线画布一体，参照演示） ===== */
.mx-shell {
  display: flex;
  flex-direction: column;
  width: min(860px, 96vw);
  max-height: 90vh;
  border-radius: var(--radius-md); /* 与 AppModal bare 外壳圆角一致，避免四角露白 */
  overflow: hidden;
  background: radial-gradient(1100px 500px at 50% -10%, #1a2f55 0%, #101f3b 48%, #0b1730 100%);
  box-shadow: 0 26px 70px rgba(2, 6, 23, 0.55);
}
.mx-bar {
  display: grid;
  grid-template-columns: 1fr auto 1fr;
  align-items: center;
  gap: 12px;
  padding: 18px 22px 6px;
  color: #dbe6ff;
}
.mx-title {
  justify-self: start;
  min-width: 0;
}
.mx-status {
  justify-self: center;
  max-width: 100%;
  min-width: 0;
  text-align: center;
  font-size: 13px;
  color: #9fb0d6;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.mx-x {
  justify-self: end;
  margin-left: 0;
}
.mx-title {
  font-size: 16px;
  font-weight: 750;
  letter-spacing: 0.02em;
  color: #dbe6ff;
}
.mx-x {
  width: 30px;
  height: 30px;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  border: 0;
  border-radius: var(--radius-sm);
  background: transparent;
  color: #7f93c4;
  cursor: pointer;
  font-size: 16px;
}
.mx-x:hover { color: #fff; background: rgba(140, 170, 255, 0.14); }
.mx-scroll {
  overflow-y: auto;
  padding: 6px 22px 0;
  color: #dbe6ff;
}
.mx-scroll::-webkit-scrollbar { width: 8px; }
.mx-scroll::-webkit-scrollbar-thumb { background: rgba(140, 170, 255, 0.25); border-radius: 4px; }

.mx-foot {
  display: flex;
  align-items: center;
  justify-content: center;
  padding: 10px 22px 18px;
}
.mx-btn {
  border: 1px solid rgba(140, 170, 255, 0.3);
  background: transparent;
  color: #9fb0d6;
  border-radius: var(--radius-control);
  padding: 9px 18px;
  font-size: 13px;
  font-weight: 600;
  cursor: pointer;
}
.mx-btn.go {
  border-color: transparent;
  color: #fff;
  background: linear-gradient(160deg, #5c83ec, #3f63d6);
  box-shadow: 0 8px 24px rgba(76, 116, 223, 0.45);
}
.mx-btn.go:disabled { opacity: 0.35; cursor: not-allowed; box-shadow: none; }

@media (max-width: 640px) {
  .mx-shell {
    width: calc(100vw - 40px);
    max-height: calc(100dvh - 24px);
  }
  .mx-bar {
    grid-template-columns: minmax(0, 1fr) auto;
    gap: 6px 10px;
    padding: 14px 12px 4px;
  }
  .mx-title {
    grid-column: 1;
    grid-row: 1;
  }
  .mx-status {
    grid-column: 1 / -1;
    grid-row: 2;
    justify-self: stretch;
    text-align: left;
  }
  .mx-x {
    grid-column: 2;
    grid-row: 1;
  }
  .mx-scroll {
    min-height: 0;
    padding: 6px 8px 0;
  }
  .mx-foot {
    padding: 8px 12px 12px;
  }
  .mx-btn.go {
    width: 100%;
  }
}
</style>
