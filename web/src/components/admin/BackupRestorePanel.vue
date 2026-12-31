<script setup lang="ts">
import { computed, onActivated, onMounted, reactive, ref } from "vue";
import {
  backupRestoreApi,
  type BackupRecord,
  type BackupRestoreStatus,
} from "@/api/backupRestore";
import { getApiErrorMessage } from "@/api/client";
import AppBadge from "@/components/base/AppBadge.vue";
import AppButton from "@/components/base/AppButton.vue";
import AppInput from "@/components/base/AppInput.vue";
import AppModal from "@/components/base/AppModal.vue";
import AppPlainModal from "@/components/base/AppPlainModal.vue";
import AppStateBlock from "@/components/base/AppStateBlock.vue";
import FormField from "@/components/base/FormField.vue";
import AdminRowActions from "@/components/admin/AdminRowActions.vue";
import AdminTableActionBtn from "@/components/admin/AdminTableActionBtn.vue";
import SvgIcon from "@/components/icons/SvgIcon.vue";
import { useConfirm } from "@/composables/useConfirm";
import { findDustTarget, useDustRemoval } from "@/composables/useDustRemoval";
import { toast } from "@/composables/useToast";
import { formatSize, formatTime, formatTimeMinute, formatTimeShort } from "@/utils/format";
import "@/styles/admin-table.css";

const { showConfirm } = useConfirm();

const props = withDefaults(defineProps<{ bootstrap?: boolean }>(), { bootstrap: false });

const loading = ref(false);
const records = ref<BackupRecord[]>([]);
const restoreStatus = ref<BackupRestoreStatus>({ state: "idle" });
const loaded = ref(false);
const backupList = ref<HTMLElement | null>(null);
const { removeWithDust } = useDustRemoval();

const createOpen = ref(false);
const creating = ref(false);
const createStep = ref(1);
const createStepLabels = ["选择范围", "设置密码", "确认保存"];
const createForm = reactive({
  note: "",
  password: "",
  confirmPassword: "",
  includeAccounts: false,
});

const fileInput = ref<HTMLInputElement | null>(null);
const importOpen = ref(false);
const importing = ref(false);
const importFile = ref<File | null>(null);
const importPassword = ref("");

const restoreOpen = ref(false);
const preparingRestore = ref(false);
const restoreRecord = ref<BackupRecord | null>(null);
const restorePassword = ref("");
const restorePasswordInherited = ref(false);
const restoreAdmin = ref(false);

const restarting = ref(false);
const restartMessage = ref("");
const restartTimedOut = ref(false);

const hasPendingRestore = computed(() => restoreStatus.value.state === "waiting_restart");
const statusTone = computed<"info" | "success" | "danger">(() => {
  if (restoreStatus.value.state === "restore_success") return "success";
  if (restoreStatus.value.state === "restore_rollback" || restoreStatus.value.state === "restore_rejected") return "danger";
  return "info";
});

const latestRecord = computed<BackupRecord | null>(() => {
  let latest: BackupRecord | null = null;
  for (const record of records.value) {
    if (!latest || Date.parse(record.created_at) > Date.parse(latest.created_at)) latest = record;
  }
  return latest;
});

const backupLedgerMeta = computed(() => {
  if (!latestRecord.value) return "";
  const recent = formatTimeShort(latestRecord.value.created_at);
  return `${records.value.length} 个恢复点 · 最近：${/^\d{2}:\d{2}$/.test(recent) ? `今天 ${recent}` : recent}`;
});

function scopeLabel(record: BackupRecord): string {
  return record.scope === "full" ? "完整备份" : "仅设置";
}

function backupDateParts(value: string) {
  const formatted = formatTimeMinute(value);
  const match = formatted.match(/^(\d{4})-(\d{2})-(\d{2}) (\d{2}:\d{2})$/);
  if (!match) return { day: "--", month: "", label: formatted };
  const monthNames = ["JAN", "FEB", "MAR", "APR", "MAY", "JUN", "JUL", "AUG", "SEP", "OCT", "NOV", "DEC"];
  return {
    day: match[3],
    month: `${monthNames[Number(match[2]) - 1]} ${match[1]}`,
    label: `${Number(match[2])} 月 ${Number(match[3])} 日 ${match[4]}`,
  };
}

function backupRecordMeta(record: BackupRecord): string {
  const parts = [backupDateParts(record.created_at).label, formatSize(record.size)];
  if (record.scope === "full") parts.push(`${record.account_count} 个账号`, `${record.task_count} 项任务`);
  else parts.push("不含网盘账号、联动规则和任务");
  if (record.app_version) parts.push(record.app_version.startsWith("v") ? record.app_version : `v${record.app_version}`);
  return parts.join(" · ");
}

function resetCreateForm() {
  createForm.note = "";
  createForm.password = "";
  createForm.confirmPassword = "";
  createForm.includeAccounts = false;
  createStep.value = 1;
}

function openCreate() {
  resetCreateForm();
  createOpen.value = true;
}

function closeCreate() {
  if (creating.value) return;
  createOpen.value = false;
  createStep.value = 1;
}

function validateCreateForm(): boolean {
  if (createForm.password.length < 8) {
    toast.error("备份密码至少 8 位");
    return false;
  }
  if (createForm.password !== createForm.confirmPassword) {
    toast.error("两次输入的密码不一致");
    return false;
  }
  return true;
}

function nextCreateStep() {
  if (createStep.value === 1) {
    createStep.value = 2;
    return;
  }
  if (createStep.value === 2 && validateCreateForm()) createStep.value = 3;
}

