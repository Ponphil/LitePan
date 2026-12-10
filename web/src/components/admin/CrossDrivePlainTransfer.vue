<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from "vue";
import { accountsApi } from "@/api/accounts";
import type { Account } from "@/api/types";
import { enqueueCrossTransferPlainStream, type CrossTransferPlainEnqueueResult } from "@/api/crossTransfer";
import type { FolderSelection } from "@/components/file/FolderSelector.vue";
import { getApiErrorMessage } from "@/api/client";
import { toast } from "@/composables/useToast";
import FolderPickerModal from "@/components/file/FolderPickerModal.vue";
import DriverIcon from "@/components/driver/DriverIcon.vue";
import "@/styles/cross-transfer.css";
import SvgIcon from "@/components/icons/SvgIcon.vue";

/**
 * 跨盘普传：不探测指纹、不尝试秒传，直接「源盘下载到服务器临时目录 → 上传落盘」。
 * 服务端一次性枚举源目录并创建持久化 relay 任务（POST /cross-transfer/plain-enqueue），
 * 入队即返回、进度在任务面板查看，关闭页面不影响。
 * 外壳样式与「跨盘秒传」共用 styles/cross-transfer.css（根节点挂 xfer-ui）。
 */

type Conflict = "skip" | "rename" | "overwrite";

interface SourceSel {
  parentId: string;
  name: string;
  path: string;
  ancestorIds: string[];
}

interface DstSel {
  accId: number;
  accName: string;
  accDriverType: string;
  parentId: string;
  path: string;
}

const accounts = ref<Account[]>([]);
const src = ref<{ accId: number; accName: string; accDriverType: string; sources: SourceSel[] } | null>(null);
const dst = ref<DstSel | null>(null);
const conflict = ref<Conflict>("skip");
const running = ref(false);
const result = ref<CrossTransferPlainEnqueueResult | null>(null);
const enqueueProgress = ref({ stage: "", directories: 0, files: 0, total: 0, processed: 0, enqueued: 0, skipped: 0, failed: 0 });
const enqueuePercent = computed(() => enqueueProgress.value.total > 0
  ? Math.min(100, Math.round((enqueueProgress.value.processed * 100) / enqueueProgress.value.total))
  : 0);
const plainMetrics = computed(() => {
  if (result.value) {
    return {
      files: result.value.enqueued + result.value.skipped + result.value.failed,
      enqueued: result.value.enqueued,
      skipped: result.value.skipped,
      failed: result.value.failed,
    };
  }
  return {
    files: enqueueProgress.value.total || enqueueProgress.value.files,
    enqueued: enqueueProgress.value.enqueued,
    skipped: enqueueProgress.value.skipped,
    failed: enqueueProgress.value.failed,
  };
});
const tasksHref = "/?taskPanel=relay";

const pickerOpen = ref(false);
const pickerMode = ref<"src" | "dst">("src");
const pickerAccounts = ref<Account[]>([]);
const pickerInitialAccountId = ref<number | null>(null);
const pickerInitialPath = ref("");
const pickerMulti = ref(false);
const pickerLocationMode = ref<"root" | "preserve">("root");

const settingsOpen = ref(false);
const settingsMenuRef = ref<HTMLElement | null>(null);

function toggleSettings() {
  settingsOpen.value = !settingsOpen.value;
}

function onDocPointerDown(e: PointerEvent) {
  const root = settingsMenuRef.value;
  if (settingsOpen.value && root && !root.contains(e.target as Node)) {
    settingsOpen.value = false;
  }
}

onMounted(() => document.addEventListener("pointerdown", onDocPointerDown));
onUnmounted(() => document.removeEventListener("pointerdown", onDocPointerDown));

const accountsLoaded = ref(false);

const srcAccount = computed(() => accounts.value.find((account) => account.id === src.value?.accId));
const dstAccount = computed(() => accounts.value.find((account) => account.id === dst.value?.accId));
const srcPathLabel = computed(() => {
  if (!src.value?.sources.length) return "选择源盘账号 · 目录";
  if (src.value.sources.length === 1) return src.value.sources[0].path || "/";
  return `已选 ${src.value.sources.length} 个目录`;
});
const srcPathTitle = computed(() =>
  src.value?.sources.map((item) => item.path || "/").join("\n") || "选择源盘账号 · 目录",
);
const dstPathLabel = computed(() => dst.value?.path || "选择落盘账号 · 目录");

