<script setup lang="ts">
import { computed, ref, watch } from "vue";
import { storeToRefs } from "pinia";
import { useAccountsStore } from "@/stores/accounts";
import { getApiErrorMessage } from "@/api/client";
import type { Account, FieldSchema } from "@/api/types";
import { toast } from "@/composables/useToast";
import { useOAuthAuth } from "@/composables/useOAuthAuth";
import AppModal from "@/components/base/AppModal.vue";
import AppButton from "@/components/base/AppButton.vue";
import AppInput from "@/components/base/AppInput.vue";
import FormField from "@/components/base/FormField.vue";
import DriverPickerStep from "./DriverPickerStep.vue";
import QrLoginModal from "./QrLoginModal.vue";
import DynamicForm from "@/components/form/DynamicForm.vue";

const props = defineProps<{ open: boolean; editing: Account | null }>();
const emit = defineEmits<{ close: []; saved: [] }>();

const store = useAccountsStore();
const { visibleDrivers, accounts } = storeToRefs(store);
const { loading: oauthLoading, run: runOAuth, cancel: cancelOAuth } = useOAuthAuth();
const credentialFields = ["access_token", "refresh_token", "cookie", "token_expires", "cookie_expires"];
let initialConfig: Record<string, unknown> = {};

const step = ref<1 | 2>(1);
const driverType = ref("");
const name = ref("");
const formValues = ref<Record<string, unknown>>({});
const submitting = ref(false);

const selectedDriver = computed(() => store.driverOf(driverType.value));
const hasVirtualAccount = computed(() => accounts.value.some((account) => account.driver_type === "virtual"));
const fields = computed<FieldSchema[]>(() => selectedDriver.value?.fields ?? []);
const isEdit = computed(() => props.editing !== null);
const dialogTitle = computed(() => (isEdit.value ? "编辑账号" : "添加账号"));
const dialogEyebrow = computed(() =>
  isEdit.value ? "ACCOUNT SETTINGS · LITEPAN STORAGE" : "NEW ACCOUNT · LITEPAN STORAGE",
);
const railKicker = computed(() => (isEdit.value ? "STORAGE / ACCOUNT SETTINGS" : "STORAGE / NEW CONNECTION"));
const dialogLead = computed(() =>
  isEdit.value
    ? "调整这个账号的授权信息或连接参数，保存后立即生效。"
    : "选一个网盘，填好授权信息。两步，把它接进 LitePan。",
);
const railLead = computed(() =>
  isEdit.value ? "更新授权信息或连接参数，\n保存后立即生效。" : "把一个网盘接进 LitePan。\n两步，就很顺手。",
);
const configurationHeadline = computed(() => (isEdit.value ? "调整这个账号。" : "把账号接进来。"));
const configurationLead = computed(() =>
  isEdit.value
    ? "按需修改名称、授权信息和连接参数。"
    : `先起个名字，再填入 ${selectedDriver.value?.display_name ?? "所选网盘"} 的授权信息。`,
);
const defaultAccountName = computed(() => accounts.value.find((account) => account.is_default)?.name ?? "");
const supportsOAuth = computed(() => Boolean(selectedDriver.value?.supports_oauth));
const supportsQRLogin = computed(() => Boolean(selectedDriver.value?.supports_qr_login));
const qrOpen = ref(false);

function parseBooleanSelectValue(f: FieldSchema, raw: unknown) {
  if (f.type !== "select" || !(f.options ?? []).some((o) => o.value === "true" || o.value === "false")) {
    return raw;
  }
  if (typeof raw === "boolean") return raw;
  const normalized = String(raw ?? "").trim().toLowerCase();
  if (normalized === "true") return true;
  if (normalized === "false") return false;
  return raw;
}

function fieldInitialValue(f: FieldSchema, preset: Record<string, unknown>) {
  const raw = preset[f.name] ?? (f.type === "bool" ? false : (f.default ?? ""));
  return parseBooleanSelectValue(f, raw);
}

function initForm(fs: FieldSchema[], preset: Record<string, unknown> = {}) {
  const v: Record<string, unknown> = { ...preset };
  for (const f of fs) {
    v[f.name] = fieldInitialValue(f, preset);
  }
  formValues.value = v;
}

function resetDialog() {
  cancelOAuth();
  step.value = 1;
  driverType.value = "";
  name.value = "";
  formValues.value = {};
  initialConfig = {};
}

