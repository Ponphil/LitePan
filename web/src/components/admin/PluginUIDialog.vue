<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from "vue";
import AppModal from "@/components/base/AppModal.vue";
import FolderPickerModal from "@/components/file/FolderPickerModal.vue";
import type { Account } from "@/api/types";
import { getApiErrorMessage } from "@/api/client";
import { useAccountsStore } from "@/stores/accounts";
import { pluginsApi, type FileActionSelection, type InstalledPlugin } from "@/api/plugins";
import { confirm } from "@/composables/useConfirm";
import { toast } from "@/composables/useToast";

const props = defineProps<{
  open: boolean;
  plugin: InstalledPlugin | null;
  selection?: FileActionSelection;
}>();
const emit = defineEmits<{ close: []; ready: [] }>();

const accountsStore = useAccountsStore();
const pickerOpen = ref(false);
const pickerAccounts = ref<Account[]>([]);
const pickerAccountId = ref<number | null>(null);
const pickerInitialPath = ref("");
const pickerTitle = ref("选择视频");
let pickerRequestId: unknown = null;
let pickerSeq = 0;

const frame = ref<HTMLIFrameElement | null>(null);
const token = ref("");
const frameHeight = ref(360);
const iframeLoaded = ref(false);
const uiReady = ref(false);
const loadError = ref("");
const busy = ref(false);

let prepareSeq = 0;
let tokenForSession = "";

const dialogTitle = computed(() => props.plugin?.name || "插件界面");
const dialogSize = computed<"sm" | "md" | "lg" | "xl">(() => {
  const size = props.plugin?.ui_size;
  return size === "sm" || size === "md" || size === "lg" || size === "xl" ? size : "lg";
});
const dialogPending = computed(() => !loadError.value && (!token.value || !iframeLoaded.value || !uiReady.value));
watch(
  () => [props.open, dialogPending.value] as const,
  ([open, pending]) => {
    if (open && !pending) emit("ready");
  },
  { immediate: true },
);
const frameSrc = computed(() => {
  const plugin = props.plugin;
  if (!token.value || !plugin?.id || !plugin.ui) return "";
  const path = plugin.ui.split("/").map(encodeURIComponent).join("/");
  const query = new URLSearchParams({
    theme: document.documentElement.dataset.theme === "dark" ? "dark" : "light",
    skin: document.documentElement.dataset.skin === "brutal" ? "brutal" : "default",
  });
  return `/api/admin/plugins/${encodeURIComponent(plugin.id)}/ui-assets/${path}?${query.toString()}`;
});

async function prepareSession() {
  const plugin = props.plugin;
  if (!plugin?.ui) {
    loadError.value = "插件未提供自定义界面";
    return;
  }
  const seq = ++prepareSeq;
  try {
    const session = await pluginsApi.uiSession(plugin.id);
    if (seq !== prepareSeq || !props.open) return;
    tokenForSession = session.token;
    token.value = session.token;
  } catch (error) {
    if (seq !== prepareSeq) return;
    loadError.value = getApiErrorMessage(error, "打开插件界面失败");
  }
}

function closeDialog() {
  if (busy.value) return;
  emit("close");
}

function reply(id: unknown, ok: boolean, data?: unknown, error?: string) {
  const target = frame.value?.contentWindow;
  if (!target) return;
  const payload: Record<string, unknown> = { type: "litepan:reply", id, ok };
  if (ok) payload.data = data;
  else payload.error = error || "请求失败";
  target.postMessage(payload, window.location.origin);
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null;
}

async function handleApiRequest(message: Record<string, unknown>) {
  const id = message.id;
  try {
    if (!tokenForSession) throw new Error("插件会话尚未就绪");
    const rawPath = typeof message.path === "string" ? message.path : "";
    const target = new URL(rawPath, window.location.origin);
    if (target.origin !== window.location.origin || !target.pathname.startsWith("/api/open/v1/")) {
      throw new Error("不允许调用该接口");
    }
    const method = message.method === "GET" || message.method === "POST" ? message.method : "";
    if (!method) throw new Error("不支持的请求方法");
    const headers: Record<string, string> = { Authorization: `Bearer ${tokenForSession}` };
    let body: string | undefined;
    if (message.body !== undefined && message.body !== null) {
      headers["Content-Type"] = "application/json";
      body = JSON.stringify(message.body);
    }
    const response = await fetch(target, { method, headers, body, credentials: "same-origin" });
    let payload: unknown = null;
    try {
      payload = await response.json();
    } catch {
      payload = null;
    }
    if (!isRecord(payload) || payload.success !== true) {
      const messageText = isRecord(payload) && typeof payload.message === "string" ? payload.message : `请求失败（${response.status}）`;
      throw new Error(messageText);
    }
    reply(id, true, payload.data);
  } catch (error) {
    reply(id, false, undefined, error instanceof Error ? error.message : "请求失败");
  }
}