async function loadAccounts(force = false) {
  if (accountsLoaded.value && !force) return;
  try {
    accounts.value = await accountsApi.list();
    accountsLoaded.value = true;
  } catch (e) {
    toast.error(getApiErrorMessage(e, "加载账号列表失败"));
  }
}
void loadAccounts();

function accountById(id: number | null) {
  return accounts.value.find((a) => a.id === id) || null;
}

function openPicker(mode: "src" | "dst") {
  const list = accounts.value.filter((a) => a.is_active !== false);
  if (!list.length) {
    toast.warning("没有可用账号，请先到「存储管理」添加");
    return;
  }
  pickerMode.value = mode;
  pickerAccounts.value = list;
  pickerMulti.value = mode === "src";
  pickerLocationMode.value = mode === "src" ? "root" : "preserve";
  if (mode === "src") {
    pickerInitialAccountId.value = src.value?.accId ?? list[0]?.id ?? null;
    pickerInitialPath.value = "";
  } else {
    pickerInitialAccountId.value = dst.value?.accId ?? list[0]?.id ?? null;
    pickerInitialPath.value = dst.value?.path || "";
  }
  pickerOpen.value = true;
}

function onPickerResolve(payload: {
  accountId: number;
  accountName: string;
  parentId: string;
  path: string;
  selections?: FolderSelection[];
}) {
  pickerOpen.value = false;
  const acc = accountById(payload.accountId);
  if (pickerMode.value === "src") {
    const selected: SourceSel[] =
      Array.isArray(payload.selections) && payload.selections.length
        ? payload.selections.map((item) => ({
            parentId: item.id,
            name: item.name || item.path?.split("/").filter(Boolean).pop() || "根目录",
            path: item.path || "/",
            ancestorIds: [...(item.ancestorIds || [])],
          }))
        : [{
            parentId: payload.parentId,
            name: payload.path.split("/").filter(Boolean).pop() || "根目录",
            path: payload.path,
            ancestorIds: [],
          }];
    src.value = {
      accId: payload.accountId,
      accName: payload.accountName || acc?.name || String(payload.accountId),
      accDriverType: acc?.driver_type || "",
      sources: selected,
    };
    toast.success(`已选择 ${selected.length} 个源目录`);
  } else {
    dst.value = {
      accId: payload.accountId,
      accName: payload.accountName || acc?.name || String(payload.accountId),
      accDriverType: acc?.driver_type || "",
      parentId: payload.parentId, // 根目录时为空串（后端按落盘根处理）
      path: payload.path || "/",
    };
  }
}

function swapSides() {
  if (!src.value || !dst.value) {
    toast.warning("请先分别选择来源与目标");
    return;
  }
  const s = src.value;
  const d = dst.value;
  src.value = {
    accId: d.accId,
    accName: d.accName,
    accDriverType: d.accDriverType,
    sources: [{ parentId: d.parentId, name: d.path.split("/").filter(Boolean).pop() || "根目录", path: d.path, ancestorIds: [] }],
  };
  dst.value = { accId: s.accId, accName: s.accName, accDriverType: s.accDriverType, parentId: s.sources[0]?.parentId || "", path: s.sources[0]?.path || "/" };
}

const canStart = computed(() => {
  if (running.value) return false;
  if (!src.value?.sources.length) return false;
  // 目标允许为网盘根目录（parentId 为空串时后端按根处理），只要已选账号即可。
  return Boolean(dst.value?.accId);
});

