<script setup lang="ts">
import { computed, onMounted, reactive, ref } from "vue";
import { ApiError, getApiErrorMessage } from "@/api/client";
import {
  createApiKey,
  deleteApiKey,
  fetchApiKeys,
  rotateStrmKey,
  toggleApiKey,
  updateApiKey,
  type ApiKeyRecord,
  type StrmKeyInfo,
} from "@/api/apiKeys";
import AppButton from "@/components/base/AppButton.vue";
import AppBadge from "@/components/base/AppBadge.vue";
import AdminList from "@/components/admin/AdminList.vue";
import type { AdminListColumn } from "@/components/admin/adminList";
import AppModal from "@/components/base/AppModal.vue";
import ApiKeyTypeSeal from "./ApiKeyTypeSeal.vue";
import SplitDialogFrame from "./SplitDialogFrame.vue";
import { showStrmRewriteWarning } from "./strmRewriteWarning";
import AppSelect from "@/components/base/AppSelect.vue";
import AppStateBlock from "@/components/base/AppStateBlock.vue";
import FormField from "@/components/base/FormField.vue";
import AppInput from "@/components/base/AppInput.vue";
import AdminEnableToggle from "@/components/admin/AdminEnableToggle.vue";
import AdminRowActions from "@/components/admin/AdminRowActions.vue";
import AdminTableActionBtn from "@/components/admin/AdminTableActionBtn.vue";
import SettingsCard from "@/components/admin/SettingsCard.vue";
import "@/styles/admin-shared.css"; /* 使用 modal-form / modal-form__footer 布局，需显式引入共享样式 */
import { useConfirm } from "@/composables/useConfirm";
import { findDustTarget, useDustRemoval } from "@/composables/useDustRemoval";
import { toast, copyTextToClipboard } from "@/composables/useToast";
import "@/styles/admin-table.css";

const props = withDefaults(
  defineProps<{
    accent?: string;
  }>(),
  { accent: "var(--brand)" },
);

const { showConfirm } = useConfirm();

const loading = ref(false);
const rotating = ref(false);
const saving = ref(false);
const dialogOpen = ref(false);
const createdDialogOpen = ref(false);
const createdKeyValue = ref("");
const createdKeyRecord = ref<ApiKeyRecord | null>(null);
const editingKey = ref<ApiKeyRecord | null>(null);
const keys = ref<ApiKeyRecord[]>([]);
const apiKeyList = ref<HTMLElement | null>(null);
const { removeWithDust } = useDustRemoval();
const maxKeys = ref(10);
const strmKey = reactive<StrmKeyInfo>({
  name: "STRM 媒体访问",
  key: "",
  key_preview: "",
  format: "new",
  status: "active",
  system: true,
  deletable: false,
  disableable: false,
});

type ApiKeyRow =
  | { kind: "builtin"; id: string; record: StrmKeyInfo }
  | { kind: "key"; id: number | string; record: ApiKeyRecord };

const apiKeyRows = computed<ApiKeyRow[]>(() => [
  { kind: "builtin", id: "builtin-strm", record: strmKey },
  ...keys.value.map((record) => ({ kind: "key" as const, id: record.id ?? record.name, record })),
]);

const apiKeyColumns: AdminListColumn[] = [
  { key: "name", label: "名称", width: "18%", mobileWidth: "auto" },
  { key: "key", label: "Key", width: "22%", hideOnMobile: true },
  { key: "type", label: "类型", width: "12%", hideOnMobile: true },
  { key: "status", label: "状态", width: "10%", hideOnMobile: true },
  { key: "expiry", label: "有效期", width: "18%", hideOnMobile: true },
  { key: "actions", label: "操作", width: "20%", mobileWidth: "44px" },
];

function setApiKeyList(el: HTMLElement | null) {
  apiKeyList.value = el;
}

const form = reactive({
  name: "",
  key_type: "task",
  expires_days: "90",
  status: "active",
});

const keyTypeOptions = [
  { value: "task", label: "任务执行" },
  { value: "readonly", label: "只读查询" },
];

const statusOptions = [
  { value: "active", label: "启用" },
  { value: "disabled", label: "禁用" },
];