async function handleToolRequest(message: Record<string, unknown>) {
  const id = message.id;
  try {
    if (!props.plugin?.id) throw new Error("插件尚未就绪");
    const tool = typeof message.tool === "string" ? message.tool : "";
    if (!tool) throw new Error("缺少插件工具名称");
    const input = isRecord(message.input) ? message.input : {};
    const result = await pluginsApi.runTool(props.plugin.id, tool, input);
    reply(id, true, result);
  } catch (error) {
    reply(id, false, undefined, error instanceof Error ? error.message : "插件工具调用失败");
  }
}

async function handlePickFileRequest(message: Record<string, unknown>) {
  const id = message.id;
  const seq = ++pickerSeq;
  try {
    if (!tokenForSession) throw new Error("插件会话尚未就绪");
    await accountsStore.loadAccounts();
    if (seq !== pickerSeq || !props.open) return;
    const active = accountsStore.accounts.filter((account) => account.is_active);
    if (!active.length) throw new Error("没有启用中的网盘账号");
    const requested = Number(message.accountId);
    pickerAccounts.value = active;
    pickerAccountId.value = active.some((account) => account.id === requested) ? requested : null;
    pickerInitialPath.value = typeof message.initialPath === "string" ? message.initialPath : "";
    pickerTitle.value = typeof message.title === "string" && message.title.trim() ? message.title.trim() : "选择视频";
    pickerRequestId = id;
    pickerOpen.value = true;
  } catch (error) {
    if (seq === pickerSeq) reply(id, false, undefined, error instanceof Error ? error.message : "打开文件选择器失败");
  }
}

function finishPickFile(selection: unknown = null) {
  if (!pickerOpen.value) return;
  pickerOpen.value = false;
  const id = pickerRequestId;
  pickerRequestId = null;
  if (id === null) return;
  // FolderPickerModal 的 file 来自 Vue 响应式数组，直接 postMessage 会 DataCloneError。
  const plain = selection === null ? null : JSON.parse(JSON.stringify(selection));
  reply(id, true, plain);
}

async function handleConfirmRequest(message: Record<string, unknown>) {
  const options = isRecord(message.options) ? message.options : {};
  const text = (key: string, fallback: string) =>
    typeof options[key] === "string" ? options[key] : fallback;
  let accepted = false;
  try {
    accepted = await confirm({
      title: text("title", "确认"),
      message: text("message", ""),
      confirmText: text("confirmText", "确定"),
      cancelText: text("cancelText", "取消"),
      danger: Boolean(options.danger),
    });
  } catch {
    accepted = false;
  }
  reply(message.id, true, accepted);
}

async function handleContextRequest(message: Record<string, unknown>) {
  const id = message.id;
  try {
    const context: Record<string, unknown> = {};
    if (props.selection) {
      context.selection = props.selection;
    } else {
      await accountsStore.loadAccounts();
      const virtualAccounts = accountsStore.accounts.filter((account) => account.driver_type === "virtual");
      context.virtual_media = {
        active_accounts: virtualAccounts.filter((account) => account.is_active).length,
        total_accounts: virtualAccounts.length,
      };
    }
    if (props.plugin?.supports_global_proxy && props.plugin.id) {
      try {
        context.plugin_proxy = await pluginsApi.getGlobalProxy(props.plugin.id);
      } catch {
        // 代理状态读取失败不应阻塞插件本身打开；插件界面会隐藏代理开关。
      }
    }
    reply(id, true, context);
  } catch (error) {
    reply(id, false, undefined, error instanceof Error ? error.message : "读取插件上下文失败");
  }
}

async function handleSetPluginProxyRequest(message: Record<string, unknown>) {
  const id = message.id;
  try {
    if (!props.plugin?.id) throw new Error("插件尚未就绪");
    if (!props.plugin.supports_global_proxy) throw new Error("该插件不支持使用全局代理");
    if (typeof message.enabled !== "boolean") throw new Error("缺少 enabled");
    const state = await pluginsApi.setGlobalProxy(props.plugin.id, message.enabled);
    reply(id, true, state);
  } catch (error) {
    reply(id, false, undefined, error instanceof Error ? error.message : "修改插件代理失败");
  }
}