function previousCreateStep() {
  if (createStep.value > 1) createStep.value -= 1;
}

function openImport() {
  if (!props.bootstrap && hasPendingRestore.value) {
    toast.warning("已有备份等待重启恢复，请先完成或取消");
    return;
  }
  fileInput.value?.click();
}

async function load(silent = false) {
  if (props.bootstrap) return;
  if (!silent) loading.value = true;
  try {
    const [list, status] = await Promise.all([backupRestoreApi.list(), backupRestoreApi.status()]);
    records.value = list ?? [];
    restoreStatus.value = status ?? { state: "idle" };
    loaded.value = true;
  } catch (error) {
    toast.error(getApiErrorMessage(error, "加载备份列表失败"));
  } finally {
    loading.value = false;
  }
}

async function submitCreate() {
  if (!validateCreateForm()) return;
  creating.value = true;
  try {
    await backupRestoreApi.create({
      note: createForm.note.trim(),
      password: createForm.password,
      include_accounts: createForm.includeAccounts,
    });
    createOpen.value = false;
    resetCreateForm();
    toast.success("备份创建成功，请下载到其他设备妥善保存");
    await load(true);
  } catch (error) {
    toast.error(getApiErrorMessage(error, "创建备份失败"));
  } finally {
    creating.value = false;
  }
}

function onImportFileSelected(event: Event) {
  const input = event.target as HTMLInputElement;
  const file = input.files?.[0] ?? null;
  input.value = "";
  if (!file) return;
  if (!file.name.toLowerCase().endsWith(".lpb")) {
    toast.error("请选择 .lpb 备份文件");
    return;
  }
  importFile.value = file;
  importPassword.value = "";
  importOpen.value = true;
}

async function submitImport() {
  if (!importFile.value) return;
  if (importPassword.value.length < 8) {
    toast.error("请输入创建备份时设置的密码");
    return;
  }
  importing.value = true;
  const password = importPassword.value;
  try {
    const summary = await backupRestoreApi.import(importFile.value, password);
    importOpen.value = false;
    importFile.value = null;
    if (props.bootstrap) {
      toast.success("备份已通过完整性校验");
      openRestore(summary.record, password);
    } else {
      toast.success("备份已导入并通过完整性校验");
      await load(true);
    }
  } catch (error) {
    toast.error(getApiErrorMessage(error, "导入备份失败"));
  } finally {
    importing.value = false;
  }
}

function openRestore(record: BackupRecord, knownPassword = "") {
  if (!props.bootstrap && hasPendingRestore.value) {
    toast.warning("已有备份等待重启恢复，请先完成或取消");
    return;
  }
  restoreRecord.value = record;
  restorePassword.value = knownPassword;
  restorePasswordInherited.value = knownPassword.length > 0;
  restoreAdmin.value = props.bootstrap;
  restoreOpen.value = true;
}

async function submitRestore() {
  const record = restoreRecord.value;
  if (!record) return;
  if (restorePassword.value.length < 8) {
    toast.error("请输入创建备份时设置的密码");
    return;
  }
  preparingRestore.value = true;
  try {
    const summary = await backupRestoreApi.prepareRestore(record.id, restorePassword.value, restoreAdmin.value);
    restoreOpen.value = false;
    restorePassword.value = "";
    if (!props.bootstrap) await load(true);
    if (summary.secret_from_env && record.scope === "full") {
      toast.warning("当前使用 LITEPAN_SECRET_KEY 环境变量，恢复后仍以环境变量中的密钥为准");
    }
    await restartNow();
  } catch (error) {
    toast.error(getApiErrorMessage(error, "准备恢复失败"));
  } finally {
    preparingRestore.value = false;
  }
}

async function currentBootID(): Promise<string> {
  try {
    const response = await fetch("/api/health", { cache: "no-store", credentials: "include" });
    const payload = await response.json();
    return String(payload?.data?.boot_id ?? "");
  } catch {
    return "";
  }
}

async function restartNow() {
  const oldBootID = await currentBootID();
  restarting.value = true;
  restartTimedOut.value = false;
  restartMessage.value = "LitePan 正在安全关闭，请不要关闭此页面……";
  try {
    await backupRestoreApi.restart();
  } catch (error) {
    restarting.value = false;
    toast.error(getApiErrorMessage(error, "发起重启失败，请手动重启 LitePan"));
    return;
  }
  restartMessage.value = "正在应用备份并等待服务重新启动……";
  await pollRestart(oldBootID);
}

async function pollRestart(oldBootID: string) {
  const deadline = Date.now() + 120_000;
  while (Date.now() < deadline) {
    await new Promise((resolve) => window.setTimeout(resolve, 1200));
    const bootID = await currentBootID();
    if (bootID && oldBootID && bootID !== oldBootID) {
      restartMessage.value = "服务已恢复，正在刷新页面……";
      await new Promise((resolve) => window.setTimeout(resolve, 500));
      window.location.reload();
      return;
    }
  }
  restartTimedOut.value = true;
  restartMessage.value = "尚未检测到服务重新启动。当前部署可能没有自动重启策略，请手动启动 LitePan 后重新连接。";
}

async function retryConnection() {
  const bootID = await currentBootID();
  if (bootID) {
    window.location.reload();
    return;
  }
  toast.info("服务仍未启动");
}

function download(record: BackupRecord) {
  const link = document.createElement("a");
  link.href = backupRestoreApi.downloadURL(record.id);
  link.download = "";
  document.body.appendChild(link);
  link.click();
  link.remove();
}

