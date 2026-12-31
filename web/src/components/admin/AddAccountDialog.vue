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
import BusySpinner from "@/components/base/BusySpinner.vue";
import FormField from "@/components/base/FormField.vue";
import DriverIcon from "@/components/driver/DriverIcon.vue";
import SvgIcon from "@/components/icons/SvgIcon.vue";
import { APP_NAME } from "@/version";
import DriverPickerStep from "./DriverPickerStep.vue";
import QrLoginModal from "./QrLoginModal.vue";
import DynamicForm from "@/components/form/DynamicForm.vue";

type AddAccountStep = 1 | 2 | 3;
type ConnectionTestState = "testing" | "success" | "failure";

const MIN_CONNECTION_TEST_MS = 1200;
const ECG_PATH =
  "M0 36H50C54 36 57 31 61 31C65 31 68 36 72 36H78L82 42L87 30L92 8L98 62L104 26L109 36H128C132 36 135 31 139 31C143 31 146 36 150 36H156L160 42L165 30L170 8L176 62L182 26L187 36H240";

const props = defineProps<{ open: boolean; editing: Account | null }>();
const emit = defineEmits<{ close: [] }>();

const store = useAccountsStore();
const { visibleDrivers, accounts } = storeToRefs(store);
const { loading: oauthLoading, run: runOAuth, cancel: cancelOAuth } = useOAuthAuth();
const credentialFields = ["access_token", "refresh_token", "cookie", "token_expires", "cookie_expires"];
let initialConfig: Record<string, unknown> = {};

const step = ref<AddAccountStep>(1);
const driverType = ref("");
const name = ref("");
const formValues = ref<Record<string, unknown>>({});
const loadingDrivers = ref(false);
const submitting = ref(false);
const connectionState = ref<ConnectionTestState>("testing");
const connectionError = ref("");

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
    : "选一个网盘，填好授权信息，再确认连接。三步，把它接进 LitePan。",
);
const railLead = computed(() =>
  isEdit.value ? "更新授权信息或连接参数，\n保存后立即生效。" : "把一个网盘接进 LitePan。\n三步，就很顺手。",
);
const accountSteps = computed(() => {
  const steps = [
    { value: 1 as const, number: "01", title: "选择网盘", hint: "想连接哪个服务？" },
    { value: 2 as const, number: "02", title: "配置账号", hint: "填授权、起名字，下一步测试连接。" },
    { value: 3 as const, number: "03", title: "连接测试", hint: "验证并保存账号配置。" },
  ];
  return isEdit.value ? steps.slice(1) : steps;
});
const accountStepsLabel = computed(() => (isEdit.value ? "编辑账号步骤" : "添加账号步骤"));
const configurationHeadline = computed(() => (isEdit.value ? "调整这个账号。" : "把账号接进来。"));
const configurationLead = computed(() =>
  isEdit.value
    ? "按需修改名称、授权信息和连接参数。"
    : `先起个名字，再填入 ${selectedDriver.value?.display_name ?? "所选网盘"} 的授权信息，下一步会测试连接。`,
);
const defaultAccountName = computed(() => accounts.value.find((account) => account.is_default)?.name ?? "");
const supportsOAuth = computed(() => Boolean(selectedDriver.value?.supports_oauth));
const supportsQRLogin = computed(() => Boolean(selectedDriver.value?.supports_qr_login));
const driverDisplayName = computed(
  () => selectedDriver.value?.display_name || driverType.value || "网盘",
);
const connectionStatusTitle = computed(() => {
  if (connectionState.value === "success") return "连通性测试通过";
  if (connectionState.value === "failure") return "连通性测试失败";
  return "正在验证账号配置";
});
const connectionStatusDetail = computed(() => {
  if (connectionState.value === "success") return "账号配置验证通过，已保存。";
  if (connectionState.value === "failure") {
    return connectionError.value.replace(/^(?:添加失败|保存失败)[：:]\s*/, "") || "连接测试没有通过，请稍后重试。";
  }
  return "验证通过后将自动保存，请稍候。";
});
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

function resetConnectionTest() {
  connectionState.value = "testing";
  connectionError.value = "";
}

function resetDialog() {
  cancelOAuth();
  step.value = 1;
  driverType.value = "";
  name.value = "";
  formValues.value = {};
  initialConfig = {};
  resetConnectionTest();
}