async function startTransfer() {
  if (!canStart.value || !src.value || !dst.value) return;
  running.value = true;
  result.value = null;
  enqueueProgress.value = { stage: "scan", directories: 0, files: 0, total: 0, processed: 0, enqueued: 0, skipped: 0, failed: 0 };
  try {
    let res: CrossTransferPlainEnqueueResult | null = null;
    for await (const message of enqueueCrossTransferPlainStream({
      source_account_id: src.value.accId,
      source_account_name: src.value.accName,
      source_driver_type: src.value.accDriverType,
      target_account_id: dst.value.accId,
      target_account_name: dst.value.accName,
      target_driver_type: dst.value.accDriverType,
      target_parent_id: dst.value.parentId,
      target_display_path: dst.value.path,
      sources: src.value.sources.map((item) => ({
        parent_id: item.parentId,
        display_path: item.path || "/",
        ancestor_ids: item.ancestorIds,
      })),
      conflict: conflict.value,
    })) {
      if (message.event === "progress") {
        Object.assign(enqueueProgress.value, message);
      } else if (message.event === "end") {
        res = message.result as CrossTransferPlainEnqueueResult;
      } else if (message.event === "error") {
        throw new Error(String(message.message || "创建跨盘普传任务失败"));
      }
    }
    if (!res) throw new Error("创建任务未返回结果");
    result.value = res;
    const parts = [
      res.enqueued > 0 ? `已入队 ${res.enqueued} 个任务` : "",
      res.skipped > 0 ? `跳过 ${res.skipped} 个同名` : "",
      res.failed > 0 ? `${res.failed} 个失败` : "",
    ].filter(Boolean);
    toast.success((parts.length ? parts.join("，") + "；" : "") + "可在任务面板查看进度");
    if (res.truncated) {
      toast.warning(res.message || "枚举未完整（超出数量限制），已完成部分入队");
    } else if (res.failed > 0) {
      toast.warning(
        res.failed_name
          ? `失败示例：${res.failed_name} — ${res.failed_message}`
          : `${res.failed} 个文件入队失败`,
      );
    }
  } catch (e) {
    toast.error(getApiErrorMessage(e, "创建跨盘普传任务失败"));
  } finally {
    running.value = false;
  }
}
</script>