async function removeRecord(record: BackupRecord) {
  try {
    await showConfirm({
      title: "删除备份",
      message: `确定删除「${record.note || formatTime(record.created_at)}」吗？服务器上的该备份文件将无法恢复。`,
      icon: "trash",
      confirmText: "删除",
      danger: true,
    });
  } catch {
    return;
  }
  try {
    await removeWithDust({
      target: findDustTarget(backupList.value, `backup-${record.id}`),
      container: backupList.value,
      remove: async () => {
        await backupRestoreApi.remove(record.id);
        records.value = records.value.filter((item) => item.id !== record.id);
      },
    });
    toast.success("备份已删除");
  } catch (error) {
    toast.error(getApiErrorMessage(error, "删除备份失败"));
  }
}

async function cancelPending() {
  try {
    await showConfirm({
      title: "取消待恢复操作",
      message: "将删除已经准备好的临时恢复数据，原备份文件仍保留在列表中。",
      icon: "warning",
      confirmText: "取消恢复",
      danger: true,
    });
  } catch {
    return;
  }
  try {
    await backupRestoreApi.cancelPending();
    toast.success("已取消待恢复操作");
    await load(true);
  } catch (error) {
    toast.error(getApiErrorMessage(error, "取消失败"));
  }
}

async function acknowledgeStatus() {
  try {
    await backupRestoreApi.acknowledgeStatus();
    restoreStatus.value = { state: "idle" };
  } catch (error) {
    toast.error(getApiErrorMessage(error, "确认恢复结果失败"));
  }
}

defineExpose({ openImport });

onMounted(() => {
  if (!props.bootstrap) void load();
});
onActivated(() => {
  if (!props.bootstrap && loaded.value) void load(true);
});
</script>

