<script setup lang="ts">
import { computed, onMounted, reactive, ref, watch } from "vue";
import { useRoute, useRouter } from "vue-router";
import AnimatedCharacters from "@/components/AnimatedCharacters.vue";
import { fetchAuthStatus, login, resetPassword } from "@/api/auth";
import { useAuthStore } from "@/stores/auth";
import { confirm, showConfirm } from "@/composables/useConfirm";
import { toast } from "@/composables/useToast";
import { APP_URL, APP_VERSION } from "@/version";

const router = useRouter();
const route = useRoute();
const auth = useAuthStore();

const loading = ref(false);
const showPassword = ref(false);
const isTyping = ref(false);
const passwordFocused = ref(false);
const passwordValue = ref("");
const twoFactorChallenge = ref("");
const verificationCode = ref("");
const errors = reactive({ username: "", password: "", code: "" });
const needsTwoFactor = computed(() => Boolean(twoFactorChallenge.value));

const loginData = reactive({
  username: "",
  password: "",
  remember: false,
});

const isPasswordGuardMode = computed(() => passwordFocused.value);

watch(
  () => loginData.password,
  (val) => {
    passwordValue.value = val || "";
  },
);

function validate(): boolean {
  if (needsTwoFactor.value) {
    errors.code = verificationCode.value.trim() ? "" : "请输入动态验证码或恢复码";
    return !errors.code;
  }
  errors.username = loginData.username.trim() ? "" : "请输入用户名";
  errors.password = loginData.password ? "" : "请输入密码";
  return !errors.username && !errors.password;
}

function focusPassword() {
  document.getElementById("login-password")?.focus();
}

async function handleLogin() {
  if (loading.value || !validate()) return;
  loading.value = true;
  try {
    const result = needsTwoFactor.value
      ? await login({ challenge: twoFactorChallenge.value, code: verificationCode.value.trim() })
      : await login({
          username: loginData.username.trim(),
          password: loginData.password,
          remember: loginData.remember,
        });
    if (result.two_factor_required && result.challenge) {
      twoFactorChallenge.value = result.challenge;
      verificationCode.value = "";
      toast.info("账号密码已通过，请完成两步验证");
      return;
    }
    await auth.applyLogin(result);
    toast.success("登录成功");
    await router.push(typeof route.query.redirect === "string" ? route.query.redirect : "/admin");
  } catch (e) {
    toast.error(e instanceof Error ? e.message : "登录失败，请检查用户名和密码");
  } finally {
    loading.value = false;
  }
}

function backToPassword() {
  twoFactorChallenge.value = "";
  verificationCode.value = "";
  errors.code = "";
}

function formatCountdown(seconds: number): string {
  const total = Math.max(0, Math.floor(seconds));
  const minutes = Math.floor(total / 60);
  const rest = total % 60;
  return `${String(minutes).padStart(2, "0")}:${String(rest).padStart(2, "0")}`;
}

async function handleForgotPassword() {
  try {
    await confirm({
      title: "重置密码确认",
      icon: "question",
      danger: false,
      size: "md",
      message:
        "系统会在容器日志中输出一枚临时管理员密码。\n\n" +
        "• 完成改密后，新密码会替换原密码，临时密码立即失效。\n" +
        "• 未改密前，临时密码 10 分钟内有效，且不影响原密码。",
      confirmText: "确定重置",
      cancelText: "取消",
    });
  } catch {
    return;
  }

  loading.value = true;
  try {
    const data = await resetPassword();
    const remaining =
      typeof data.remaining_seconds === "number"
        ? `\n有效期剩余 ${formatCountdown(data.remaining_seconds)}`
        : "";
    await showConfirm({
      title: data.reused ? "临时密码仍有效" : "临时密码已生成",
      icon: "info",
      danger: false,
      showCancel: false,
      confirmText: "我知道了",
      message:
        (data.reused
          ? "临时密码仍在有效期内，请查看容器日志获取临时密码。"
          : "已生成临时密码，请查看容器控制台日志获取临时密码。") +
        remaining +
        "\n\n宿主机终端执行（请将 litepan 替换为实际容器名）：\n  docker logs litepan",
    });
  } catch (e) {
    toast.error(e instanceof Error ? e.message : "重置失败，无法连接到服务器");
  } finally {
    loading.value = false;
  }
}