<template>
  <div class="ct-plain xfer-ui">
    <div class="transfer-shell">
      <!-- 顶部：源 / 目标 名称条 -->
      <div class="transfer-topbar">
        <button
          type="button"
          class="tb-side tb-src"
          title="更改源盘目录"
          aria-label="更改源盘目录"
          @click="openPicker('src')"
        >
          <span class="logo-chip s26">
            <DriverIcon
              v-if="srcAccount"
              :name="srcAccount.driver_card_name || srcAccount.name"
              :color="srcAccount.driver_card_color"
              :logo="srcAccount.driver_card_logo"
              :size="36"
            />
            <SvgIcon v-else name="hdd" size="1em" />
          </span>
          <div class="tb-main">
            <div class="tb-name-row">
              <strong class="tb-name">{{ src?.accName || "源网盘" }}</strong>
              <span class="panel-role">源盘</span>
            </div>
            <div class="tb-meta">
              <span class="tb-path" :title="srcPathTitle">{{ srcPathLabel }}</span>
              <span class="tb-change"><span>更改目录</span><SvgIcon name="chevron-right" size="10" /></span>
            </div>
          </div>
        </button>
        <div class="tb-mid">
          <button type="button" class="tb-swap" title="交换来源与目标" @click="swapSides">
            <SvgIcon name="right-left" size="1em" />
          </button>
          <span class="tb-swap-hint">可交换</span>
        </div>
        <button
          type="button"
          class="tb-side tb-dst"
          title="更改落盘目录"
          aria-label="更改落盘目录"
          @click="openPicker('dst')"
        >
          <div class="tb-main">
            <div class="tb-name-row">
              <span class="panel-role dst-role">落盘</span>
              <strong class="tb-name">{{ dst?.accName || "目标盘" }}</strong>
            </div>
            <div class="tb-meta">
              <span class="tb-change"><SvgIcon name="chevron-right" size="10" /><span>更改目录</span></span>
              <span class="tb-path" :title="dstPathLabel">{{ dstPathLabel }}</span>
            </div>
          </div>
          <span class="logo-chip s26">
            <DriverIcon
              v-if="dstAccount"
              :name="dstAccount.driver_card_name || dstAccount.name"
              :color="dstAccount.driver_card_color"
              :logo="dstAccount.driver_card_logo"
              :size="36"
            />
            <SvgIcon v-else name="upload" size="1em" />
          </span>
        </button>
      </div>

      <!-- 主体：左右两栏 -->
      <div class="transfer-body">
        <div class="panel src">
          <button
            type="button"
            class="tb-side tb-src mobile-endpoint"
            title="更改源盘目录"
            aria-label="更改源盘目录"
            @click="openPicker('src')"
          >
            <span class="logo-chip s26">
              <DriverIcon
                v-if="srcAccount"
                :name="srcAccount.driver_card_name || srcAccount.name"
                :color="srcAccount.driver_card_color"
                :logo="srcAccount.driver_card_logo"
                :size="36"
              />
              <SvgIcon v-else name="hdd" size="1em" />
            </span>
            <div class="tb-main">
              <div class="tb-name-row">
                <strong class="tb-name">{{ src?.accName || "源网盘" }}</strong>
                <span class="panel-role">源盘</span>
              </div>
              <div class="tb-meta">
                <span class="tb-path" :title="srcPathTitle">{{ srcPathLabel }}</span>
                <span class="tb-change"><span>更改目录</span><SvgIcon name="chevron-right" size="10" /></span>
              </div>
            </div>
          </button>
          <div class="tree tree-host">
            <div v-if="src?.sources?.length" class="src-selected">
              <div v-for="(item, i) in src.sources" :key="i" class="src-item">
                <SvgIcon name="folder" size="1em" />
                <span class="src-item-path" :title="item.path">{{ item.path || "/" }}</span>
              </div>
            </div>
            <div v-else class="tree-empty">选择源目录后，将按目录整树传输，不探测秒传指纹</div>
          </div>
          <p v-if="src?.sources?.length" class="panel-hint">
            <SvgIcon name="circle-info" size="1em" /> 将保留目录结构、包含全部子目录与文件
          </p>
        </div>

        <div class="mobile-swap-row">
          <button type="button" class="tb-swap" title="交换源盘与落盘" @click="swapSides">
            <SvgIcon name="right-left" size="1em" />
          </button>
          <span class="tb-swap-hint">可交换</span>
        </div>

        <div class="panel dst">
          <button
            type="button"
            class="tb-side tb-dst mobile-endpoint"
            title="更改落盘目录"
            aria-label="更改落盘目录"
            @click="openPicker('dst')"
          >
            <div class="tb-main">
              <div class="tb-name-row">
                <span class="panel-role dst-role">落盘</span>
                <strong class="tb-name">{{ dst?.accName || "目标盘" }}</strong>
              </div>
              <div class="tb-meta">
                <span class="tb-change"><SvgIcon name="chevron-right" size="10" /><span>更改目录</span></span>
                <span class="tb-path" :title="dstPathLabel">{{ dstPathLabel }}</span>
              </div>
            </div>
            <span class="logo-chip s26">
              <DriverIcon
                v-if="dstAccount"
                :name="dstAccount.driver_card_name || dstAccount.name"
                :color="dstAccount.driver_card_color"
                :logo="dstAccount.driver_card_logo"
                :size="36"
              />
              <SvgIcon v-else name="upload" size="1em" />
            </span>
          </button>
          <div class="tree">
            <div v-if="dst" class="src-selected">
              <div class="src-item"><SvgIcon name="folder" size="1em" /><span class="src-item-path" :title="dst.path">{{ dst.path || "/" }}</span></div>
            </div>
            <div v-else class="tree-empty">选择落盘目录，媒体上传后在此目录下按来源结构存放</div>
          </div>
          <p v-if="dst" class="panel-hint">
            <SvgIcon name="circle-info" size="1em" /> 上传前会自动创建缺失的目标子目录
          </p>
        </div>
      </div>
    <!-- 底部操作：状态 + 设置齿轮 + 开始按钮 -->
    <div class="ct-plain-footer">
      <div class="plain-status-group">
        <div class="plain-stats">
          <span class="plain-stat"><b>{{ plainMetrics.files }}</b><small>文件</small></span>
          <i></i>
          <span class="plain-stat"><b class="ok">{{ plainMetrics.enqueued }}</b><small>加入</small></span>
          <i></i>
          <span class="plain-stat"><b>{{ plainMetrics.skipped }}</b><small>跳过</small></span>
          <i></i>
          <span class="plain-stat"><b class="fail">{{ plainMetrics.failed }}</b><small>失败</small></span>
        </div>
        <span v-if="!running && !result" class="ct-footer-hint">选择源目录和落盘目录后开始传输</span>
        <div v-if="running || result" class="plain-progress">
          <template v-if="running">
            <div class="plain-progress-main">
              <div class="plain-progress-track" :class="{ 'is-loading': enqueueProgress.stage === 'scan' }">
                <i :style="enqueueProgress.stage === 'enqueue' ? { width: `${enqueuePercent}%` } : undefined"></i>
              </div>
              <strong v-if="enqueueProgress.stage === 'enqueue'">{{ enqueuePercent }}%</strong>
            </div>
            <span v-if="enqueueProgress.stage === 'enqueue'">已处理 {{ enqueueProgress.processed }}/{{ enqueueProgress.total }}</span>
            <span v-else>已扫描 {{ enqueueProgress.directories }} 个目录 · 发现 {{ enqueueProgress.files }} 个文件</span>
          </template>
          <template v-else>
            <a class="plain-task-link" :href="tasksHref" target="_blank" rel="noopener">
              查看传输任务 <SvgIcon name="arrow-up-right-from-square" size="1em" />
            </a>
          </template>
        </div>
      </div>
      <div class="footer-island">
        <div ref="settingsMenuRef" class="ct-settings-menu">
          <button
            type="button"
            class="ct-settings-trigger"
            title="传输设置"
            :aria-expanded="settingsOpen"
            @click="toggleSettings"
          >
            <SvgIcon name="sliders" size="1em" />
          </button>
          <div v-if="settingsOpen" class="ct-settings-dropdown ct-settings-pop">
            <div class="ct-settings-panel">
              <div class="ct-settings-block">
                <div class="ct-settings-label">同名文件处理</div>
                <div class="ct-settings-seg" role="group" aria-label="同名文件处理">
                  <button
                    type="button"
                    class="ct-settings-opt"
                    :class="{ active: conflict === 'skip' }"
                    @click="conflict = 'skip'"
                  >跳过</button>
                  <button
                    type="button"
                    class="ct-settings-opt"
                    :class="{ active: conflict === 'rename' }"
                    @click="conflict = 'rename'"
                  >重命名</button>
                  <button
                    type="button"
                    class="ct-settings-opt"
                    :class="{ active: conflict === 'overwrite' }"
                    @click="conflict = 'overwrite'"
                  >覆盖</button>
                </div>
                <p class="ct-settings-fallback-hint">默认读取系统设置；落盘不支持覆盖时自动降级为重命名。</p>
              </div>
            </div>
          </div>
        </div>
        <button class="ct-btn ct-action-single" :disabled="!canStart" @click="startTransfer">
          <SvgIcon :name="running ? 'spinner' : 'cloud-arrow-down'" size="1em" :class="{ spin: running }" />
          {{ running ? "正在入队…" : "开始传输" }}
        </button>
      </div>
    </div>
    </div>

    <FolderPickerModal
      :open="pickerOpen"
      selectable-account
      :accounts="pickerAccounts"
      :account-id="pickerInitialAccountId"
      :initial-path="pickerInitialPath"
      :multi-select="pickerMulti"
      :initial-location-mode="pickerLocationMode"
      :selection-restore-mode="pickerMode === 'src' ? 'reset' : 'preserve'"
      :title="pickerMode === 'src' ? '选择源目录（可多选）' : '选择落盘目录'"
      :confirm-text="pickerMode === 'src' ? '确认选择' : '选择当前目录'"
      show-refresh
      @close="pickerOpen = false"
      @resolve="onPickerResolve"
    />
  </div>
