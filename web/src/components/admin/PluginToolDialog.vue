<script setup lang="ts">
import { computed, onBeforeUnmount, reactive, ref, watch } from "vue";
import AppButton from "@/components/base/AppButton.vue";
import AppModal from "@/components/base/AppModal.vue";
import AppSelect from "@/components/base/AppSelect.vue";
import FolderPickerModal from "@/components/file/FolderPickerModal.vue";
import { getApiErrorMessage } from "@/api/client";
import { pluginsApi, type InstalledPlugin, type PluginInputField, type PluginTool, type PluginToolResult } from "@/api/plugins";
import { useAccountsStore } from "@/stores/accounts";
import { toast } from "@/composables/useToast";

const props = defineProps<{
  open: boolean;
  plugin: InstalledPlugin | null;
  tool: PluginTool | null;
}>();
const emit = defineEmits<{ close: [] }>();

const accountsStore = useAccountsStore();
const values = reactive<Record<string, string | number | null>>({});
const selectedFiles = reactive<Record<string, { id: string; name: string; size: number } | null>>({});
const accountsLoading = ref(false);
const running = ref(false);
const result = ref<PluginToolResult | null>(null);
const error = ref("");
const filePickerOpen = ref(false);
const activeFileField = ref<PluginInputField | null>(null);
let controller: AbortController | null = null;

const inputs = computed(() => props.tool?.inputs || []);
const visibleInputs = computed(() => {
  const fileAccountKeys = new Set(
    inputs.value.filter((field) => field.type === "file").map((field) => field.account_key || "account_id"),
  );
  return inputs.value.filter((field) => field.type !== "account" || !fileAccountKeys.has(field.key));
});
const accountOptions = computed(() => accountsStore.accounts
  .filter((account) => account.is_active)
  .map((account) => ({ value: account.id, label: account.name })));
const activeAccounts = computed(() => accountsStore.accounts.filter((account) => account.is_active));
const dialogTitle = computed(() => {
  const name = props.plugin?.name || props.tool?.name || "插件工具";
  return props.plugin?.version ? `${name} · v${props.plugin.version}` : name;
});
const resultStamp = computed(() => {
  const summary = (result.value?.summary || "").trim();
  if (!summary) return null;
  const [main, ...rest] = summary.split(/\s*·\s*/);
  return { main: main || summary, sub: rest.join(" · ") };
});

let pluginStyleEl: HTMLStyleElement | null = null;
function clearPluginStyle() {
  pluginStyleEl?.remove();
  pluginStyleEl = null;
}
function syncPluginStyle() {
  clearPluginStyle();
  const css = props.open ? props.plugin?.style?.trim() : "";
  if (!css) return;
  pluginStyleEl = document.createElement("style");
  pluginStyleEl.dataset.pluginResultBadge = props.plugin?.id || "";
  pluginStyleEl.textContent = `@scope ([data-plugin-result-badge]) {\n${css}\n}`;
  document.head.appendChild(pluginStyleEl);
}
watch(() => [props.open, props.plugin?.id, props.plugin?.style] as const, syncPluginStyle, { immediate: true });
onBeforeUnmount(clearPluginStyle);

const activeFileAccountId = computed(() => {
  const field = activeFileField.value;
  if (!field) return null;
  const value = Number(values[field.account_key || "account_id"]);
  return Number.isFinite(value) && value > 0 ? value : null;
});

function defaultText(field: PluginInputField) {
  if (field.default) return field.default;
  return field.key === "user_agent" ? navigator.userAgent : "";
}

function resetForm() {
  for (const key of Object.keys(values)) delete values[key];
  for (const key of Object.keys(selectedFiles)) delete selectedFiles[key];
  for (const field of inputs.value) {
    values[field.key] = field.type === "text" ? defaultText(field) : null;
    if (field.type === "file") selectedFiles[field.key] = null;
  }
  result.value = null;
  error.value = "";
  running.value = false;
  controller?.abort();
  controller = null;
}

async function loadAccounts() {
  if (accountsStore.accounts.length || accountsLoading.value) return;
  accountsLoading.value = true;
  try {
    await accountsStore.loadAccounts();
  } catch (e) {
    toast.error(getApiErrorMessage(e, "加载网盘账号失败"));
  } finally {
    accountsLoading.value = false;
  }
}

watch(() => [props.open, props.plugin?.id, props.tool?.id] as const, ([open]) => {
  if (!open) return;
  resetForm();
  void loadAccounts();
});

function setField(field: PluginInputField, value: string | number | boolean) {
  values[field.key] = typeof value === "boolean" ? String(value) : value;
  if (field.type === "account") {
    for (const fileField of inputs.value) {
      if (fileField.type === "file" && (fileField.account_key || "account_id") === field.key) {
        selectedFiles[fileField.key] = null;
        values[fileField.key] = null;
      }
    }
    result.value = null;
  }
}

function openFilePicker(field: PluginInputField) {
  activeFileField.value = field;
  filePickerOpen.value = true;
}