onMounted(async () => {
  try {
    const status = await fetchAuthStatus();
    if (status.is_admin) {
      await auth.applyStatus(status);
      await router.replace("/admin");
    }
  } catch {
    /* 未登录，继续显示登录页 */
  }
});
</script>

<template>
  <div class="login-container">
    <div class="left-panel">
      <div class="characters-area">
        <AnimatedCharacters
          :is-typing="isTyping"
          :show-password="showPassword"
          :password-length="passwordValue.length"
          :is-password-guard-mode="isPasswordGuardMode"
        />
      </div>
      <div class="decor-blur1" />
      <div class="decor-blur2" />
      <div class="decor-grid" />
    </div>

    <div class="right-panel">
      <div class="form-card">
        <div class="form-header">
          <span class="brand-badge" aria-hidden="true">
            <img src="/static/img/logo-l.png" alt="" class="brand-badge__logo" />
          </span>
          <div class="form-heading">
            <h1 class="form-title">{{ needsTwoFactor ? "两步验证" : "欢迎回来" }}</h1>
            <p v-if="needsTwoFactor" class="form-subtitle">请输入验证器生成的 6 位动态码，或使用恢复码</p>
          </div>
        </div>

        <form class="login-form" @submit.prevent="handleLogin">
          <template v-if="!needsTwoFactor">
          <label class="field-label" for="login-username">用户名</label>
          <div class="field-block">
            <input
              id="login-username"
              v-model="loginData.username"
              class="login-input"
              placeholder="请输入用户名"
              autocomplete="username"
              @focus="isTyping = true"
              @blur="isTyping = false"
              @keyup.enter="focusPassword"
            />
            <p v-if="errors.username" class="field-error">{{ errors.username }}</p>
          </div>

          <label class="field-label" for="login-password">密码</label>
          <div class="field-block">
            <div class="input-wrapper input-password-wrapper">
              <input
                id="login-password"
                v-model="loginData.password"
                :type="showPassword ? 'text' : 'password'"
                class="login-input"
                placeholder="请输入密码"
                autocomplete="current-password"
                @focus="passwordFocused = true"
                @blur="passwordFocused = false"
                @keyup.enter="handleLogin"
                @click="passwordFocused = true"
              />
              <span class="eye-toggle" @click.stop="showPassword = !showPassword">
                <svg
                  v-if="showPassword"
                  viewBox="0 0 24 24"
                  width="18"
                  height="18"
                  fill="none"
                  stroke="currentColor"
                  stroke-width="2"
                >
                  <path d="M1 12s4-8 11-8 11 8 11 8-4 8-11 8-11-8-11-8z" />
                  <circle cx="12" cy="12" r="3" />
                </svg>
                <svg
                  v-else
                  viewBox="0 0 24 24"
                  width="18"
                  height="18"
                  fill="none"
                  stroke="currentColor"
                  stroke-width="2"
                >
                  <path
                    d="M17.94 17.94A10.07 10.07 0 0112 20c-7 0-11-8-11-8a18.45 18.45 0 015.06-5.94M9.9 4.24A9.12 9.12 0 0112 4c7 0 11 8 11 8a18.5 18.5 0 01-2.16 3.19m-6.72-1.07a3 3 0 11-4.24-4.24"
                  />
                  <line x1="1" y1="1" x2="23" y2="23" />
                </svg>
              </span>
            </div>
            <p v-if="errors.password" class="field-error">{{ errors.password }}</p>
          </div>

          <div class="login-options">
            <label class="remember-row">
              <input v-model="loginData.remember" type="checkbox" />
              <span>保持登录（30天）</span>
            </label>
            <a href="#" class="forgot-link" @click.prevent="handleForgotPassword">忘记密码？</a>
          </div>
          </template>

          <template v-else>
            <label class="field-label" for="login-verification">验证码</label>
            <div class="field-block">
              <input
                id="login-verification"
                v-model="verificationCode"
                class="login-input verification-input"
                placeholder="6 位动态码 / 恢复码"
                autocomplete="one-time-code"
                inputmode="numeric"
                autofocus
              />
              <p v-if="errors.code" class="field-error">{{ errors.code }}</p>
            </div>
          </template>

          <button type="submit" class="submit-btn" :disabled="loading">
            {{ loading ? "验证中..." : needsTwoFactor ? "验证并登录" : "登录" }}
          </button>
          <button v-if="needsTwoFactor" type="button" class="back-btn" @click="backToPassword">
            返回账号密码登录
          </button>
        </form>

      </div>
      <footer class="login-footer">
        <a class="login-footer__docs" :href="APP_URL" target="_blank" rel="noopener noreferrer">
          首次使用请查阅文档了解初始配置 <span class="login-footer__arrow" aria-hidden="true">↗</span>
        </a>
        <span class="login-footer__version">{{ APP_VERSION }}</span>
      </footer>
    </div>
  </div>