<template>
  <section class="backup-panel" :class="{ 'backup-panel--bootstrap': bootstrap }">
    <input ref="fileInput" class="backup-panel__file-input" type="file" accept=".lpb,application/octet-stream" @change="onImportFileSelected" />

    <template v-if="!bootstrap">
    <div v-if="restoreStatus.state !== 'idle'" class="restore-status" :class="`restore-status--${statusTone}`" aria-live="polite">
      <div class="restore-status__icon">
        <SvgIcon :name="restoreStatus.state === 'restore_success' ? 'hand-database' : 'hand-exclamation-triangle'" :size="22" />
      </div>
      <div class="restore-status__content">
        <strong>
          {{ restoreStatus.state === "waiting_restart" ? "等待重启恢复" : restoreStatus.state === "restore_success" ? "恢复成功" : restoreStatus.state === "restore_rejected" ? "恢复预检失败" : "恢复失败，已自动回滚" }}
        </strong>
        <span>{{ restoreStatus.message }}</span>
      </div>
      <div class="restore-status__actions">
        <template v-if="restoreStatus.state === 'waiting_restart'">
          <AppButton size="sm" variant="secondary" @click="cancelPending">取消恢复</AppButton>
          <AppButton size="sm" variant="primary" @click="restartNow">立即重启</AppButton>
        </template>
        <AppButton v-else size="sm" variant="secondary" @click="acknowledgeStatus">知道了</AppButton>
      </div>
    </div>

    <section class="backup-ledger" aria-label="备份与恢复">
      <div class="backup-ledger__head">
        <div class="backup-ledger__title">
          <span class="backup-ledger__watermark" aria-hidden="true">BACKUP</span>
          <p class="backup-eyebrow">RESTORE POINTS</p>
          <h2>备份与恢复</h2>
        </div>
        <div class="backup-ledger__head-side">
          <span v-if="backupLedgerMeta" class="backup-ledger__meta">{{ backupLedgerMeta }}</span>
          <div class="backup-ledger__actions">
            <AppButton type="button" variant="primary" @click="openCreate">
              创建备份 <span aria-hidden="true">→</span>
            </AppButton>
            <AppButton
              type="button"
              variant="secondary"
              :disabled="hasPendingRestore"
              @click="openImport"
            >
              导入 .lpb 文件
            </AppButton>
          </div>
        </div>
      </div>

      <AppStateBlock v-if="loading && !loaded" message="正在加载备份列表……" loading min-height="220px" />
      <div v-else-if="!records.length" class="backup-empty">
        <div class="backup-empty__figure" aria-hidden="true">00</div>
        <div>
          <h3>还没有恢复点</h3>
          <p>先创建一个加密备份，再把它下载到另一块硬盘或其他设备。备份记录会按时间排在这里。</p>
          <button type="button" class="backup-link" @click="openCreate">
            创建第一份备份 <span aria-hidden="true">→</span>
          </button>
        </div>
      </div>

      <div v-else ref="backupList" class="backup-records">
        <article
          v-for="record in records"
          :key="record.id"
          class="backup-record"
          :data-dust-key="`backup-${record.id}`"
        >
          <div class="backup-record__date" aria-hidden="true">
            <strong>{{ backupDateParts(record.created_at).day }}</strong>
            <span>{{ backupDateParts(record.created_at).month }}</span>
          </div>
          <div class="backup-record__main">
            <h3 class="backup-record__title">
              {{ record.note || "未填写备注" }}
              <AppBadge v-if="latestRecord?.id === record.id" tone="success">最新</AppBadge>
              <AppBadge :tone="record.scope === 'full' ? 'info' : 'neutral'">{{ scopeLabel(record) }}</AppBadge>
            </h3>
            <p class="backup-record__meta">{{ backupRecordMeta(record) }}</p>
          </div>
          <div class="backup-record__actions">
            <AdminRowActions>
              <AdminTableActionBtn
                icon="rotate"
                title="恢复备份"
                :disabled="hasPendingRestore"
                @click="openRestore(record)"
              />
              <AdminTableActionBtn icon="download" title="下载备份" @click="download(record)" />
              <AdminTableActionBtn
                icon="delete"
                title="删除备份"
                danger
                :disabled="restoreStatus.backup_id === record.id"
                @click="removeRecord(record)"
              />
              <template #menu>
                <button
                  type="button"
                  class="admin-row-actions__item"
                  :disabled="hasPendingRestore"
                  @click="openRestore(record)"
                >
                  恢复备份
                </button>
                <button type="button" class="admin-row-actions__item" @click="download(record)">
                  下载备份
                </button>
                <button
                  type="button"
                  class="admin-row-actions__item admin-row-actions__item--danger"
                  :disabled="restoreStatus.backup_id === record.id"
                  @click="removeRecord(record)"
                >
                  删除备份
                </button>
              </template>
            </AdminRowActions>
          </div>
        </article>
        <p class="backup-footnote">恢复会覆盖当前配置并重启程序。恢复不会带回两步验证，需要重新开启。</p>
      </div>
    </section>
    </template>

    <AppPlainModal :open="createOpen" title="创建备份" size="lg" @close="closeCreate">
      <div class="backup-wizard">
        <ol class="backup-wizard__steps" aria-label="创建备份步骤">
          <li
            v-for="(label, index) in createStepLabels"
            :key="label"
            :class="{ 'is-active': createStep === index + 1, 'is-done': createStep > index + 1 }"
            :aria-current="createStep === index + 1 ? 'step' : undefined"
          >
            <span>{{ String(index + 1).padStart(2, "0") }}</span>{{ label }}
          </li>
        </ol>

        <div class="backup-wizard__body">
          <div class="backup-wizard__panel">
            <template v-if="createStep === 1">
              <h3>这次带走什么？</h3>
              <p class="backup-wizard__lead">只带走你需要的东西，文件会更小，也更容易保存。</p>
              <label class="backup-choice" :class="{ 'is-active': !createForm.includeAccounts }">
                <input v-model="createForm.includeAccounts" type="radio" name="backup-scope" :value="false" />
                <span class="backup-choice__mark" aria-hidden="true"><SvgIcon name="hand-database" :size="20" /></span>
                <span class="backup-choice__copy">
                  <strong>仅设置</strong>
                  <small>系统、界面、STRM 等设置。不含网盘账号、自动联动规则和任务。</small>
                </span>
                <span class="backup-choice__check" aria-hidden="true" />
              </label>
              <label class="backup-choice" :class="{ 'is-active': createForm.includeAccounts }">
                <input v-model="createForm.includeAccounts" type="radio" name="backup-scope" :value="true" />
                <span class="backup-choice__mark" aria-hidden="true"><SvgIcon name="hand-database" :size="20" /></span>
                <span class="backup-choice__copy">
                  <strong>完整备份</strong>
                  <small>设置、网盘账号的登录凭据、自动联动和任务。适合整机恢复。</small>
                </span>
                <span class="backup-choice__check" aria-hidden="true" />
              </label>
            </template>

            <template v-else-if="createStep === 2">
              <h3>用密码锁住它。</h3>
              <p class="backup-wizard__lead">这个密码只用于加密备份文件。忘记后无法找回。</p>
              <div class="backup-wizard__fields">
                <FormField label="备份密码" required>
                  <AppInput
                    v-model="createForm.password"
                    type="password"
                    autocomplete="new-password"
                    placeholder="至少 8 位；忘记后无法恢复"
                  />
                </FormField>
                <FormField label="确认密码" required>
                  <AppInput
                    v-model="createForm.confirmPassword"
                    type="password"
                    autocomplete="new-password"
                    placeholder="再次输入备份密码"
                  />
                </FormField>
                <FormField label="备份备注">
                  <AppInput v-model="createForm.note" maxlength="200" placeholder="可选，例如：升级前" />
                </FormField>
              </div>
              <p class="backup-form__help">
                两种备份都可能包含管理员用户名、密码哈希和第三方服务密钥。完整备份还包含网盘登录凭据。两步验证需在恢复后重新开启。
              </p>
            </template>

            <template v-else>
              <div class="backup-wizard__done" aria-hidden="true">✓</div>
              <h3>最后确认一下。</h3>
              <p class="backup-wizard__lead">确认后将生成一个加密的 .lpb 文件，并出现在恢复点列表里。</p>
              <dl class="backup-review">
                <div><dt>备份范围</dt><dd>{{ createForm.includeAccounts ? "完整备份" : "仅设置" }}</dd></div>
                <div><dt>包含</dt><dd>{{ createForm.includeAccounts ? "设置、网盘账号及凭据、自动联动规则和任务" : "仅系统及各功能设置，不含网盘账号、自动联动规则和任务" }}</dd></div>
                <div v-if="createForm.note.trim()"><dt>备注</dt><dd>{{ createForm.note.trim() }}</dd></div>
                <div><dt>加密</dt><dd>密码保护</dd></div>
                <div><dt>保存位置</dt><dd>本机备份列表</dd></div>
              </dl>
            </template>
          </div>

          <aside class="backup-wizard__aside">
            <p class="backup-wizard__aside-label">AT A GLANCE</p>
            <dl>
              <div><dt>备份格式</dt><dd>.lpb</dd></div>
              <div><dt>两步验证</dt><dd>不会保存</dd></div>
              <div><dt>保存位置</dt><dd>本机备份列表</dd></div>
            </dl>
            <p class="backup-wizard__aside-note">备份文件不会自动上传。创建后记得下载，并放到另一块硬盘或其他设备。</p>
          </aside>
        </div>
      </div>

      <template #footer>
        <div class="backup-wizard__footer">
          <small>第 {{ createStep }} 步，共 3 步</small>
          <div class="backup-wizard__buttons">
            <AppButton
              v-if="createStep > 1"
              type="button"
              variant="ghost"
              :disabled="creating"
              @click="previousCreateStep"
            >
              上一步
            </AppButton>
            <AppButton v-if="createStep < 3" type="button" variant="primary" @click="nextCreateStep">
              下一步
            </AppButton>
            <AppButton
              v-else
              type="button"
              variant="primary"
              :disabled="creating"
              @click="submitCreate"
            >
              {{ creating ? "正在创建……" : "创建备份" }}
            </AppButton>
          </div>
        </div>
      </template>
    </AppPlainModal>

    <AppModal :open="importOpen" title="导入备份" size="sm" @close="importing ? undefined : (importOpen = false)">
      <div class="backup-form">
        <div class="selected-backup-file">
          <SvgIcon name="hand-database" :size="22" />
          <div><strong>{{ importFile?.name }}</strong><span>{{ formatSize(importFile?.size || 0) }}</span></div>
        </div>
        <FormField label="备份密码" required>
          <AppInput v-model="importPassword" type="password" autocomplete="current-password" placeholder="输入创建该备份时设置的密码" />
        </FormField>
        <p class="backup-form__help">文件会先完成格式、加密载荷、校验值和数据库完整性检查，通过后才加入备份列表。</p>
      </div>
      <template #footer>
        <AppButton variant="primary" :disabled="importing" @click="submitImport">{{ importing ? "正在校验……" : "导入并校验" }}</AppButton>
      </template>
    </AppModal>

    <AppPlainModal
      :open="restoreOpen"
      :title="bootstrap ? '从备份恢复' : '恢复备份'"
      size="lg"
      @close="preparingRestore ? undefined : (restoreOpen = false)"
    >
      <div v-if="restoreRecord" class="backup-wizard backup-restore">
        <div class="backup-wizard__body">
          <div class="backup-wizard__panel">
            <h3>要恢复这份备份？</h3>
            <p class="backup-wizard__lead">
              {{
                bootstrap
                  ? "将带回复份中的管理员凭据，并重启 LitePan。完成后请使用原账号登录。"
                  : "将用这个恢复点覆盖当前配置，并重启 LitePan。恢复期间请不要关闭页面。"
              }}
            </p>
            <dl class="backup-review restore-review">
              <div><dt>备份时间</dt><dd>{{ formatTime(restoreRecord.created_at) }}</dd></div>
              <div v-if="restoreRecord.note?.trim()"><dt>备注</dt><dd>{{ restoreRecord.note }}</dd></div>
              <div><dt>恢复范围</dt><dd>{{ scopeLabel(restoreRecord) }}</dd></div>
              <div v-if="restoreRecord.scope === 'full'">
                <dt>包含</dt>
                <dd>{{ restoreRecord.account_count }} 个网盘账号，{{ restoreRecord.task_count }} 个关联任务</dd>
              </div>
            </dl>
            <div class="restore-form">
              <FormField v-if="!restorePasswordInherited" label="备份密码" required>
                <AppInput v-model="restorePassword" type="password" autocomplete="current-password" placeholder="输入创建该备份时设置的密码" />
              </FormField>
              <label v-if="!bootstrap" class="backup-option restore-option" :class="{ 'is-active': restoreAdmin }">
                <input v-model="restoreAdmin" type="checkbox" />
                <span>
                  <strong>同时恢复管理员用户名和密码</strong>
                  <small>默认保留当前管理员用户名和密码；勾选后，恢复完成需使用备份中的账号重新登录。备份不保存两步验证，恢复后会关闭，需重新开启。</small>
                </span>
              </label>
              <div v-else class="bootstrap-admin-note">
                <SvgIcon name="circle-info" :size="18" />
                <span>恢复时会一并带回备份中的管理员用户名和密码，完成后请使用原账号登录。备份不保存两步验证，恢复后会关闭，需重新开启。</span>
              </div>
            </div>
          </div>
          <aside class="backup-wizard__aside">
            <p class="backup-wizard__aside-label">AT A GLANCE</p>
            <dl>
              <div><dt>恢复范围</dt><dd>{{ scopeLabel(restoreRecord) }}</dd></div>
              <div><dt>管理员凭据</dt><dd>{{ restoreAdmin ? "随备份恢复" : "保留当前" }}</dd></div>
              <div><dt>两步验证</dt><dd>恢复后关闭</dd></div>
              <div><dt>恢复之后</dt><dd>自动重启 LitePan</dd></div>
            </dl>
            <p class="backup-wizard__aside-note">恢复会覆盖当前配置。请确认页面不会被关闭，直到服务重新连接。</p>
          </aside>
        </div>
      </div>
      <template #footer>
        <div class="backup-wizard__footer">
          <small>恢复期间请不要关闭此页面</small>
          <div class="backup-wizard__buttons">
            <AppButton type="button" variant="danger" :disabled="preparingRestore" @click="submitRestore">
              {{ preparingRestore ? "正在准备……" : "恢复并重启" }}
            </AppButton>
          </div>
        </div>
      </template>
    </AppPlainModal>

    <AppPlainModal :open="restarting" title="正在恢复备份" size="md">
      <div class="restore-wait" aria-live="polite">
        <div class="restore-wait__head">
          <span class="restart-progress__spinner" :class="{ 'restart-progress__spinner--stopped': restartTimedOut }" />
          <div class="restore-wait__copy">
            <h3>{{ restartTimedOut ? "服务还没有回来" : "正在应用恢复点" }}</h3>
            <p>{{ restartMessage }}</p>
          </div>
        </div>
        <p class="restore-wait__note">
          {{
            restartTimedOut
              ? "请按当前部署方式手动启动 LitePan，然后重新连接。"
              : "服务恢复后页面会自动刷新，请不要关闭此页面。"
          }}
        </p>
      </div>
      <template v-if="restartTimedOut" #footer>
        <AppButton type="button" variant="primary" @click="retryConnection">重新连接</AppButton>
      </template>
    </AppPlainModal>
  </section>