const expiryOptions = computed(() => {
  const base = [
    { value: "30", label: "30 天" },
    { value: "90", label: "90 天" },
    { value: "365", label: "365 天" },
    { value: "0", label: "永不过期" },
  ];
  return editingKey.value ? [{ value: "-1", label: "保持不变" }, ...base] : base;
});

const keyCount = computed(() => keys.value.length);
const apiKeyAddDisabled = computed(() => loading.value || keyCount.value >= maxKeys.value);

function keyTypeLabel(type: string): string {
  return type === "readonly" ? "只读查询" : "任务执行";
}

const capabilityTitle = computed(() =>
  form.key_type === "readonly" ? "读取能力" : "任务能力",
);
const capabilityRows = computed(() =>
  form.key_type === "readonly"
    ? [
        {
          label: "查看账号列表",
          description: "读取当前启用的网盘账号",
          endpoint: "GET /api/open/v1/accounts",
        },
        {
          label: "浏览目录与文件",
          description: "按账号和目录查询文件列表",
          endpoint: "GET /api/open/v1/files/list",
        },
        {
          label: "读取文件详情",
          description: "查询单个文件或目录信息",
          endpoint: "GET /api/open/v1/files/info",
        },
      ]
    : [
        {
          label: "触发自动联动",
          description: "通过 Webhook 事件启动自动化流程",
          endpoint: "POST /api/open/v1/automation/events",
        },
      ],
);
const capabilityNote = computed(() =>
  form.key_type === "readonly"
    ? "只读查询对全部启用账号生效；不包含新建、修改、移动、删除或上传能力。"
    : "任务执行秘钥不包含账号文件读写权限；具体可用事件由自动联动配置决定。",
);

function csvEscape(value: unknown): string {
  const text = String(value ?? "");
  return `"${text.replace(/"/g, '""')}"`;
}