</template>

<style scoped>
.login-container {
  min-height: 100vh;
  display: grid;
  grid-template-columns: 42% minmax(0, 1fr);
}

@media (max-width: 1024px) {
  .login-container {
    grid-template-columns: 1fr;
  }
}

/* 左栏 42% 在中等宽度放不下 550px 的角色坐标，回退到原来的 50/50 以保证完整。 */
@media (min-width: 1025px) and (max-width: 1199px) {
  .login-container {
    grid-template-columns: 1fr 1fr;
  }
}

.left-panel {
  position: relative;
  display: flex;
  flex-direction: column;
  justify-content: flex-end;
  padding: 48px;
  background: linear-gradient(145deg, #0f172a 0%, #1e3a8a 50%, #1e40af 100%);
  overflow: hidden;
}

@media (max-width: 1024px) {
  .left-panel {
    display: none;
  }
}

.characters-area {
  position: relative;
  z-index: 20;
  display: flex;
  align-items: flex-end;
  justify-content: center;
  height: 600px;
}

.decor-blur1,
.decor-blur2,
.decor-grid {
  position: absolute;
  pointer-events: none;
}

.decor-blur1 {
  top: 15%;
  right: 10%;
  width: 300px;
  height: 300px;
  background: rgba(59, 130, 246, 0.25);
  border-radius: 50%;
  filter: blur(80px);
  z-index: 0;
}

.decor-blur2 {
  bottom: 10%;
  left: 5%;
  width: 400px;
  height: 400px;
  background: rgba(30, 64, 175, 0.3);
  border-radius: 50%;
  filter: blur(100px);
  z-index: 0;
}

.decor-grid {
  inset: 0;
  background-image:
    linear-gradient(rgba(255, 255, 255, 0.03) 1px, transparent 1px),
    linear-gradient(90deg, rgba(255, 255, 255, 0.03) 1px, transparent 1px);
  background-size: 40px 40px;
  z-index: 1;
}

.right-panel {
  position: relative;
  display: flex;
  align-items: center;
  justify-content: center;
  padding: 48px 48px 68px;
  background:
    linear-gradient(to right, rgba(30, 58, 138, 0.18) 0%, transparent 18%),
    radial-gradient(circle at 20% 0%, rgba(241, 245, 255, 0.9), transparent 35%),
    radial-gradient(circle at 90% 80%, rgba(219, 234, 254, 0.9), transparent 40%),
    linear-gradient(160deg, #f8fafc 0%, #eef2ff 52%, #eff6ff 100%);
}

.form-card {
  width: 100%;
  max-width: 378px;
  padding: 0;
  background: transparent;
  border: 0;
  border-radius: 0;
  box-shadow: none;
}

.form-header {
  display: flex;
  align-items: center;
  gap: 14px;
  margin-bottom: 30px;
  text-align: left;
}

.brand-badge {
  display: inline-flex;
  flex: none;
  align-items: center;
  justify-content: center;
  width: 36px;
  height: 36px;
  border-radius: 10px;
  background: #1e40af;
}

.brand-badge__logo {
  display: block;
  width: auto;
  height: 24px;
}

.form-heading {
  min-width: 0;
}

.form-title {
  margin: 0;
  font-size: 30px;
  font-weight: 700;
  letter-spacing: -0.03em;
  color: #0b1220;
  line-height: 1.2;
}

.form-subtitle {
  margin: 6px 0 0;
  font-size: 13px;
  color: #64748b;
  line-height: 1.6;
}

.field-block {
  margin-bottom: 20px;
}

.field-label {
  display: block;
  margin: 0 0 7px;
  font-size: 12.5px;
  font-weight: 600;
  color: #334155;
  letter-spacing: 0.01em;
  text-transform: uppercase;
}

.field-error {
  margin: 4px 0 0;
  font-size: 13px;
  color: #dc2626;
}

.input-wrapper {
  position: relative;
  width: 100%;
}

.login-input {
  width: 100%;
  height: 48px;
  padding: 0 14px;
  font-size: 14px;
  color: #111827;
  background: rgba(248, 250, 252, 0.95);
  border: 1px solid #d8dee8;
  border-radius: 12px;
  outline: none;
  box-sizing: border-box;
  transition: border-color 0.2s, box-shadow 0.2s, background 0.2s;
}

.login-input::placeholder {
  color: #9aa4b2;
}

.login-input:hover {
  border-color: #3b82f6;
  background: #fff;
}

.login-input:focus {
  border-color: #1e40af;
  background: #fff;
  box-shadow: 0 0 0 3px rgba(59, 130, 246, 0.14);
}

.verification-input {
  text-align: center;
  letter-spacing: 0.16em;
  font-size: 17px;
  font-weight: 600;
}

.input-password-wrapper .login-input {
  padding-right: 44px;
}

.eye-toggle {
  position: absolute;
  right: 7px;
  top: 50%;
  width: 32px;
  height: 32px;
  border-radius: 8px;
  transform: translateY(-50%);
  color: #748399;
  cursor: pointer;
  display: flex;
  align-items: center;
  justify-content: center;
  transition: color 0.2s, background-color 0.2s;
  z-index: 1;
}

.eye-toggle:hover {
  color: #1e40af;
  background: #edf3ff;
}

.login-options {
  display: flex;
  justify-content: space-between;
  align-items: center;
  width: 100%;
  margin-bottom: 20px;
}

.remember-row {
  display: inline-flex;
  align-items: center;
  gap: 8px;
  font-size: 14px;
  color: #475569;
  cursor: pointer;
}

.forgot-link {
  color: #4c74df;
  font-size: 14px;
  text-decoration: none;
  transition: color 0.2s;
}

.forgot-link:hover {
  color: #1e40af;
}

.submit-btn {
  width: 100%;
  height: 50px;
  font-size: 15px;
  font-weight: 600;
  border-radius: 12px;
  border: none;
  color: #fff;
  letter-spacing: 0.5px;
  cursor: pointer;
  background: linear-gradient(135deg, #1e40af 0%, #4c74df 55%, #02a6f0 100%);
  box-shadow: 0 14px 26px rgba(30, 64, 175, 0.24);
  transition: transform 0.2s, box-shadow 0.2s, opacity 0.2s;
}

.submit-btn:hover:not(:disabled) {
  transform: translateY(-1px);
  box-shadow: 0 16px 28px rgba(30, 64, 175, 0.32);
}

.submit-btn:disabled {
  opacity: 0.72;
  cursor: not-allowed;
}

.back-btn {
  width: 100%;
  margin-top: 12px;
  border: 0;
  background: transparent;
  color: #64748b;
  font-size: 13px;
  cursor: pointer;
}

.back-btn:hover {
  color: #1e40af;
}

.login-footer {
  position: absolute;
  left: 50%;
  bottom: 22px;
  z-index: 5;
  display: flex;
  align-items: center;
  justify-content: center;
  gap: 18px;
  max-width: calc(100% - 32px);
  color: #8c9bb0;
  font-size: 11px;
  line-height: 1.6;
  white-space: nowrap;
  transform: translateX(-50%);
}

.login-footer__docs {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  color: inherit;
  text-decoration: none;
  transition: color 0.2s;
}

.login-footer__docs:hover {
  color: #516a96;
  text-decoration: underline;
  text-underline-offset: 3px;
}

.login-footer__arrow {
  font-size: 12px;
  line-height: 1;
  opacity: 0.72;
}

.login-footer__version {
  color: #a1adbd;
  font-weight: 600;
  letter-spacing: 0.03em;
  font-variant-numeric: tabular-nums;
}

@media (max-width: 1024px) {
  .right-panel {
    padding: 44px 28px 62px;
  }
}

@media (max-width: 560px) {
  .right-panel {
    align-items: flex-start;
    padding: 68px 18px 38px;
  }

  .form-header {
    gap: 11px;
    margin-bottom: 27px;
  }

  .brand-badge {
    width: 32px;
    height: 32px;
    border-radius: 9px;
  }

  .brand-badge__logo {
    height: 21px;
  }

  .form-title {
    font-size: 27px;
  }

  .login-footer {
    bottom: 14px;
    gap: 12px;
    font-size: 10.5px;
  }
}
</style>