function onWindowMessage(event: MessageEvent) {
  if (!props.open || !frame.value || event.source !== frame.value.contentWindow || event.origin !== window.location.origin) return;
  if (!isRecord(event.data) || typeof event.data.type !== "string") return;
  const message = event.data;
  switch (message.type) {
    case "litepan:api":
      void handleApiRequest(message);
      break;
    case "litepan:tool":
      void handleToolRequest(message);
      break;
    case "litepan:confirm":
      void handleConfirmRequest(message);
      break;
    case "litepan:context":
      void handleContextRequest(message);
      break;
    case "litepan:set-plugin-proxy":
      void handleSetPluginProxyRequest(message);
      break;
    case "litepan:pick-file":
      void handlePickFileRequest(message);
      break;
    case "litepan:toast": {
      const kind = message.kind;
      if (kind === "success" || kind === "error" || kind === "info" || kind === "warning") {
        toast[kind](typeof message.message === "string" ? message.message : "");
      }
      break;
    }
    case "litepan:busy":
      busy.value = Boolean(message.busy);
      break;
    case "litepan:resize": {
      const height = Number(message.height);
      if (Number.isFinite(height)) {
        frameHeight.value = Math.max(120, Math.min(6000, Math.ceil(height)));
      }
      break;
    }
    case "litepan:ready": {
      const height = Number(message.height);
      if (Number.isFinite(height)) {
        frameHeight.value = Math.max(120, Math.min(6000, Math.ceil(height)));
      }
      uiReady.value = true;
      break;
    }
    case "litepan:close":
      closeDialog();
      break;
  }
}

function onFrameLoad() {
  iframeLoaded.value = true;
  sendViewport();
}

function sendViewport() {
  frame.value?.contentWindow?.postMessage(
    { type: "litepan:viewport", width: window.innerWidth, height: window.innerHeight },
    window.location.origin,
  );
}

watch(
  () => [props.open, props.plugin?.id] as const,
  ([open]) => {
    prepareSeq++;
    tokenForSession = "";
    token.value = "";
    loadError.value = "";
    iframeLoaded.value = false;
    uiReady.value = false;
    busy.value = false;
    frameHeight.value = 360;
    pickerSeq++;
    pickerOpen.value = false;
    pickerRequestId = null;
    if (open) void prepareSession();
  },
  { immediate: true },
);

onMounted(() => {
  window.addEventListener("message", onWindowMessage);
  window.addEventListener("resize", sendViewport);
});
onBeforeUnmount(() => {
  window.removeEventListener("message", onWindowMessage);
  window.removeEventListener("resize", sendViewport);
});
</script>

<template>
  <Teleport v-if="plugin?.ui_bare && !loadError" to="body">
    <div v-if="open" class="plugin-ui-fullscreen" :class="{ 'plugin-ui-fullscreen--pending': dialogPending }" :inert="dialogPending">
      <div class="plugin-ui-dialog plugin-ui-dialog--fullscreen">
        <iframe
          v-if="token"
          ref="frame"
          class="plugin-ui-dialog__frame"
          :src="frameSrc"
          :title="dialogTitle"
          sandbox="allow-scripts allow-same-origin"
          @load="onFrameLoad"
        />
      </div>
    </div>
  </Teleport>
  <AppModal v-else :open="open" :title="dialogTitle" :size="dialogSize" :pending="dialogPending" head-plain :head-close-only="Boolean(plugin?.ui_hide_title)" body-flush @close="closeDialog">
    <div class="plugin-ui-dialog">
      <div v-if="loadError" class="plugin-ui-dialog__state">{{ loadError }}</div>
      <iframe
        v-if="token"
        ref="frame"
        class="plugin-ui-dialog__frame"
        :src="frameSrc"
        :title="dialogTitle"
        sandbox="allow-scripts allow-same-origin"
        :style="{ height: `${frameHeight}px` }"
        @load="onFrameLoad"
      />
    </div>
  </AppModal>
  <FolderPickerModal
    :open="pickerOpen"
    nested
    selectable-account
    :accounts="pickerAccounts"
    :account-id="pickerAccountId"
    :initial-path="pickerInitialPath"
    :title="pickerTitle"
    select-file
    file-filter="media"
    @close="finishPickFile(null)"
    @select-file="finishPickFile"
  />
</template>

<style scoped>
.plugin-ui-dialog { position: relative; background: var(--surface); }
.plugin-ui-fullscreen--pending { opacity: 0; pointer-events: none; }
.plugin-ui-dialog__frame { display: block; width: 100%; border: 0; background: var(--surface); }
.plugin-ui-fullscreen { position: fixed; inset: 0; z-index: var(--z-modal); }
.plugin-ui-dialog--fullscreen { width: 100vw; height: 100vh; min-height: 0; background: transparent; }
.plugin-ui-dialog--fullscreen .plugin-ui-dialog__frame { height: 100%; background: transparent; }
.plugin-ui-dialog__state {
  display: grid;
  place-items: center;
  min-height: 300px;
  padding: 20px;
  color: var(--text-muted);
  font-size: 13px;
  text-align: center;
}
</style>