watch(
  () => props.open,
  (open) => {
    if (!open) {
      cancelOAuth();
      return;
    }
    store.loadDrivers();
    store.loadAccounts();
    if (props.editing) {
      driverType.value = props.editing.driver_type;
      name.value = props.editing.name;
      let preset: Record<string, unknown> = {};
      try {
        preset = JSON.parse(props.editing.config || "{}");
      } catch {
        preset = {};
      }
      initialConfig = preset;
      initForm(store.driverOf(props.editing.driver_type)?.fields ?? [], preset);
      step.value = 2;
    } else {
      resetDialog();
    }
  },
);

function goPrevStep() {
  cancelOAuth();
  formValues.value = {};
  step.value = 1;
}

function goStep2() {
  if (!driverType.value) {
    toast.warning("请选择驱动类型");
    return;
  }
  if (!isEdit.value && driverType.value === "virtual" && hasVirtualAccount.value) {
    toast.warning("虚拟媒体源账号只能添加一个");
    return;
  }
  if (!isEdit.value && driverType.value === "virtual" && !name.value.trim()) {
    name.value = "虚拟媒体源";
  }
  initForm(fields.value);
  step.value = 2;
}

function buildConfig(): string {
  const cfg: Record<string, unknown> = {};
  const schemaNames = new Set(fields.value.map((f) => f.name));
  for (const f of fields.value) {
    const raw = formValues.value[f.name];
    if (f.type === "bool") {
      cfg[f.name] = Boolean(raw);
    } else if (f.type === "number") {
      const s = String(raw ?? "").trim();
      if (s) cfg[f.name] = s;
    } else if (f.type === "select") {
      const normalized = parseBooleanSelectValue(f, raw);
      if (typeof normalized === "boolean") {
        cfg[f.name] = normalized;
        continue;
      }
      const s = String(normalized ?? "").trim();
      if (s) cfg[f.name] = s;
      else if (f.default) cfg[f.name] = parseBooleanSelectValue(f, f.default);
    } else {
      const s = String(raw ?? "").trim();
      if (s) cfg[f.name] = s;
      else if (f.default) cfg[f.name] = f.default;
    }
  }
  for (const [key, raw] of Object.entries(formValues.value)) {
    if (schemaNames.has(key)) continue;
    const s = String(raw ?? "").trim();
    if (s) cfg[key] = s;
  }
  if (props.editing) {
    for (const key of credentialFields) {
      if (String(cfg[key] ?? "") === String(initialConfig[key] ?? "")) delete cfg[key];
    }
  }
  return JSON.stringify(cfg);
}

function validate(): string | null {
  const trimmed = name.value.trim();
  if (!trimmed) return "请填写账号名称";
  const dup = accounts.value.find(
    (a) =>
      a.name.toLowerCase() === trimmed.toLowerCase() &&
      (!props.editing || a.id !== props.editing.id),
  );
  if (dup) return "账号名称已存在，请使用其他名称";
  for (const f of fields.value) {
    if (!f.required) continue;
    const v = formValues.value[f.name];
    if (f.type === "bool") continue;
    if (!String(v ?? "").trim() && !f.default) return `请填写「${f.label}」`;
  }
  return null;
}

async function submit() {
  const err = validate();
  if (err) {
    toast.warning(err);
    return;
  }
  submitting.value = true;
  try {
    const payload = {
      name: name.value.trim(),
      driver_type: driverType.value,
      config: buildConfig(),
      is_active: props.editing?.is_active ?? true,
      is_default: props.editing?.is_default ?? false,
      sort_order: props.editing?.sort_order ?? 0,
    };
    if (props.editing) {
      await store.update(props.editing.id, payload);
      toast.success("账号已更新");
    } else {
      await store.create(payload);
      toast.success("账号已添加");
    }
    emit("saved");
    emit("close");
  } catch (e) {
    toast.error(getApiErrorMessage(e, "保存失败"));
  } finally {
    submitting.value = false;
  }
}

async function handleOAuth() {
  if (!driverType.value) return;
  const fieldNames = fields.value.map((f) => f.name);
  try {
    const filled = await runOAuth(driverType.value, fieldNames);
    formValues.value = { ...formValues.value, ...filled };
  } catch {
    /* toast 已在 composable 内处理 */
  }
}

function openQRLogin() {
  if (!driverType.value) return;
  qrOpen.value = true;
}

function onQRSuccess(credentials: Record<string, string>) {
  formValues.value = { ...formValues.value, ...credentials };
  qrOpen.value = false;
}

function handleClose() {
  cancelOAuth();
  qrOpen.value = false;
  emit("close");
}
</script>