function accountFieldFor(field: PluginInputField) {
  if (field.type !== "file") return undefined;
  return inputs.value.find((item) => item.type === "account" && item.key === (field.account_key || "account_id"));
}

function fieldLabel(field: PluginInputField) {
  const account = accountFieldFor(field);
  return account ? `${account.label}与${field.label}` : field.label;
}

function fileSelectionLabel(field: PluginInputField) {
  const file = selectedFiles[field.key];
  if (!file) return field.placeholder || (field.file_filter === "media" ? "选择媒体文件" : "选择文件");
  const accountKey = field.account_key || "account_id";
  const account = accountsStore.accounts.find((item) => Number(item.id) === Number(values[accountKey]));
  return account ? `${account.name} / ${file.name}` : file.name;
}

function fileActionLabel(field: PluginInputField) {
  if (selectedFiles[field.key]) return "重新选择";
  return accountFieldFor(field) ? "选择账号与文件" : field.file_filter === "media" ? "选择媒体" : "选择文件";
}

function chooseFile(payload: { accountId: number; file: { id: string; name: string; size: number } }) {
  const field = activeFileField.value;
  if (!field) return;
  const accountKey = field.account_key || "account_id";
  if (Number(values[accountKey]) !== payload.accountId) {
    for (const fileField of inputs.value) {
      if (fileField.type === "file" && (fileField.account_key || "account_id") === accountKey) {
        selectedFiles[fileField.key] = null;
        values[fileField.key] = null;
      }
    }
    values[accountKey] = payload.accountId;
  }
  selectedFiles[field.key] = payload.file;
  values[field.key] = payload.file.id;
  filePickerOpen.value = false;
  result.value = null;
}

function close() {
  controller?.abort();
  controller = null;
  running.value = false;
  emit("close");
}

async function run() {
  if (!props.plugin || !props.tool || running.value) return;
  for (const field of visibleInputs.value) {
    const empty = field.type === "file"
      ? !selectedFiles[field.key]
      : field.type === "account"
        ? !values[field.key]
        : !String(values[field.key] ?? "").trim();
    if (field.required && empty) {
      error.value = `请填写${field.label}`;
      return;
    }
  }
  const input: Record<string, unknown> = {};
  for (const field of inputs.value) {
    if (field.type === "account") {
      const accountId = Number(values[field.key] || 0);
      if (accountId > 0) input[field.key] = accountId;
    } else if (field.type === "file") input[field.key] = selectedFiles[field.key]?.id || "";
    else input[field.key] = String(values[field.key] ?? "").trim() || (field.key === "user_agent" ? navigator.userAgent : "");
  }
  const current = new AbortController();
  controller = current;
  running.value = true;
  error.value = "";
  result.value = null;
  try {
    const response = await pluginsApi.runTool(props.plugin.id, props.tool.id, input, current.signal);
    if (controller !== current) return;
    result.value = response;
  } catch (e) {
    if (current.signal.aborted) return;
    error.value = getApiErrorMessage(e, "插件运行失败");
  } finally {
    if (controller === current) {
      controller = null;
      running.value = false;
    }
  }
}
</script>

<template>
  <AppModal
    :open="open"
    :title="dialogTitle"
    size="md"
    head-plain
    @close="close"
  >
    <p v-if="tool?.description" class="pt-desc">{{ tool.description }}</p>

    <div class="pt-form">
      <div v-for="field in visibleInputs" :key="field.key" class="pt-field">
        <label>{{ fieldLabel(field) }}<span v-if="field.required" class="pt-required">*</span></label>
        <AppSelect
          v-if="field.type === 'account'"
          :model-value="values[field.key] ?? null"
          :options="accountOptions"
          :disabled="running || accountsLoading"
          :placeholder="accountsLoading ? '正在加载账号…' : '请选择网盘账号'"
          @update:model-value="setField(field, $event)"
        />
        <button
          v-else-if="field.type === 'file'"
          class="pt-file"
          type="button"
          :disabled="running || accountsLoading"
          @click="openFilePicker(field)"
        >
          <span :class="{ 'pt-file-name': selectedFiles[field.key] }">
            {{ accountsLoading && !selectedFiles[field.key] ? "正在加载账号…" : fileSelectionLabel(field) }}
          </span>
          <span class="pt-file-action">{{ fileActionLabel(field) }}</span>
        </button>
        <input
          v-else
          v-model="values[field.key]"
          class="pt-input"
          type="text"
          :placeholder="field.placeholder || ''"
          :disabled="running"
        >
      </div>
    </div>

    <p v-if="error" class="pt-error" role="alert">{{ error }}</p>

    <section v-if="result" class="pt-result" :class="{ 'pt-result--ok': result.ok }">
      <div class="pt-result-head" :class="{ 'pt-result-head--with-badge': resultStamp }">
        <span class="pt-result-dot" />
        <div class="pt-result-copy">
          <div class="pt-result-title">{{ result.title || tool?.name }}</div>
        </div>
        <div
          v-if="resultStamp"
          class="pt-result-stamp"
          data-plugin-result-badge
          :data-plugin-result-state="result.ok ? 'success' : 'failure'"
          :title="result.summary"
        >
          <span class="pt-result-stamp__main" data-plugin-result-badge-main>{{ resultStamp.main }}</span>
          <span v-if="resultStamp.sub" class="pt-result-stamp__sub" data-plugin-result-badge-sub>{{ resultStamp.sub }}</span>
        </div>
      </div>
      <dl v-if="result.items?.length" class="pt-result-items">
        <template v-for="item in result.items" :key="`${item.label}-${item.value}`">
          <dt>{{ item.label }}</dt>
          <dd :class="item.tone ? `pt-tone--${item.tone}` : ''">{{ item.value }}</dd>
        </template>
      </dl>
      <ul v-if="result.notes?.length" class="pt-result-notes">
        <li v-for="note in result.notes" :key="note">{{ note }}</li>
      </ul>
    </section>

    <template #footer>
      <AppButton type="button" variant="primary" :disabled="running" @click="run">
        {{ running ? "运行中…" : "运行" }}
      </AppButton>
    </template>
  </AppModal>

  <FolderPickerModal
    :open="filePickerOpen"
    nested
    selectable-account
    :accounts="activeAccounts"
    :account-id="activeFileAccountId"
    :title="activeFileField?.file_filter === 'media' ? '选择媒体文件' : '选择文件'"
    select-file
    :file-filter="activeFileField?.file_filter || ''"
    @close="filePickerOpen = false"
    @select-file="chooseFile"
  />