function downloadCreatedApiKeyCsv() {
  const record: Partial<ApiKeyRecord> = createdKeyRecord.value ?? {};
  const rows = [
    ["名称", "秘钥", "类型", "状态", "有效期", "创建时间"],
    [
      record.name || "",
      createdKeyValue.value || "",
      keyTypeLabel(record.key_type || "task"),
      record.status === "disabled" ? "已禁用" : "启用",
      formatExpiry(record.expires_at),
      formatExpiry(record.created_at),
    ],
  ];
  const csv = rows.map((row) => row.map(csvEscape).join(",")).join("\n");
  const blob = new Blob([`\uFEFF${csv}`], { type: "text/csv;charset=utf-8" });
  const url = URL.createObjectURL(blob);
  const link = document.createElement("a");
  const safeName = String(record.name || "api-key").replace(/[\\/:*?"<>|]/g, "_");
  link.href = url;
  link.download = `${safeName}.csv`;
  document.body.appendChild(link);
  link.click();
  document.body.removeChild(link);
  URL.revokeObjectURL(url);
}

function formatExpiry(value?: string): string {
  if (!value) return "永不过期";
  return value.replace("T", " ").replace("Z", "").slice(0, 16);
}

async function load() {
  loading.value = true;
  try {
    const data = await fetchApiKeys();
    keys.value = data.keys ?? [];
    maxKeys.value = data.max_keys ?? 10;
    Object.assign(strmKey, data.strm_key ?? {});
  } catch (e) {
    toast.error(getApiErrorMessage(e, "加载 API 秘钥失败"));
  } finally {
    loading.value = false;
  }
}

function resetForm() {
  form.name = "";
  form.key_type = "task";
  form.expires_days = "90";
  form.status = "active";
}

function openCreate() {
  editingKey.value = null;
  resetForm();
  dialogOpen.value = true;
}

function openEdit(key: ApiKeyRecord) {
  editingKey.value = key;
  form.name = key.name;
  form.key_type = key.key_type || "task";
  form.status = key.status || "active";
  form.expires_days = "-1";
  dialogOpen.value = true;
}

async function saveKey() {
  const name = form.name.trim();
  if (!name) {
    toast.error("请填写名称");
    return;
  }
  saving.value = true;
  try {
    const expiresDays = Number(form.expires_days);
    const payload = {
      name,
      key_type: form.key_type,
      status: form.status,
      expires_days: Number.isFinite(expiresDays) && expiresDays >= 0 ? expiresDays : undefined,
    };
    if (editingKey.value?.id) {
      await updateApiKey(editingKey.value.id, {
        ...payload,
        expires_days: expiresDays < 0 ? -1 : payload.expires_days,
      });
      toast.success("秘钥已更新");
      dialogOpen.value = false;
      await load();
    } else {
      const created = await createApiKey(payload);
      dialogOpen.value = false;
      createdKeyValue.value = created.key || "";
      createdKeyRecord.value = created;
      createdDialogOpen.value = true;
      await load();
    }
  } catch (e) {
    toast.error(getApiErrorMessage(e, "保存秘钥失败"));
  } finally {
    saving.value = false;
  }
}

async function handleToggle(key: ApiKeyRecord) {
  if (!key.id) return;
  try {
    await toggleApiKey(key.id);
    await load();
  } catch (e) {
    toast.error(getApiErrorMessage(e, "切换状态失败"));
  }
}

async function handleDelete(key: ApiKeyRecord) {
  if (!key.id) return;
  const keyID = key.id;
  try {
    await showConfirm({
      title: "删除 API 秘钥",
      message: `确定删除「${key.name}」吗？删除后无法恢复。`,
      icon: "trash",
      confirmText: "删除",
      danger: true,
    });
  } catch {
    return;
  }
  try {
    await removeWithDust({
      target: findDustTarget(apiKeyList.value, `api-key-${keyID}`),
      container: apiKeyList.value,
      remove: async () => {
        await deleteApiKey(keyID);
        keys.value = keys.value.filter((item) => item.id !== keyID);
      },
    });
    toast.success("秘钥已删除");
  } catch (e) {
    toast.error(getApiErrorMessage(e, "删除失败"));
  }
}

async function handleRotateStrm() {
  if (rotating.value) return;
  try {
    const result = await showConfirm({
      title: "更换 STRM 媒体访问 Key",
      message: "更换后旧 Key 将无法继续用于播放鉴权。是否同时将新 Key 应用到已有 .strm 文件？",
      icon: "question",
      confirmText: "更换",
      danger: false,
      checkboxLabel: "将新 Key 应用到已有 strm 中",
      checkboxDefault: true,
    });
    const apply = result.checked !== false;
    rotating.value = true;
    const data = await rotateStrmKey(apply);
    Object.assign(strmKey, data.strm_key);
    const rep = data.replace_result;
    if (rep?.failed) {
      await showStrmRewriteWarning(rep, "STRM Key 已更换，旧 Key 已失效", "请检查目录权限和磁盘空间，再用「更新」或「全量」模式运行受影响的 STRM 任务，重新生成旧链接。");
    } else if (rep) {
      toast.success(`STRM Key 已更换，已更新 ${rep.updated}/${rep.matched} 个匹配文件`);
    } else {
      toast.success("STRM Key 已更换，已有文件未改写，旧 Key 已失效");
    }
  } catch (e) {
    if (e instanceof Error && e.message === "Modal closed") return;
    if (e instanceof ApiError && e.status === 0) {
      toast.error("未收到更换结果，请先刷新页面核对当前 STRM Key");
    } else {
      toast.error(getApiErrorMessage(e, "更换 STRM Key 失败"));
    }
  } finally {
    rotating.value = false;
  }
}

async function copyText(text: string) {
  await copyTextToClipboard(text);
}

onMounted(load);

</script>

<template>
  <SettingsCard class="api-keys-card" title="秘钥列表" :accent="props.accent">
    <template #head-aside>
      <p class="api-keys__meta">
        STRM 媒体访问 Key 为系统内置播放鉴权令牌；普通秘钥供后续自动联动 Webhook 等外部调用。
        <span class="api-keys__meta-count">普通秘钥 {{ keyCount }}/{{ maxKeys }}</span>
      </p>
    </template>

    <template #head-actions>
      <AppButton
        type="button"
        variant="primary"
        :disabled="apiKeyAddDisabled"
        @click="openCreate"
      >
        新增秘钥
      </AppButton>
    </template>

    <AppStateBlock v-if="loading" message="加载秘钥中…" loading min-height="180px" />

    <div v-else class="api-keys__table-scroll">
      <AdminList
        :columns="apiKeyColumns"
        :rows="apiKeyRows"
        row-key="id"
        :row-attrs="row => row.kind === 'key' ? { 'data-dust-key': `api-key-${row.id}` } : {}"
        :body-ref="setApiKeyList"
      >
        <template #cell-name="{ row }">
          <template v-if="row.kind === 'builtin'">
            <div class="api-keys__name">
              <span class="api-keys__name-text">STRM 媒体访问</span>
              <AppBadge tone="info">系统内置</AppBadge>
            </div>
            <div class="api-keys__summary">
              <span>播放鉴权 · 启用</span>
              <span>永不过期</span>
              <code v-if="strmKey.key_preview" class="api-keys__token">{{ strmKey.key_preview }}</code>
            </div>
          </template>
          <template v-else>
            <span class="api-keys__name-text" :title="row.record.name">{{ row.record.name }}</span>
            <div class="api-keys__summary">
              <span>{{ keyTypeLabel(row.record.key_type) }} · {{ row.record.status === "active" ? "启用" : "已禁用" }}</span>
              <span>{{ formatExpiry(row.record.expires_at) }}</span>
              <code v-if="row.record.key_preview" class="api-keys__token">{{ row.record.key_preview }}</code>
            </div>
          </template>
        </template>
        <template #cell-key="{ row }">
          <code v-if="row.kind === 'builtin'" class="api-keys__token">{{ strmKey.key_preview || "—" }}</code>
          <code v-else class="api-keys__token">{{ row.record.key_preview }}</code>
        </template>
        <template #cell-type="{ row }">
          <AppBadge v-if="row.kind === 'builtin'" tone="info">播放鉴权</AppBadge>
          <AppBadge v-else tone="warning">{{ keyTypeLabel(row.record.key_type) }}</AppBadge>
        </template>
        <template #cell-status="{ row }">
          <AppBadge v-if="row.kind === 'builtin'" tone="success">启用</AppBadge>
          <AppBadge v-else :tone="row.record.status === 'active' ? 'success' : 'neutral'">
            {{ row.record.status === "active" ? "启用" : "已禁用" }}
          </AppBadge>
        </template>
        <template #cell-expiry="{ row }">
          <span v-if="row.kind === 'builtin'" class="api-keys__muted">永不过期</span>
          <span v-else class="api-keys__muted">{{ formatExpiry(row.record.expires_at) }}</span>
        </template>
        <template #cell-actions="{ row }">
          <AdminRowActions v-if="row.kind === 'builtin'">
            <div class="api-keys__actions">
              <AdminTableActionBtn icon="copy" title="复制" @click="copyText(strmKey.key)" />
              <AdminTableActionBtn
                icon="rotate"
                title="更换 Key"
                :disabled="loading || rotating"
                @click="handleRotateStrm"
              />
            </div>
            <template #menu>
              <button type="button" class="admin-row-actions__item" @click="copyText(strmKey.key)">复制</button>
              <button type="button" class="admin-row-actions__item" :disabled="loading || rotating" @click="handleRotateStrm">更换 Key</button>
            </template>
          </AdminRowActions>
          <AdminRowActions v-else>
            <div class="api-keys__actions">
              <AdminEnableToggle
                :enabled="row.record.status === 'active'"
                aria-label="API 秘钥启用切换"
                @enable="handleToggle(row.record)"
              />
              <AdminTableActionBtn icon="edit" title="编辑" @click="openEdit(row.record)" />
              <AdminTableActionBtn icon="delete" title="删除" danger @click="handleDelete(row.record)" />
            </div>
            <template #menu>
              <button type="button" class="admin-row-actions__item" @click="handleToggle(row.record)">
                {{ row.record.status === "active" ? "禁用秘钥" : "启用秘钥" }}
              </button>
              <button type="button" class="admin-row-actions__item" @click="openEdit(row.record)">编辑</button>
              <button type="button" class="admin-row-actions__item admin-row-actions__item--danger" @click="handleDelete(row.record)">
                删除
              </button>
            </template>
          </AdminRowActions>
        </template>
      </AdminList>
    </div>

    <AppModal :open="dialogOpen" bare size="split" @close="dialogOpen = false">
      <SplitDialogFrame @close="dialogOpen = false">
        <template #side>
        <aside class="api-keys__dialog-side">
          <h3 class="api-keys__dialog-title">{{ editingKey ? "编辑 API 秘钥" : "创建 API 秘钥" }}</h3>
          <p class="api-keys__dialog-lead">创建一把范围明确、可随时撤销的 API 秘钥。</p>

          <div class="api-keys__dialog-fields">
            <FormField label="名称 / 用途">
              <AppInput v-model="form.name" placeholder="例如：自动联动 Webhook" />
            </FormField>
            <FormField label="类型">
              <AppSelect v-model="form.key_type" :options="keyTypeOptions" />
            </FormField>
            <FormField label="有效期">
              <AppSelect v-model="form.expires_days" :options="expiryOptions" />
            </FormField>
            <FormField label="状态">
              <AppSelect v-model="form.status" :options="statusOptions" />
            </FormField>
          </div>

          <div class="api-keys__dialog-side-foot">LITEPAN / API ACCESS</div>
        </aside>
        </template>

        <section class="api-keys__dialog-main">
          <header class="api-keys__cap-head">
            <div class="api-keys__cap-heading">
              <h4 class="api-keys__cap-title">{{ capabilityTitle }}</h4>
            </div>
          </header>

          <div class="api-keys__cap-body">
            <div class="api-keys__cap-index">
              <div
                v-for="(item, index) in capabilityRows"
                :key="item.label"
                class="api-keys__cap-row"
              >
                <span class="api-keys__cap-num">{{ String(index + 1).padStart(2, "0") }}</span>
                <div class="api-keys__cap-copy">
                  <b>{{ item.label }}</b>
                  <p>{{ item.description }}</p>
                </div>
                <div class="api-keys__cap-endpoint">
                  <small>ENDPOINT</small>
                  <code>{{ item.endpoint }}</code>
                </div>
              </div>
              <p class="api-keys__cap-note">{{ capabilityNote }}</p>
            </div>
            <div
              class="api-keys__cap-watermark"
              :class="`api-keys__cap-watermark--${form.key_type}`"
              aria-hidden="true"
            >
              <ApiKeyTypeSeal :type="form.key_type" />
            </div>
          </div>

          <footer class="api-keys__dialog-foot">
            <AppButton type="button" variant="primary" :disabled="saving" @click="saveKey">
              {{ saving ? "保存中…" : editingKey ? "保存秘钥" : "创建秘钥" }}
            </AppButton>
          </footer>
        </section>
      </SplitDialogFrame>
    </AppModal>

    <AppModal :open="createdDialogOpen" size="account" title="秘钥已创建" @close="createdDialogOpen = false">
      <div class="api-keys__created">
        <p>请立即复制保存，关闭后将无法再次查看完整 Key。</p>
        <code class="api-keys__created-key">{{ createdKeyValue }}</code>
      <div class="modal-form__footer">
          <AppButton type="button" variant="primary" @click="copyText(createdKeyValue)">复制 Key</AppButton>
          <AppButton type="button" variant="secondary" @click="downloadCreatedApiKeyCsv">下载 CSV</AppButton>
        </div>
      </div>
    </AppModal>
  </SettingsCard>
</template>

<style scoped>
.api-keys-card :deep(.settings-card__head) {
  padding-bottom: 12px;
  border-bottom: 1px solid var(--border-soft);
}

.api-keys-card :deep(.settings-card__head-main) {
  flex-direction: column;
  align-items: flex-start;
  gap: 4px;
}

.api-keys-card :deep(.settings-card__head-aside) {
  flex: 0 1 auto;
  width: 100%;
}

.api-keys__meta {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 4px 8px;
  margin: 0;
  font-size: 12.5px;
  line-height: 1.55;
  color: var(--text-muted);
}

.api-keys__meta-count {
  display: inline-block;
  padding: 2px 8px;
  border-radius: var(--radius-pill);
  background: var(--surface-sunken);
  font-size: 12px;
  font-weight: 600;
  color: var(--text);
}

.api-keys__table-scroll {
  overflow-x: auto;
  margin: 0 -22px;
  padding-bottom: 16px;
}

.api-keys__name {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
  min-width: 0;
}

.api-keys__name-text {
  font-weight: 700;
  color: var(--text);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.api-keys__token {
  font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
  font-size: 12px;
  color: var(--text-muted);
  word-break: break-all;
}

.api-keys__muted {
  color: var(--text-muted);
}

.api-keys__summary {
  display: none;
}

.api-keys__actions {
  display: flex;
  flex-wrap: wrap;
  justify-content: flex-start;
  align-items: center;
  gap: 8px;
}


/* 新增/编辑弹窗：左侧身份信息，右侧按类型展示固定能力。 */
.api-keys__dialog-side {
  position: relative;
  display: flex;
  flex-direction: column;
  min-width: 0;
  min-height: 0;
  padding: 22px 18px 0;
  /* 与 STRM 同步账单左侧栏保持一致，复用后台 sidebar 渐变。 */
  background: var(--admin-sidebar-bg);
  color: #fff;
  overflow-y: auto;
}

.api-keys__dialog-title {
  margin: 0 0 5px;
  font-size: 18px;
  line-height: 1.2;
  letter-spacing: -0.03em;
  color: #fff;
}

.api-keys__dialog-lead {
  margin: 0;
  font-size: 9px;
  line-height: 1.55;
  color: rgba(255, 255, 255, 0.66);
}

.api-keys__dialog-fields {
  display: flex;
  flex-direction: column;
  gap: 10px;
  margin-top: 18px;
}

.api-keys__dialog-fields :deep(.form-field__label) {
  color: rgba(255, 255, 255, 0.72);
  font-size: 10px;
}

.api-keys__dialog-fields :deep(input) {
  background: rgba(255, 255, 255, 0.1);
  border-color: rgba(255, 255, 255, 0.2);
  color: #fff;
}

.api-keys__dialog-fields :deep(input::placeholder) {
  color: rgba(255, 255, 255, 0.48);
}

.api-keys__dialog-fields :deep(.select__trigger) {
  background: rgba(255, 255, 255, 0.1);
  border-color: rgba(255, 255, 255, 0.2);
  color: #fff;
}

.api-keys__dialog-fields :deep(.select__arrow) {
  color: rgba(255, 255, 255, 0.7);
}

.api-keys__dialog-fields :deep(input:focus),
.api-keys__dialog-fields :deep(.select--open .select__trigger) {
  border-color: rgba(255, 255, 255, 0.55);
  box-shadow: 0 0 0 2px rgba(255, 255, 255, 0.12);
}

.api-keys__dialog-side-foot {
  display: flex;
  align-items: center;
  flex: none;
  height: 64px;
  margin-top: auto;
  padding: 0;
  border-top: 1px solid rgba(255, 255, 255, 0.18);
  font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
  font-size: 8px;
  letter-spacing: 0.14em;
  color: rgba(255, 255, 255, 0.62);
}

.api-keys__dialog-main {
  position: relative;
  display: flex;
  flex-direction: column;
  min-width: 0;
  min-height: 0;
  background: var(--surface);
}

.api-keys__cap-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  padding: 18px 24px 14px;
  border-bottom: 1px solid var(--border-soft);
}

.api-keys__cap-heading {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 9px;
  min-width: 0;
}

.api-keys__cap-title {
  margin: 0;
  font-size: 17px;
  color: var(--text);
}

.api-keys__cap-body {
  position: relative;
  flex: 1;
  min-height: 0;
  overflow-y: auto;
  padding: 16px 24px 20px;
}

.api-keys__cap-index {
  position: relative;
  z-index: 1;
  min-width: 0;
}

.api-keys__cap-watermark {
  position: absolute;
  right: 18px;
  bottom: 8px;
  width: 150px;
  height: 150px;
  pointer-events: none;
  opacity: 0.18;
  transform: rotate(-10deg);
}

.api-keys__cap-watermark--readonly {
  opacity: 0.16;
}

.api-keys__cap-watermark :deep(.api-key-seal) {
  width: 100%;
  height: 100%;
  transform: rotate(-8deg);
}

.api-keys__cap-row {
  display: grid;
  grid-template-columns: 38px minmax(0, 1fr) 210px;
  gap: 16px;
  align-items: center;
  min-width: 0;
  padding: 16px 0;
  border-top: 1px solid var(--border-soft);
}

.api-keys__cap-row:first-of-type {
  border-top: 0;
}

.api-keys__cap-row:last-of-type {
  border-bottom: 1px solid var(--border-soft);
}

.api-keys__cap-num {
  font-family: Georgia, "Times New Roman", serif;
  font-size: 23px;
  line-height: 1;
  color: color-mix(in srgb, var(--text-muted) 45%, var(--surface));
}

.api-keys__cap-copy {
  min-width: 0;
}

.api-keys__cap-copy b {
  display: block;
  color: var(--text-regular);
  font-size: 12px;
  font-weight: 600;
  line-height: 1.4;
}

.api-keys__cap-copy p {
  margin: 4px 0 0;
  color: var(--text-muted);
  font-size: 10px;
  line-height: 1.45;
}

.api-keys__cap-endpoint {
  min-width: 0;
  padding-left: 16px;
  border-left: 1px solid var(--border-soft);
}

.api-keys__cap-endpoint small {
  display: block;
  margin-bottom: 4px;
  font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
  font-size: 7px;
  letter-spacing: 0.1em;
  color: var(--text-muted);
}

.api-keys__cap-endpoint code {
  display: block;
  font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
  font-size: 9px;
  line-height: 1.5;
  color: var(--text-muted);
  overflow-wrap: anywhere;
}

.api-keys__cap-note {
  margin: 14px 0 0;
  font-size: 10px;
  line-height: 1.6;
  color: var(--text-muted);
}

.api-keys__dialog-foot {
  display: flex;
  align-items: center;
  justify-content: flex-end;
  flex: none;
  height: 64px;
  padding: 0 24px;
  border-top: 1px solid var(--border-soft);
  background: var(--surface);
}

.api-keys__created {
  display: flex;
  flex-direction: column;
  gap: 12px;
}

.api-keys__created p {
  margin: 0;
  font-size: 13px;
  color: var(--text-muted);
}

.api-keys__created-key {
  display: block;
  padding: 12px;
  border-radius: var(--radius-sm);
  background: var(--surface-sunken);
  font-size: 12px;
  word-break: break-all;
}

@media (max-width: 768px) {
  .api-keys__table-scroll {
    margin: 0;
    padding-bottom: 0;
  }

  .api-keys__name-text {
    display: block;
  }

  .api-keys__summary {
    display: flex;
    flex-wrap: wrap;
    align-items: baseline;
    gap: 3px 8px;
    margin-top: 4px;
    color: var(--text-muted);
    font-size: 12px;
  }

  .api-keys__summary > span {
    white-space: nowrap;
  }

  .api-keys__dialog-side {
    border-bottom: 1px solid rgba(255, 255, 255, 0.18);
    padding: 22px 18px 18px;
    overflow: visible;
  }

  .api-keys__dialog-fields {
    display: grid;
    grid-template-columns: 1fr 1fr;
    gap: 10px;
  }

  .api-keys__dialog-side-foot {
    display: none;
  }

  .api-keys__dialog-main {
    min-height: 360px;
  }

  .api-keys__cap-head {
    padding: 18px 18px 13px;
  }

  .api-keys__cap-body {
    padding: 14px 18px 18px;
    overflow: visible;
  }

  .api-keys__cap-row {
    grid-template-columns: 30px minmax(0, 1fr);
    gap: 10px;
    padding: 13px 0;
  }

  .api-keys__cap-endpoint {
    display: none;
  }

  .api-keys__cap-watermark {
    right: 12px;
    bottom: 6px;
    width: 108px;
    height: 108px;
    opacity: 0.14;
  }

  .api-keys__dialog-foot {
    height: 64px;
    padding: 0 18px;
  }
}
</style>