</template>

<style scoped>
.backup-panel { display: grid; gap: 20px; padding-bottom: 24px; }
.backup-panel--bootstrap { display: contents; }
.backup-panel__file-input { display: none; }

.backup-eyebrow {
  margin: 0;
  color: var(--text-muted);
  font: 600 10px/1.3 ui-monospace, SFMono-Regular, Menlo, monospace;
  letter-spacing: .11em;
  text-transform: uppercase;
}

.backup-ledger {
  padding: 25px 29px 22px;
  border: 1px solid var(--border);
  border-radius: var(--radius-xl);
  background: var(--surface);
}

.backup-ledger__head {
  display: flex;
  align-items: flex-end;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 16px 22px;
  padding-bottom: 16px;
  border-bottom: 1px solid var(--border);
}

.backup-ledger__head h2 {
  margin: 4px 0 0;
  color: var(--text);
  font-size: 24px;
  font-weight: 640;
  letter-spacing: -.035em;
  line-height: 1.2;
}

.backup-ledger__title { position: relative; min-width: 0; }

.backup-ledger__watermark {
  position: absolute;
  top: 50%;
  left: -5px;
  z-index: 0;
  color: var(--brand);
  font-family: ui-monospace, "SFMono-Regular", Menlo, Consolas, monospace;
  font-size: 76px;
  font-weight: 600;
  letter-spacing: -.065em;
  line-height: .8;
  opacity: .075;
  white-space: nowrap;
  pointer-events: none;
  user-select: none;
  transform: translateY(-53%);
  -webkit-mask-image: linear-gradient(90deg, #000 0, #000 60%, transparent 100%);
  mask-image: linear-gradient(90deg, #000 0, #000 60%, transparent 100%);
}

.backup-ledger__title > :not(.backup-ledger__watermark) { position: relative; z-index: 1; }

.backup-ledger__meta {
  color: var(--text-muted);
  font: 500 11px/1.4 ui-monospace, SFMono-Regular, Menlo, monospace;
  white-space: nowrap;
}

.backup-ledger__head-side {
  display: flex;
  position: relative;
  z-index: 1;
  align-items: center;
  justify-content: flex-end;
  flex-wrap: wrap;
  gap: 12px 16px;
  margin-left: auto;
}

.backup-ledger__actions {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
}

.backup-ledger__actions .btn { min-height: 36px; }

.backup-record {
  display: grid;
  grid-template-columns: 68px minmax(0, 1fr) auto;
  align-items: center;
  gap: 22px;
  padding: 25px 0;
  border-bottom: 1px solid var(--border-soft);
}

.backup-record:last-of-type { border-bottom: 0; }

.backup-record__date {
  display: flex;
  flex-direction: column;
  gap: 4px;
}

.backup-record__date strong {
  color: var(--text);
  font: 600 29px/1 ui-monospace, SFMono-Regular, Menlo, monospace;
  letter-spacing: -.07em;
}

.backup-record__date span {
  color: var(--text-muted);
  font: 500 10px/1.4 ui-monospace, SFMono-Regular, Menlo, monospace;
  letter-spacing: .03em;
}

.backup-record__main { min-width: 0; }

.backup-record__title {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
  margin: 0 0 5px;
  color: var(--text);
  font-size: 14px;
  font-weight: 640;
  line-height: 1.45;
}

.backup-record__meta {
  margin: 0;
  color: var(--text-muted);
  font-size: 12px;
  line-height: 1.55;
}

.backup-record__actions {
  display: flex;
  align-items: center;
  justify-content: flex-end;
  flex-wrap: wrap;
  gap: 4px;
  white-space: nowrap;
}

.backup-footnote {
  margin: 9px 0 0;
  color: var(--text-muted);
  font-size: 11px;
  line-height: 1.7;
}

.backup-empty {
  display: grid;
  grid-template-columns: 100px minmax(0, 1fr);
  gap: 28px;
  align-items: center;
  min-height: 210px;
}

.backup-empty__figure {
  color: #cfd8e6;
  font: 500 78px/1 ui-monospace, SFMono-Regular, Menlo, monospace;
  letter-spacing: -.13em;
}

.backup-empty h3 {
  margin: 0 0 7px;
  color: var(--text);
  font-size: 20px;
  font-weight: 630;
  letter-spacing: -.025em;
}

.backup-empty p {
  max-width: 400px;
  margin: 0 0 12px;
  color: var(--text-muted);
  font-size: 12px;
  line-height: 1.8;
}

.backup-link {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  padding: 0;
  border: 0;
  background: transparent;
  color: var(--brand);
  font: inherit;
  font-size: 12px;
  font-weight: 620;
  cursor: pointer;
}

.backup-link:hover { color: var(--brand-strong); }

.restore-status { display: flex; align-items: center; gap: 12px; padding: 13px 16px; border: 1px solid; border-radius: var(--radius-md); background: var(--surface); }
.restore-status--info { border-color: color-mix(in srgb, var(--info) 35%, var(--border-soft)); background: color-mix(in srgb, var(--info) 7%, var(--surface)); }
.restore-status--success { border-color: color-mix(in srgb, var(--success) 35%, var(--border-soft)); background: color-mix(in srgb, var(--success) 7%, var(--surface)); }
.restore-status--danger { border-color: color-mix(in srgb, var(--danger) 35%, var(--border-soft)); background: color-mix(in srgb, var(--danger) 7%, var(--surface)); }
.restore-status__icon { color: var(--brand); }
.restore-status__content { min-width: 0; display: grid; gap: 3px; flex: 1; }
.restore-status__content strong { color: var(--text); font-size: 14px; }
.restore-status__content span { color: var(--text-muted); font-size: 12px; line-height: 1.5; }
.restore-status__actions { display: flex; gap: 8px; flex: 0 0 auto; }

.backup-form { display: grid; gap: 15px; }
.backup-option { display: flex; align-items: flex-start; gap: 10px; cursor: pointer; }
.backup-option input { width: 16px; height: 16px; margin: 2px 0 0; accent-color: var(--brand); }
.backup-option span { display: grid; gap: 4px; }
.backup-option strong { color: var(--text); font-size: 13px; line-height: 1.45; }
.backup-option small, .backup-form__help { color: var(--text-muted); font-size: 12px; line-height: 1.55; }
.restore-option { padding: 13px 14px; border: 1px solid var(--border); border-radius: 11px; transition: var(--transition); }
.restore-option.is-active { border-color: #aac0ee; background: #f9fbff; }
.restore-review { margin: 0; }
.restore-form { display: grid; gap: 15px; margin-top: 18px; }
.bootstrap-admin-note { display: flex; align-items: flex-start; gap: 9px; padding: 10px 12px; border-radius: var(--radius-sm); background: color-mix(in srgb, var(--brand) 8%, var(--surface)); color: var(--text-regular); font-size: 12px; line-height: 1.6; }
.bootstrap-admin-note .lp-svg-icon { margin-top: 1px; color: var(--brand); }
.selected-backup-file { display: flex; align-items: center; justify-content: space-between; gap: 12px; padding: 12px; border: 1px solid var(--border-soft); border-radius: var(--radius-sm); background: var(--surface-sunken); }
.selected-backup-file { justify-content: flex-start; color: var(--brand); }
.selected-backup-file div { min-width: 0; display: grid; gap: 3px; }
.selected-backup-file strong { overflow: hidden; color: var(--text); font-size: 13px; text-overflow: ellipsis; white-space: nowrap; }
.selected-backup-file span { color: var(--text-muted); font-size: 12px; }
.backup-form__help { margin: 0; }

.backup-wizard__steps {
  display: grid;
  grid-template-columns: repeat(3, 1fr);
  gap: 0;
  margin: 0 0 22px;
  padding: 0;
  list-style: none;
}

.backup-wizard__steps li {
  position: relative;
  padding: 11px 0 10px;
  border-top: 1px solid var(--border);
  color: var(--text-muted);
  font-size: 11.5px;
}

.backup-wizard__steps li::before {
  content: "";
  position: absolute;
  top: -1px;
  left: 0;
  width: 0;
  height: 2px;
  background: var(--brand);
  transition: width .2s ease;
}

.backup-wizard__steps li.is-active {
  border-top-color: var(--brand);
  color: var(--text);
  font-weight: 650;
}

.backup-wizard__steps li.is-active::before,
.backup-wizard__steps li.is-done::before { width: 100%; }

.backup-wizard__steps li.is-done { color: var(--text-muted); }

.backup-wizard__steps span {
  margin-right: 7px;
  color: var(--brand);
  font: 500 10px/1 ui-monospace, SFMono-Regular, Menlo, monospace;
}

.backup-wizard__body {
  display: grid;
  grid-template-columns: minmax(0, 1fr) 230px;
  gap: 30px;
  min-height: 330px;
  padding-bottom: 8px;
}

.backup-wizard__panel h3 {
  margin: 0 0 6px;
  color: var(--text);
  font-size: 20px;
  font-weight: 640;
  letter-spacing: -.03em;
}

.backup-wizard__lead {
  margin: 0 0 21px;
  color: var(--text-muted);
  font-size: 12px;
  line-height: 1.75;
}

.backup-choice {
  position: relative;
  display: grid;
  grid-template-columns: 40px minmax(0, 1fr) 18px;
  gap: 13px;
  align-items: center;
  padding: 17px 15px;
  margin-bottom: 9px;
  border: 1px solid var(--border);
  border-radius: 11px;
  cursor: pointer;
  transition: var(--transition);
}

.backup-choice input {
  position: absolute;
  opacity: 0;
  pointer-events: none;
}

.backup-choice__mark {
  display: grid;
  place-items: center;
  width: 40px;
  height: 40px;
  border-radius: 10px;
  background: var(--surface-sunken);
  color: var(--text-muted);
}

.backup-choice__copy { min-width: 0; }
.backup-choice__copy strong { display: block; color: var(--text); font-size: 14px; font-weight: 650; }
.backup-choice__copy small { display: block; margin-top: 3px; color: var(--text-muted); font-size: 11.5px; line-height: 1.55; }

.backup-choice__check {
  width: 16px;
  height: 16px;
  border: 1px solid #c6d1e0;
  border-radius: 50%;
  background: #fff;
  box-shadow: inset 0 0 0 3px #fff;
}

.backup-choice.is-active { border-color: #aac0ee; background: #f9fbff; }
.backup-choice.is-active .backup-choice__mark { background: color-mix(in srgb, var(--brand) 12%, var(--surface)); color: var(--brand); }
.backup-choice.is-active .backup-choice__check { border-color: var(--brand); background: var(--brand); }
.backup-choice:focus-within { outline: 2px solid var(--brand); outline-offset: 2px; }

.backup-wizard__fields { display: grid; gap: 14px; }

.backup-wizard__aside {
  padding-left: 23px;
  border-left: 1px solid var(--border);
}

.backup-wizard__aside-label {
  margin: 0 0 13px;
  color: var(--text-muted);
  font: 600 10px/1.3 ui-monospace, SFMono-Regular, Menlo, monospace;
  letter-spacing: .1em;
  text-transform: uppercase;
}

.backup-wizard__aside dl { display: grid; gap: 15px; margin: 0; }
.backup-wizard__aside dt { color: var(--text-muted); font-size: 10.5px; line-height: 1; }
.backup-wizard__aside dd { margin: 5px 0 0; color: var(--text); font-size: 13px; font-weight: 620; line-height: 1.45; }

.backup-wizard__aside-note {
  margin-top: 21px;
  padding-top: 13px;
  border-top: 1px solid var(--border-soft);
  color: var(--text-muted);
  font-size: 11px;
  line-height: 1.75;
}

.backup-wizard__done {
  display: grid;
  place-items: center;
  width: 34px;
  height: 34px;
  margin-bottom: 12px;
  border-radius: 50%;
  background: color-mix(in srgb, var(--success) 12%, var(--surface));
  color: var(--success);
  font-size: 18px;
  font-weight: 700;
}

.backup-review { display: grid; margin: 0; border-top: 1px solid var(--border); }
.backup-review > div { display: flex; justify-content: space-between; gap: 16px; padding: 10px 0; border-bottom: 1px solid var(--border-soft); }
.backup-review dt { color: var(--text-muted); font-size: 12px; }
.backup-review dd { margin: 0; color: var(--text); font-size: 12px; font-weight: 600; text-align: right; }

.backup-wizard__footer { display: flex; align-items: center; justify-content: space-between; gap: 18px; width: 100%; }
.backup-wizard__footer small { color: var(--text-muted); font-size: 10.5px; white-space: nowrap; }
.backup-wizard__buttons { display: flex; flex-wrap: wrap; justify-content: flex-end; gap: 7px; }

.restore-wait { display: grid; gap: 18px; padding: 6px 2px 18px; }
.restore-wait__head { display: flex; align-items: flex-start; gap: 14px; }
.restore-wait__copy { min-width: 0; }
.restore-wait__copy h3 { margin: 0 0 6px; color: var(--text); font-size: 20px; font-weight: 640; letter-spacing: -.03em; }
.restore-wait__copy p { margin: 0; color: var(--text-muted); font-size: 12px; line-height: 1.75; }
.restore-wait__note { margin: 0; padding-top: 14px; border-top: 1px solid var(--border-soft); color: var(--text-muted); font-size: 11.5px; line-height: 1.7; }
.restart-progress__spinner { flex: none; width: 34px; height: 34px; margin-top: 2px; border: 3px solid color-mix(in srgb, var(--brand) 18%, transparent); border-top-color: var(--brand); border-radius: 50%; animation: spin .8s linear infinite; }
.restart-progress__spinner--stopped { animation: none; border-color: var(--warning); }

@media (max-width: 800px) {
  .backup-record { grid-template-columns: 54px minmax(0, 1fr); }
  .backup-record__actions { grid-column: 2; justify-content: flex-start; padding-bottom: 4px; }
  .backup-empty { grid-template-columns: 1fr; gap: 0; padding: 22px 0; }
  .backup-empty__figure { margin-bottom: 8px; font-size: 56px; }
  .backup-ledger { padding: 20px 18px 16px; }
  .backup-ledger__head { align-items: flex-start; flex-direction: column; gap: 8px; }
  .backup-ledger__head-side { width: 100%; justify-content: space-between; }
  .backup-ledger__watermark { left: -3px; font-size: 56px; }
  .backup-wizard__body { grid-template-columns: minmax(0, 1fr); min-height: 0; gap: 0; }
  .backup-wizard__aside { display: none; }
  .backup-wizard__footer { align-items: flex-start; flex-wrap: wrap; gap: 10px; }
  .backup-wizard__buttons { justify-content: flex-start; }
  .restore-status { align-items: flex-start; flex-wrap: wrap; }
  .restore-status__actions { width: 100%; justify-content: flex-end; }
}

@media (max-width: 640px) {
  .backup-record { padding: 18px 0; gap: 14px; }
  .backup-record__title { align-items: flex-start; }
  .backup-ledger__head-side { flex-direction: column; align-items: flex-start; }
  .backup-ledger__actions { width: 100%; }
  .backup-wizard__steps { font-size: 10.5px; }
  .backup-wizard__steps li { padding-top: 9px; }
  .backup-wizard__panel h3 { font-size: 18px; }
  .backup-wizard__footer { flex-direction: column; }
  .backup-wizard__buttons { width: 100%; }
}

:global([data-skin="brutal"]) .backup-ledger,
:global([data-skin="brutal"]) .restore-status,
:global([data-skin="brutal"]) .selected-backup-file,
:global([data-skin="brutal"]) .restore-option { border: var(--brutal-border-width, 2px) solid var(--text); border-radius: 0; box-shadow: var(--brutal-shadow, 3px 3px 0 var(--text)); }
</style>