<template>
  <AppModal :open="open" size="xl" head-close-only body-flush @close="handleClose">
    <div class="account-dialog">
      <aside class="account-rail">
        <p class="account-rail__kicker">{{ railKicker }}</p>
        <span class="account-rail__mark" aria-hidden="true">ACCOUNT</span>
        <h1>{{ dialogTitle }}</h1>
        <p class="account-rail__lead">{{ railLead }}</p>

        <ol v-if="!isEdit" class="account-rail__steps" aria-label="添加账号步骤">
          <li :class="{ 'is-active': step === 1, 'is-done': step === 2 }" :aria-current="step === 1 ? 'step' : undefined">
            <b>01</b>
            <span><strong>选择网盘</strong><small>想连接哪个服务？</small></span>
          </li>
          <li :class="{ 'is-active': step === 2 }" :aria-current="step === 2 ? 'step' : undefined">
            <b>02</b>
            <span><strong>配置账号</strong><small>授权、命名，然后连接。</small></span>
          </li>
        </ol>

        <div v-else class="account-rail__editing">
          <span>正在编辑</span>
          <strong>{{ selectedDriver?.display_name || "网盘账号" }}</strong>
          <small>{{ name.trim() || "未命名账号" }}</small>
        </div>

        <div class="account-rail__stat">
          <span>已连接</span>
          <b>{{ accounts.length }} 个账号</b>
          <span v-if="defaultAccountName">· 默认 {{ defaultAccountName }}</span>
        </div>
        <p class="account-rail__foot">{{ isEdit ? "ACCOUNT SETTINGS" : "2 STEPS · ABOUT A MINUTE" }}</p>
      </aside>

      <div class="account-dialog__body">
        <header class="account-dialog__head">
          <span class="account-dialog__mark" aria-hidden="true">ACCOUNT</span>
          <p class="account-dialog__eyebrow">{{ dialogEyebrow }}</p>
          <h1>{{ dialogTitle }}</h1>
          <p>{{ dialogLead }}</p>
        </header>

        <ol v-if="!isEdit" class="account-dialog__steps" aria-label="添加账号步骤">
          <li :class="{ 'is-active': step === 1, 'is-done': step === 2 }" :aria-current="step === 1 ? 'step' : undefined">
            <span>01</span>选择网盘
          </li>
          <li :class="{ 'is-active': step === 2 }" :aria-current="step === 2 ? 'step' : undefined">
            <span>02</span>配置账号
          </li>
        </ol>

        <div class="account-dialog__content">
          <template v-if="step === 1">
            <p class="account-dialog__kicker">01 / CHOOSE A SERVICE</p>
            <h2>这次连接哪个网盘？</h2>
            <p class="account-dialog__lead">选一个服务商，认证方式会随网盘自动切换。</p>
            <DriverPickerStep v-model="driverType" :drivers="visibleDrivers" />
          </template>

          <template v-else>
            <p class="account-dialog__kicker">02 / CONNECT</p>
            <h2>{{ configurationHeadline }}</h2>
            <p class="account-dialog__lead">{{ configurationLead }}</p>
            <p v-if="selectedDriver?.setup_hint" class="account-form__hint">{{ selectedDriver.setup_hint }}</p>

            <div class="account-form">
              <FormField label="账号名称" required>
                <AppInput v-model="name" placeholder="请输入账号名称" />
              </FormField>

              <DynamicForm :fields="fields" v-model="formValues" />
            </div>
          </template>
        </div>

        <footer class="account-dialog__footer">
          <div class="account-dialog__auth-actions">
            <AppButton
              v-if="step === 2 && supportsOAuth"
              variant="primary"
              :disabled="oauthLoading || submitting"
              @click="handleOAuth"
            >
              {{ oauthLoading ? "正在获取…" : isEdit ? "重新获取 Token" : "自动获取 Token" }}
            </AppButton>
            <AppButton
              v-if="step === 2 && supportsQRLogin"
              variant="primary"
              :disabled="submitting"
              @click="openQRLogin"
            >
              {{ isEdit ? "重新扫码获取" : "扫码获取授权" }}
            </AppButton>
          </div>
          <div class="account-dialog__foot-actions">
            <AppButton v-if="!isEdit && step === 2" variant="ghost" @click="goPrevStep">← 上一步</AppButton>
            <AppButton
              v-if="!isEdit && step === 1"
              variant="primary"
              :disabled="!driverType"
              @click="goStep2"
            >
              下一步 <span aria-hidden="true">→</span>
            </AppButton>
            <AppButton v-else variant="primary" :disabled="submitting" @click="submit">
              {{ submitting ? "测试中…" : isEdit ? "保存修改" : "添加账号" }}
            </AppButton>
          </div>
        </footer>
      </div>
    </div>
  </AppModal>

  <QrLoginModal
    :open="qrOpen"
    :driver-type="driverType"
    :config="buildConfig()"
    :device-options="selectedDriver?.qr_devices ?? []"
    :device-field="selectedDriver?.qr_device_field ?? ''"
    @success="onQRSuccess"
    @close="qrOpen = false"
  />