</template>

<style scoped>
.pt-desc { margin: 0; color: var(--text-muted); font-size: 12.5px; line-height: 1.55; }
.pt-desc + .pt-form { margin-top: 15px; }
.pt-form { display: grid; grid-template-columns: minmax(0, 1fr); gap: 14px; margin-top: 0; }
.pt-field { display: grid; grid-template-columns: minmax(0, 1fr); gap: 6px; min-width: 0; }
.pt-field label { color: var(--text); font-size: 12.5px; font-weight: 650; }
.pt-required { margin-left: 3px; color: var(--danger); }
.pt-input, .pt-file {
  width: 100%;
  min-width: 0;
  min-height: 38px;
  padding: 0 11px;
  border: 1px solid var(--border);
  border-radius: var(--radius-sm);
  background: var(--surface);
  color: var(--text);
  font-size: 13px;
  outline: none;
}
.pt-input:focus { border-color: var(--brand); box-shadow: 0 0 0 3px color-mix(in srgb, var(--brand) 12%, transparent); }
.pt-file { display: flex; align-items: center; justify-content: space-between; gap: 10px; text-align: left; cursor: pointer; }
.pt-file:disabled { cursor: not-allowed; opacity: .6; }
.pt-file > span:first-child { min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; color: var(--text-muted); }
.pt-file-name { color: var(--text) !important; font-weight: 600; }
.pt-file-action { flex: none; color: var(--brand); font-size: 12px; font-weight: 600; }
.pt-error { margin: 12px 0 0; color: var(--danger); font-size: 12.5px; }
.pt-result { margin-top: 16px; padding: 13px 14px; border: 1px solid var(--border); border-radius: var(--radius-md); background: var(--surface-sunken); }
.pt-result--ok { border-color: color-mix(in srgb, var(--success) 24%, var(--border)); }
.pt-result-head { position: relative; display: flex; align-items: flex-start; gap: 9px; }
.pt-result-head--with-badge { padding-right: 92px; }
.pt-result-copy { flex: 1; min-width: 0; }
.pt-result-dot { flex: none; width: 7px; height: 7px; margin-top: 6px; border-radius: 50%; background: var(--text-muted); }
.pt-result--ok .pt-result-dot { background: var(--success); }
.pt-result-title { color: var(--text); font-size: 13px; font-weight: 700; }
.pt-result-stamp { position: absolute; top: -5px; right: -2px; text-align: right; }
.pt-result-stamp__main, .pt-result-stamp__sub { display: block; }
.pt-result-items { display: grid; grid-template-columns: max-content minmax(0, 1fr); gap: 7px 16px; margin: 13px 0 0; padding-top: 12px; border-top: 1px solid var(--border-soft); }
.pt-result-items dt { color: var(--text-muted); font-size: 11.5px; white-space: nowrap; }
.pt-result-items dd { margin: 0; color: var(--text); font-size: 12px; overflow-wrap: anywhere; }
.pt-tone--success { color: var(--success) !important; }
.pt-tone--error { color: var(--danger) !important; }
.pt-tone--warning { color: var(--warning) !important; }
.pt-result-notes { margin: 11px 0 0; padding-left: 16px; color: var(--text-muted); font-size: 11px; line-height: 1.5; }
</style>