</template>

<style scoped>
/* 外壳、面板和按钮复用 styles/cross-transfer.css。 */
.ct-plain {
  display: flex;
  flex-direction: column;
  gap: 0;
  height: 100%;
  min-height: 0;
}

.ct-plain .transfer-shell {
  flex: 1;
  min-height: 0;
}

@media (max-width: 1080px) {
  .ct-plain {
    height: auto;
  }

  .ct-plain .tree {
    height: auto;
    max-height: 300px;
  }

  .tree-empty {
    padding-block: 14px;
  }
}

/* 普传没有顶部 flow 线路条，去掉共享样式里为秒传 flow 预留的外壳上边距，与其它页面 Tab 内容对齐 */
.ct-plain .transfer-shell {
  margin-top: 0;
}

.ct-plain .logo-chip.s26 {
  color: var(--text-muted);
  font-size: 15px;
}

/* 设置弹层（从齿轮向上弹出，与秒传同款外观，仅定位方式不同） */
.ct-plain .ct-settings-pop {
  position: absolute;
  right: 0;
  bottom: calc(100% + 8px);
  width: 320px;
  max-width: 84vw;
  z-index: 40;
}

/* 已选目录展示（树区域内） */
.src-selected { display: flex; flex-direction: column; gap: 4px; }
.src-item { display: flex; align-items: center; gap: 8px; padding: 5px 8px; font-size: 13px; }
.src-item > i, .src-item > .lp-svg-icon { color: #f59e0b; }
.src-item-path { min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.panel-hint {
  flex: none;
  display: flex;
  align-items: center;
  gap: 6px;
  min-height: 32px;
  padding: 7px 14px;
  border-top: 1px solid var(--border-color);
  color: var(--text-secondary);
  font-size: 11.5px;
  background: color-mix(in srgb, var(--bg) 22%, var(--card-bg));
}
.panel-hint .lp-svg-icon { color: var(--dim); flex: none; }

/* 底部操作条 */
.ct-plain-footer {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  flex-wrap: wrap;
  background: var(--card-bg);
  border: 0;
  border-top: 1px solid var(--border-color);
  border-radius: 0;
  box-shadow: none;
  padding: 12px 16px;
}
.plain-status-group { flex: 1 1 auto; min-width: 0; display: flex; align-items: center; justify-content: flex-start; gap: 14px; }
.plain-stats { display: flex; align-items: center; gap: 8px; flex: 0 0 auto; }
.plain-stats > i { width: 2px; height: 2px; border-radius: 50%; background: var(--border2); }
.plain-stat { display: inline-flex; align-items: baseline; gap: 4px; white-space: nowrap; }
.plain-stat b { color: var(--text-main); font-size: 22px; line-height: 1; font-variant-numeric: tabular-nums; }
.plain-stat b.ok { color: var(--success); }
.plain-stat b.fail { color: var(--danger); }
.plain-stat small { color: var(--text-secondary); font-size: 11px; }
.plain-progress { flex: 1 1 320px; min-width: 240px; display: flex; align-items: center; justify-content: flex-start; gap: 10px; color: var(--text-secondary); font-size: 12px; white-space: nowrap; }
.plain-progress-main { flex: 1 1 auto; min-width: 180px; display: flex; align-items: center; gap: 8px; }
.plain-progress-main strong { width: 34px; color: var(--brand); font-size: 12px; font-variant-numeric: tabular-nums; text-align: right; }
.plain-progress-track { flex: 1 1 auto; min-width: 140px; height: 3px; overflow: hidden; border-radius: var(--radius-pill); background: var(--bg); }
.plain-progress-track > i { display: block; height: 100%; border-radius: inherit; background: linear-gradient(90deg, var(--brand), var(--brand-end)); transition: width .2s ease; }
.plain-progress-track.is-loading > i { width: 35%; animation: plain-progress-loading 1.1s ease-in-out infinite; }
.plain-task-link { display: inline-flex; align-items: center; gap: 6px; flex-shrink: 0; padding: 6px 10px; border: 1px solid color-mix(in srgb, var(--brand) 20%, transparent); border-radius: var(--radius-md); background: color-mix(in srgb, var(--brand) 6%, transparent); color: var(--brand); text-decoration: none; transition: background .15s, border-color .15s; }
.plain-task-link:hover { border-color: color-mix(in srgb, var(--brand) 36%, transparent); background: color-mix(in srgb, var(--brand) 10%, transparent); }
.plain-task-link i, .plain-task-link .lp-svg-icon { font-size: 10px; }
@keyframes plain-progress-loading { from { transform: translateX(-110%); } to { transform: translateX(310%); } }

@media (max-width: 1080px) {
  .ct-plain-footer {
    display: grid;
    grid-template-columns: minmax(0, 1fr);
    gap: 10px;
    padding: 11px 14px;
  }
  .plain-status-group {
    display: grid;
    grid-template-columns: minmax(0, 1fr);
    gap: 8px;
    width: 100%;
    flex: none;
  }
  .plain-stats { width: 100%; justify-content: space-between; gap: 6px; }
  .plain-progress { flex: none; width: 100%; min-width: 0; overflow-x: auto; }
  .footer-island {
    position: relative;
    display: flex;
    width: 100%;
    justify-content: flex-end;
    flex-wrap: nowrap;
  }
  .footer-island .ct-settings-menu { position: static; margin-right: auto; }
  .ct-plain .ct-settings-pop { left: 0; right: auto; max-width: 100%; }
}

@media (max-width: 720px) {
  .plain-status-group { flex-wrap: wrap; gap: 8px 12px; }
  .plain-progress { flex-basis: 100%; min-width: 0; overflow-x: auto; }
}
</style>