</template>

<style scoped>
.account-dialog {
  display: flex;
  width: 100%;
  min-height: 80vh;
  overflow: hidden;
  border-radius: var(--radius-md);
  background: var(--surface);
}

.account-rail {
  position: relative;
  display: flex;
  flex: 0 0 320px;
  flex-direction: column;
  min-width: 0;
  padding: 34px 30px 25px;
  overflow: hidden;
  border-right: 1px solid var(--border);
  background: color-mix(in srgb, var(--brand) 3%, var(--surface-sunken));
}

.account-rail__kicker {
  position: relative;
  z-index: 1;
  margin: 0;
  color: var(--text-muted);
  font-size: 10px;
  font-weight: 600;
  letter-spacing: .12em;
  line-height: 1.3;
  text-transform: uppercase;
}

.account-rail__mark {
  position: absolute;
  top: 155px;
  left: 18px;
  z-index: 0;
  color: var(--brand);
  font-family: ui-monospace, "SFMono-Regular", Menlo, Consolas, monospace;
  font-size: 83px;
  font-weight: 600;
  letter-spacing: -.07em;
  line-height: .8;
  opacity: .06;
  pointer-events: none;
  user-select: none;
  white-space: nowrap;
  -webkit-mask-image: linear-gradient(135deg, #000 0, #000 58%, transparent 100%);
  mask-image: linear-gradient(135deg, #000 0, #000 58%, transparent 100%);
}

.account-rail > :not(.account-rail__mark) { position: relative; z-index: 1; }

.account-rail h1 {
  margin: 34px 0 14px;
  color: var(--text);
  font-size: 49px;
  font-weight: 650;
  letter-spacing: -.06em;
  line-height: 1.08;
}

.account-rail__lead {
  max-width: 220px;
  margin: 0;
  color: var(--text-muted);
  font-size: 12px;
  line-height: 1.8;
  white-space: pre-line;
}

.account-rail__steps,
.account-rail__editing {
  display: grid;
  gap: 0;
  margin: 34px 0 0;
  padding: 0;
  list-style: none;
}

.account-rail__steps li {
  position: relative;
  display: grid;
  grid-template-columns: 43px minmax(0, 1fr);
  gap: 12px;
  padding: 15px 0;
  border-top: 1px solid var(--border);
  color: var(--text-muted);
  font-size: 11.5px;
}

.account-rail__steps li:first-child { border-top-color: transparent; }

.account-rail__steps b {
  display: block;
  color: var(--brand);
  font-family: ui-monospace, "SFMono-Regular", Menlo, Consolas, monospace;
  font-size: 25px;
  font-weight: 500;
  letter-spacing: -.08em;
  line-height: 1;
}

.account-rail__steps strong { display: block; color: inherit; font-size: 12.5px; font-weight: 620; line-height: 1.4; }
.account-rail__steps small { display: block; margin-top: 3px; color: inherit; font-size: 10.5px; line-height: 1.45; }
.account-rail__steps li.is-active { color: var(--text); }
.account-rail__steps li.is-active strong { font-weight: 650; }
.account-rail__steps li.is-active::after {
  content: "";
  position: absolute;
  right: 0;
  bottom: 0;
  left: 0;
  height: 2px;
  border-radius: 2px;
  background: var(--brand);
}
.account-rail__steps li.is-done { color: var(--text-muted); }

.account-rail__editing {
  gap: 4px;
  margin-top: 34px;
  padding-top: 15px;
  border-top: 1px solid var(--brand);
}

.account-rail__editing span { color: var(--text-muted); font-size: 10.5px; }
.account-rail__editing strong { color: var(--text); font-size: 25px; font-weight: 650; letter-spacing: -.03em; line-height: 1.25; }
.account-rail__editing small { color: var(--text-muted); font-size: 11px; }

.account-rail__stat {
  display: flex;
  align-items: baseline;
  flex-wrap: wrap;
  gap: 6px;
  margin-top: auto;
  padding-top: 20px;
  border-top: 1px solid var(--border-soft);
  color: var(--text-muted);
  font-size: 10.5px;
}

.account-rail__stat b { color: var(--text); font-size: 12px; font-weight: 650; }
.account-rail__foot { margin: 11px 0 0; color: var(--text-muted); font-size: 9.5px; letter-spacing: .06em; line-height: 1.4; }

.account-dialog__body {
  display: flex;
  flex: 1;
  flex-direction: column;
  min-width: 0;
  padding: 32px 42px 24px;
}

.account-dialog__head { display: none; }

.account-dialog__head {
  position: relative;
  z-index: 0;
  padding-right: 52px;
}

.account-dialog__mark {
  position: absolute;
  top: 29px;
  left: -4px;
  z-index: 0;
  color: var(--brand);
  font-family: ui-monospace, "SFMono-Regular", Menlo, Consolas, monospace;
  font-size: 78px;
  font-weight: 600;
  letter-spacing: -.065em;
  line-height: .8;
  opacity: .065;
  pointer-events: none;
  user-select: none;
  white-space: nowrap;
  -webkit-mask-image: linear-gradient(90deg, #000 0, #000 61%, transparent 100%);
  mask-image: linear-gradient(90deg, #000 0, #000 61%, transparent 100%);
}

.account-dialog__head > :not(.account-dialog__mark) { position: relative; z-index: 1; }

.account-dialog__eyebrow {
  margin: 0;
  color: var(--text-muted);
  font-size: 10px;
  font-weight: 600;
  letter-spacing: .13em;
  line-height: 1.3;
  text-transform: uppercase;
}

.account-dialog__head h1 {
  margin: 10px 0 6px;
  color: var(--text);
  font-size: 36px;
  font-weight: 650;
  letter-spacing: -.05em;
  line-height: 1.15;
}

.account-dialog__head > p:last-child {
  max-width: 540px;
  margin: 0;
  color: var(--text-muted);
  font-size: 12.5px;
  line-height: 1.8;
}

.account-dialog__steps { display: none; }

.account-dialog__steps li {
  position: relative;
  padding: 11px 0 10px;
  border-top: 1px solid var(--border);
  color: var(--text-muted);
  font-size: 11.5px;
}

.account-dialog__steps li::before {
  content: "";
  position: absolute;
  top: -1px;
  left: 0;
  width: 0;
  height: 2px;
  background: var(--brand);
  transition: width .2s ease;
}

.account-dialog__steps li.is-active { border-top-color: var(--brand); color: var(--text); font-weight: 650; }
.account-dialog__steps li.is-active::before,
.account-dialog__steps li.is-done::before { width: 100%; }
.account-dialog__steps li.is-done { color: var(--text-muted); }
.account-dialog__steps span { margin-right: 7px; color: var(--brand); font-size: 10px; font-weight: 500; }

.account-dialog__content { flex: 1; }

.account-dialog__kicker {
  margin: 0 0 12px;
  color: var(--brand);
  font-size: 10px;
  font-weight: 600;
  letter-spacing: .12em;
  line-height: 1.3;
  text-transform: uppercase;
}

.account-dialog__content h2 {
  margin: 0 0 6px;
  color: var(--text);
  font-size: 30px;
  font-weight: 640;
  letter-spacing: -.045em;
  line-height: 1.2;
}

.account-dialog__lead {
  max-width: 450px;
  margin: 0 0 18px;
  color: var(--text-muted);
  font-size: 12px;
  line-height: 1.75;
}

.account-form { display: grid; gap: 16px; }

.account-form__hint {
  margin: 0 0 16px;
  padding: 10px 12px;
  border: 1px solid var(--border-soft);
  border-radius: var(--radius-sm);
  background: var(--surface-sunken);
  color: var(--text-muted);
  font-size: 12px;
  line-height: 1.65;
}

.account-dialog__auth-actions {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 10px;
}

.account-dialog__footer {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 16px;
  margin-top: 18px;
  padding-top: 3px;
}

.account-dialog__foot-actions {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  justify-content: flex-end;
  gap: 8px;
  margin-left: auto;
}

@media (max-width: 1100px) {
  .account-rail { display: none; }
  .account-dialog__body { padding: 28px 32px 22px; }
  .account-dialog__head { display: block; }
  .account-dialog__steps { display: grid; grid-template-columns: repeat(2, 1fr); gap: 0; margin: 22px 0 23px; padding: 0; list-style: none; }
  .account-dialog__kicker { display: none; }
}

@media (max-width: 700px) {
  .account-dialog__body { padding: 24px 20px 18px; }
  .account-dialog__head h1 { font-size: 30px; }
  .account-dialog__content h2 { font-size: 25px; }
  .account-dialog__foot-actions { width: 100%; justify-content: flex-end; }
  .account-dialog__footer { align-items: flex-start; }
}
</style>