watch(
  () => props.open,
  async (open, _, onCleanup) => {
    if (!open) {
      cancelOAuth();
      return;
    }
    resetDialog();
    if (props.editing) {
      step.value = 2;
      driverType.value = props.editing.driver_type;
    }
    let active = true;
    onCleanup(() => { active = false; });
    loadingDrivers.value = true;
    let loadError = "";
    try {
      await store.loadDrivers();
    } catch (e) {
      loadError = getApiErrorMessage(e, "驱动列表加载失败");
    }
    if (!active) return;
    if (loadError || (props.editing && !selectedDriver.value)) {
      toast.error(loadError || "未找到账号对应的驱动");
      emit("close");
      return;
    }
    loadingDrivers.value = false;
    if (props.editing) {
      name.value = props.editing.name;
      let preset: Record<string, unknown> = {};
      try {
        preset = JSON.parse(props.editing.config || "{}");
      } catch {
        preset = {};
      }
      initialConfig = preset;
      initForm(fields.value, preset);
    }
  },
);

function goPrevStep() {
  cancelOAuth();
  formValues.value = {};
  resetConnectionTest();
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
  resetConnectionTest();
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

function buildPayload() {
  return {
    name: name.value.trim(),
    driver_type: driverType.value,
    config: buildConfig(),
    is_active: props.editing?.is_active ?? true,
    is_default: props.editing?.is_default ?? false,
    sort_order: props.editing?.sort_order ?? 0,
  };
}

function wait(ms: number) {
  return new Promise<void>((resolve) => {
    window.setTimeout(resolve, ms);
  });
}

async function waitForMinimumTestTime(startedAt: number) {
  const remaining = MIN_CONNECTION_TEST_MS - (performance.now() - startedAt);
  if (remaining > 0) await wait(remaining);
}

async function submit() {
  if (submitting.value) return;
  const err = validate();
  if (err) {
    toast.warning(err);
    return;
  }
  const payload = buildPayload();
  const editing = props.editing;
  connectionError.value = "";
  connectionState.value = "testing";
  step.value = 3;
  submitting.value = true;
  const startedAt = performance.now();
  try {
    await store.save(payload, editing?.id);
    await waitForMinimumTestTime(startedAt);
    connectionState.value = "success";
  } catch (e) {
    const message = getApiErrorMessage(e, editing ? "保存失败" : "添加失败");
    await waitForMinimumTestTime(startedAt);
    connectionError.value = message;
    connectionState.value = "failure";
  } finally {
    submitting.value = false;
  }
}

function returnToConfig() {
  if (submitting.value) return;
  resetConnectionTest();
  step.value = 2;
}

function finishConnectionTest() {
  emit("close");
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

        <ol class="account-rail__steps" :aria-label="accountStepsLabel">
          <li
            v-for="item in accountSteps"
            :key="item.value"
            :class="{ 'is-active': step === item.value, 'is-done': step > item.value }"
            :aria-current="step === item.value ? 'step' : undefined"
          >
            <b>{{ item.number }}</b>
            <span><strong>{{ item.title }}</strong><small>{{ item.hint }}</small></span>
          </li>
        </ol>

        <div class="account-rail__stat">
          <span>已连接</span>
          <b>{{ accounts.length }} 个账号</b>
          <span v-if="defaultAccountName">· 默认 {{ defaultAccountName }}</span>
        </div>
        <p class="account-rail__foot">{{ isEdit ? "ACCOUNT SETTINGS" : "3 STEPS · ABOUT A MINUTE" }}</p>
      </aside>

      <div class="account-dialog__body">
        <header class="account-dialog__head">
          <span class="account-dialog__mark" aria-hidden="true">ACCOUNT</span>
          <p class="account-dialog__eyebrow">{{ dialogEyebrow }}</p>
          <h1>{{ dialogTitle }}</h1>
          <p>{{ dialogLead }}</p>
        </header>

        <ol class="account-dialog__steps" :aria-label="accountStepsLabel">
          <li
            v-for="item in accountSteps"
            :key="item.value"
            :class="{ 'is-active': step === item.value, 'is-done': step > item.value }"
            :aria-current="step === item.value ? 'step' : undefined"
          >
            <span>{{ item.number }}</span>{{ item.title }}
          </li>
        </ol>

        <div
          class="account-dialog__content"
          :class="{ 'account-dialog__content--connection': loadingDrivers || step === 3 }"
        >
          <BusySpinner v-if="loadingDrivers" />
          <template v-else-if="step === 1">
            <p class="account-dialog__kicker">01 / CHOOSE A SERVICE</p>
            <h2>这次连接哪个网盘？</h2>
            <p class="account-dialog__lead">选一个服务商，认证方式会随网盘自动切换。</p>
            <DriverPickerStep v-model="driverType" :drivers="visibleDrivers" />
          </template>

          <template v-else-if="step === 2">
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

          <template v-else>
            <div
              class="connection-test"
              :class="`connection-test--${connectionState}`"
            >
              <div class="connection-map">
                <div class="connection-node connection-node--app" :title="APP_NAME">
                  <span class="connection-node__app-icon" aria-hidden="true">
                    <img
                      class="connection-node__app-logo"
                      src="@/assets/logo-l.png"
                      alt=""
                      draggable="false"
                    />
                  </span>
                  <strong class="connection-node__name">{{ APP_NAME }}</strong>
                </div>

                <div class="connection-ecg" aria-hidden="true">
                  <svg viewBox="0 0 240 72" preserveAspectRatio="none">
                    <path
                      class="connection-ecg__base"
                      :d="ECG_PATH"
                      pathLength="100"
                      vector-effect="non-scaling-stroke"
                    />
                    <path
                      v-if="connectionState === 'testing'"
                      class="connection-ecg__pulse"
                      :d="ECG_PATH"
                      pathLength="100"
                      vector-effect="non-scaling-stroke"
                    />
                  </svg>
                </div>

                <div class="connection-node connection-node--driver" :title="driverDisplayName">
                  <span class="connection-node__driver-icon" aria-hidden="true">
                    <DriverIcon
                      :logo="selectedDriver?.card_logo"
                      :color="selectedDriver?.card_color"
                      :name="driverDisplayName"
                      :size="36"
                    />
                  </span>
                  <strong class="connection-node__name">{{ driverDisplayName }}</strong>
                </div>
              </div>

              <div
                class="connection-test__status"
                role="status"
                aria-live="polite"
                :aria-busy="connectionState === 'testing'"
              >
                <div class="connection-test__status-head">
                  <span class="connection-test__status-icon" aria-hidden="true">
                    <BusySpinner
                      v-if="connectionState === 'testing'"
                      variant="notch"
                      :size="18"
                    />
                    <SvgIcon
                      v-else-if="connectionState === 'success'"
                      name="circle-check"
                      :size="18"
                    />
                    <SvgIcon v-else name="triangle-exclamation" :size="18" />
                  </span>
                  <strong>{{ connectionStatusTitle }}</strong>
                </div>
                <p>{{ connectionStatusDetail }}</p>
              </div>
            </div>
          </template>
        </div>

        <footer v-if="!loadingDrivers" class="account-dialog__footer">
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
            <template v-if="step === 3">
              <AppButton
                v-if="connectionState === 'failure'"
                variant="ghost"
                :disabled="submitting"
                @click="returnToConfig"
              >
                ← 返回修改
              </AppButton>
              <AppButton
                v-if="connectionState === 'success'"
                variant="primary"
                @click="finishConnectionTest"
              >
                完成
              </AppButton>
              <AppButton
                v-else-if="connectionState === 'failure'"
                variant="primary"
                :disabled="submitting"
                @click="submit"
              >
                重新测试
              </AppButton>
              <AppButton v-else variant="primary" disabled>正在测试…</AppButton>
            </template>
            <template v-else-if="!isEdit && step === 1">
              <AppButton variant="primary" :disabled="!driverType" @click="goStep2">
                下一步 <span aria-hidden="true">→</span>
              </AppButton>
            </template>
            <template v-else-if="!isEdit && step === 2">
              <AppButton variant="ghost" @click="goPrevStep">← 上一步</AppButton>
              <AppButton variant="primary" :disabled="submitting" @click="submit">
                下一步
              </AppButton>
            </template>
            <template v-else>
              <AppButton variant="primary" :disabled="submitting" @click="submit">
                保存并测试
              </AppButton>
            </template>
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

.account-rail__steps {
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
.account-dialog__content--connection { display: flex; align-items: center; justify-content: center; }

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

.connection-test {
  --connection-tone: var(--brand);
  width: 100%;
  max-width: 620px;
}

.connection-test--success {
  --connection-tone: var(--success);
}

.connection-test--failure {
  --connection-tone: var(--danger);
}

.connection-map {
  display: grid;
  grid-template-columns: minmax(0, 1fr) 180px minmax(0, 1fr);
  align-items: center;
  column-gap: 16px;
  min-height: 64px;
}

.connection-node {
  display: flex;
  align-items: center;
  gap: 10px;
  min-width: 0;
}

.connection-node--app {
  justify-self: start;
}

.connection-node--driver {
  justify-self: end;
}

.connection-node__app-icon {
  flex: none;
  display: grid;
  place-items: center;
  width: 36px;
  height: 36px;
  border-radius: var(--radius-md);
  background: var(--brand);
}

.connection-node__app-logo {
  display: block;
  width: auto;
  height: 20px;
}

.connection-node__name {
  display: -webkit-box;
  min-width: 0;
  overflow: hidden;
  overflow-wrap: anywhere;
  color: var(--text);
  font-size: 13px;
  font-weight: 650;
  line-height: 1.35;
  -webkit-box-orient: vertical;
  -webkit-line-clamp: 2;
}

.connection-node__driver-icon {
  flex: none;
  width: 36px;
  height: 36px;
}

.connection-ecg {
  min-width: 0;
  color: var(--connection-tone);
  transition: color .25s ease;
}

.connection-ecg svg {
  display: block;
  width: 100%;
  height: 64px;
  overflow: visible;
}

.connection-ecg__base,
.connection-ecg__pulse {
  fill: none;
  stroke: currentColor;
  stroke-linecap: round;
  stroke-linejoin: round;
}

.connection-ecg__base {
  stroke-width: 1.6;
  opacity: .22;
  transition: opacity .25s ease;
}

.connection-test--success .connection-ecg__base {
  opacity: .82;
}

.connection-test--failure .connection-ecg__base {
  opacity: .68;
}

.connection-ecg__pulse {
  stroke-width: 2;
  stroke-dasharray: 18 82;
  stroke-dashoffset: 0;
  filter: drop-shadow(0 0 4px color-mix(in srgb, var(--connection-tone) 55%, transparent));
  animation: connection-ecg-run 1.2s linear infinite;
}

.connection-test__status {
  display: flex;
  flex-direction: column;
  align-items: center;
  margin-top: 20px;
  text-align: center;
}

.connection-test__status-head {
  display: inline-flex;
  align-items: center;
  gap: 7px;
}

.connection-test__status-icon {
  display: grid;
  flex: none;
  place-items: center;
  width: 18px;
  height: 18px;
  color: var(--connection-tone);
}

.connection-test__status strong {
  display: block;
  color: var(--text);
  font-size: 14px;
  font-weight: 650;
  line-height: 1.4;
}

.connection-test__status p {
  max-width: 520px;
  margin: 5px 0 0;
  color: var(--text-muted);
  font-size: 12.5px;
  line-height: 1.7;
  overflow-wrap: anywhere;
  white-space: pre-line;
}

@keyframes connection-ecg-run {
  from {
    stroke-dashoffset: 0;
  }
  to {
    stroke-dashoffset: -100;
  }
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
  .account-dialog__steps { display: grid; grid-auto-flow: column; grid-auto-columns: minmax(0, 1fr); gap: 0; margin: 22px 0 23px; padding: 0; list-style: none; }
  .account-dialog__kicker { display: none; }
}

@media (max-width: 700px) {
  .account-dialog__body { padding: 24px 20px 18px; }
  .account-dialog__head h1 { font-size: 30px; }
  .account-dialog__content h2 { font-size: 25px; }
  .connection-map { grid-template-columns: minmax(0, 1fr) 56px minmax(0, 1fr); column-gap: 8px; min-height: 58px; }
  .connection-node { gap: 8px; }
  .connection-node__name { font-size: 11.5px; -webkit-line-clamp: 3; }
  .connection-ecg svg { height: 58px; }
  .account-dialog__foot-actions { width: 100%; justify-content: flex-end; }
  .account-dialog__footer { align-items: flex-start; }
}

@media (max-width: 380px) {
  .connection-map { grid-template-columns: minmax(0, 1fr) 44px minmax(0, 1fr); column-gap: 6px; }
  .connection-node { gap: 6px; }
  .connection-node__name { font-size: 11px; }
}
</style>
