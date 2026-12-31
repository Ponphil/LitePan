<script setup lang="ts">
import { computed, ref } from "vue";
import AppButton from "@/components/base/AppButton.vue";
import AppModal from "@/components/base/AppModal.vue";
import SvgIcon from "@/components/icons/SvgIcon.vue";
import AdminNavIcon from "@/components/admin/AdminNavIcon.vue";
import "@/styles/admin-menu.css";
import { confirm } from "@/composables/useConfirm";
import { toast } from "@/composables/useToast";
import { getApiErrorMessage } from "@/api/client";
import { saveAdminMenuConfig } from "@/api/adminMenu";
import {
  buildAdminMenuOverrides,
  emptyAdminMenuOverrides,
  type AdminMenuAppearance,
  type AdminMenuOverrides,
  type ResolvedAdminPage,
} from "@/config/adminMenu";

const eyeOpen = "M2 12s3.5-6 10-6 10 6 10 6-3.5 6-10 6S2 12 2 12ZM14.5 12a2.5 2.5 0 1 1-5 0 2.5 2.5 0 1 1 5 0Z";
const eyeClosed = "M2 12s3.5-6 10-6c2.4 0 4.4.9 6 2.1M22 12s-3.5 6-10 6c-2.4 0-4.4-.9-6-2.1M4 4l16 16";

const sizes = [
  { value: "small", label: "小" },
  { value: "standard", label: "标准" },
  { value: "large", label: "大" },
] as const;

const props = defineProps<{
  pages: ResolvedAdminPage[];
  activeKey: string;
  appearance: AdminMenuAppearance;
  showStrmScrape: boolean;
}>();
const emit = defineEmits<{ close: []; saved: [AdminMenuOverrides] }>();

const draft = ref(props.pages.map((page) => ({ ...page })));
const draftAppearance = ref({ ...props.appearance });
const draftShowStrmScrape = ref(props.showStrmScrape);
const sizePosition = computed({
  get: () => sizes.findIndex(({ value }) => value === draftAppearance.value.size),
  set: (index: number) => { draftAppearance.value.size = sizes[index].value; },
});
const sizeLabel = computed(() => sizes[sizePosition.value]?.label ?? "标准");
const saving = ref(false);
const resetting = ref(false);

const visibleDraft = computed(() => draft.value.filter((page) => !page.hidden));
const previewActiveKey = computed(() =>
  visibleDraft.value.find((page) => page.key === props.activeKey)?.key ?? visibleDraft.value[0]?.key,
);
const visibleCount = computed(() => visibleDraft.value.length);
const hiddenCount = computed(() => draft.value.length - visibleCount.value);
const errors = computed(() => {
  const next: Record<string, string> = {};
  for (const page of draft.value) {
    const label = page.label.trim();
    if (!label) next[page.key] = "名称不能为空";
    else if (label.length > 6) next[page.key] = "不能超过 6 个字";
  }
  return next;
});
const canSave = computed(() => !saving.value && !resetting.value && Object.keys(errors.value).length === 0);

function move(index: number, delta: number) {
  const target = index + delta;
  if (target < 0 || target >= draft.value.length) return;
  const next = [...draft.value];
  const [item] = next.splice(index, 1);
  next.splice(target, 0, item);
  draft.value = next;
}

function toggleHidden(index: number) {
  const page = draft.value[index];
  if (!page || page.lockVisible) return;
  page.hidden = !page.hidden;
}

async function save() {
  if (!canSave.value) return;
  saving.value = true;
  try {
    const config = buildAdminMenuOverrides(draft.value, draftAppearance.value, draftShowStrmScrape.value);
    emit("saved", await saveAdminMenuConfig(config));
  } catch (error) {
    toast.error(getApiErrorMessage(error, "保存菜单失败"));
  } finally {
    saving.value = false;
  }
}

async function resetDefault() {
  const ok = await confirm({
    title: "恢复默认菜单？",
    message: "将恢复菜单名称、显示、排序及侧栏样式和大小。",
    confirmText: "恢复默认",
    cancelText: "取消",
    danger: true,
  }).catch(() => false);
  if (!ok) return;
  resetting.value = true;
  try {
    const saved = await saveAdminMenuConfig(emptyAdminMenuOverrides());
    emit("saved", saved);
  } catch (error) {
    toast.error(getApiErrorMessage(error, "恢复默认菜单失败"));
  } finally {
    resetting.value = false;
  }
}
</script>

<template>
  <AppModal :open="true" size="xl" head-close-only body-flush @close="emit('close')">
    <div class="menu-editor">
      <aside class="menu-editor__side">
        <span class="menu-editor__mark" aria-hidden="true">MENU</span>
        <p class="menu-editor__kicker">SIDEBAR / MENU EDITOR</p>
        <h2 class="menu-editor__title">把侧栏，<br>排成你的样子</h2>

        <div
          class="preview__app"
          aria-hidden="true"
          :class="{ 'preview__app--cut': draftAppearance.selection === 'cut-owl' }"
          :data-preview-size="draftAppearance.size"
        >
          <div class="preview__brand">
            <img src="@/assets/logo.png" alt="">
          </div>
          <div class="preview__nav">
            <div
              v-for="page in visibleDraft"
              :key="page.key"
              class="preview__item"
              :class="{ 'preview__item--active': page.key === previewActiveKey }"
            >
              <AdminNavIcon :name="page.icon" />
              <span class="preview__label">{{ page.label.trim() || "未命名" }}</span>
              <span
                v-if="page.key === previewActiveKey && draftAppearance.selection === 'cut-owl'"
                class="admin-nav-arrows preview__arrows"
              >
                <i>›</i><i>›</i><i>›</i>
              </span>
            </div>
          </div>
          <div class="preview__user">
            <span class="preview__avatar">A</span>
            <span>admin<small>管理员</small></span>
          </div>
        </div>
        <p class="menu-editor__side-foot" aria-hidden="true">MEDIA SYNC · SIDEBAR</p>
      </aside>

      <div class="menu-editor__main">
        <section class="menu-list" aria-labelledby="menu-editor-nav-title">
          <header class="menu-list__head">
            <div>
              <p class="menu-list__eyebrow">NAVIGATION</p>
              <h4 id="menu-editor-nav-title">导航菜单</h4>
            </div>
            <p class="menu-list__meta"><strong>{{ visibleCount }}</strong> 项显示 · {{ hiddenCount }} 项隐藏</p>
          </header>

          <div class="menu-list__rows">
            <div
              v-for="(page, index) in draft"
              :key="page.key"
              class="menu-row"
              :class="{ 'menu-row--hidden': page.hidden }"
            >
              <span class="menu-row__index">{{ String(index + 1).padStart(2, "0") }}</span>

              <span class="menu-row__icon" aria-hidden="true">
                <AdminNavIcon :name="page.icon" />
              </span>

              <div class="menu-row__field">
                <span class="sr-only">菜单名称</span>
                <input
                  v-model="page.label"
                  class="menu-row__input"
                  type="text"
                  maxlength="6"
                  :aria-invalid="Boolean(errors[page.key])"
                />
                <span v-if="errors[page.key]" class="menu-row__error">{{ errors[page.key] }}</span>
              </div>

              <div class="menu-row__tools">
                <span v-if="page.hidden" class="menu-row__hidden">已隐藏</span>
                <span
                  v-if="page.lockVisible"
                  class="menu-row__icon-btn menu-row__icon-btn--locked"
                  title="存储管理、系统设置不可隐藏"
                  aria-label="固定显示"
                >
                  <svg viewBox="0 0 24 24" aria-hidden="true">
                    <rect x="5" y="10" width="14" height="10" rx="2" />
                    <path d="M8 10V7a4 4 0 0 1 8 0v3" />
                  </svg>
                </span>
                <button
                  v-else
                  type="button"
                  class="menu-row__icon-btn menu-row__eye"
                  :title="page.hidden ? '显示' : '隐藏'"
                  :aria-label="page.hidden ? '显示' : '隐藏'"
                  @click="toggleHidden(index)"
                >
                  <svg viewBox="0 0 24 24" aria-hidden="true">
                    <path :d="page.hidden ? eyeClosed : eyeOpen" />
                  </svg>
                </button>

                <button
                  type="button"
                  class="menu-row__icon-btn"
                  title="上移"
                  aria-label="上移"
                  :disabled="index === 0"
                  @click="move(index, -1)"
                >
                  <SvgIcon name="chevron-up" :size="13" />
                </button>
                <button
                  type="button"
                  class="menu-row__icon-btn"
                  title="下移"
                  aria-label="下移"
                  :disabled="index === draft.length - 1"
                  @click="move(index, 1)"
                >
                  <SvgIcon name="chevron-down" :size="13" />
                </button>
              </div>

              <template v-if="page.key === 'tools'">
                <span class="menu-row__scrape">STRM 刮削</span>
                <div class="menu-row__tools">
                  <span v-if="!draftShowStrmScrape" class="menu-row__hidden">已隐藏</span>
                  <button
                    type="button"
                    role="switch"
                    class="menu-row__icon-btn menu-row__eye"
                    aria-label="显示 STRM 刮削页面"
                    :title="draftShowStrmScrape ? '隐藏' : '显示'"
                    :aria-checked="draftShowStrmScrape"
                    :disabled="saving || resetting"
                    @click="draftShowStrmScrape = !draftShowStrmScrape"
                  >
                    <svg viewBox="0 0 24 24" aria-hidden="true">
                      <path :d="draftShowStrmScrape ? eyeOpen : eyeClosed" />
                    </svg>
                  </button>
                </div>
              </template>
            </div>
          </div>
          <p class="menu-list__hint">名称最多 6 个字 · 用箭头调整顺序</p>
        </section>

        <div class="appearance">
          <fieldset class="appearance__field" :disabled="saving || resetting">
            <legend>选中样式</legend>
            <div class="appearance__options">
              <label>
                <input v-model="draftAppearance.selection" class="sr-only" type="radio" name="menu-selection" value="rounded" />
                <span>经典式</span>
              </label>
              <label>
                <input v-model="draftAppearance.selection" class="sr-only" type="radio" name="menu-selection" value="cut-owl" />
                <span>逐风箭</span>
              </label>
            </div>
          </fieldset>

          <div class="appearance__field">
            <div class="appearance__field-head">
              <label for="admin-menu-size">sidebar 缩放</label>
              <span>{{ sizeLabel }}</span>
            </div>
            <input
              id="admin-menu-size"
              v-model.number="sizePosition"
              class="appearance__slider"
              type="range"
              min="0"
              max="2"
              step="1"
              :style="{ '--slider-position': `${sizePosition * 50}%` }"
              :aria-valuetext="sizes[sizePosition].label"
              :disabled="saving || resetting"
            />
            <div class="appearance__ticks" aria-hidden="true">
              <span v-for="(size, index) in sizes" :key="size.value" :class="{ 'is-current': index === sizePosition }">
                {{ size.label }}
              </span>
            </div>
          </div>
        </div>

        <footer class="menu-editor__foot">
          <button class="menu-editor__reset" type="button" :disabled="saving || resetting" @click="resetDefault">
            {{ resetting ? "恢复中…" : "恢复默认" }}
          </button>
          <span class="menu-editor__spacer"></span>
          <AppButton variant="ghost" size="sm" class="menu-editor__save" :disabled="!canSave" @click="save">
            <SvgIcon name="check" :size="13" />
            {{ saving ? "保存中…" : "保存" }}
          </AppButton>
        </footer>
      </div>
    </div>
  </AppModal>
</template>

<style scoped>
.menu-editor {
  display: grid;
  grid-template-columns: 330px minmax(0, 1fr);
  min-width: 0;
  background: var(--surface);
}

.menu-editor__side {
  position: relative;
  display: flex;
  flex-direction: column;
  min-width: 0;
  padding: 32px 30px 25px;
  overflow: hidden;
  border-right: 1px solid var(--border-soft);
  background: color-mix(in srgb, var(--brand) 3%, var(--surface-sunken));
}

.menu-editor__mark {
  position: absolute;
  z-index: 0;
  top: 48px;
  left: 86px;
  color: var(--brand);
  font: 600 98px/.8 var(--font-mono, ui-monospace, monospace);
  letter-spacing: -.07em;
  opacity: .08;
  pointer-events: none;
  white-space: nowrap;
  -webkit-mask-image: linear-gradient(160deg, #000 35%, transparent 110%);
  mask-image: linear-gradient(160deg, #000 35%, transparent 110%);
}

.menu-editor__side > :not(.menu-editor__mark) { position: relative; z-index: 1; }

.menu-editor__kicker {
  margin: 0;
  color: var(--brand);
  font: 600 10px/1.4 var(--font-mono, ui-monospace, monospace);
  letter-spacing: .13em;
  text-transform: uppercase;
}

.menu-editor__title {
  margin: 35px 0 24px;
  color: var(--text);
  font-size: 42px;
  font-weight: 650;
  letter-spacing: -.06em;
  line-height: 1.08;
}

.preview__app {
  --admin-menu-icon-size: 15px;
  --preview-row-height: 36px;
  --preview-font-size: 14px;
  flex: 1 0 390px;
  display: flex;
  flex-direction: column;
  padding: 16px 13px 11px;
  overflow: hidden;
  border-radius: 16px;
  background: var(--brand-gradient);
  color: #fff;
}

.preview__app[data-preview-size="small"] { --preview-font-size: 13px; }
.preview__app[data-preview-size="large"] { --preview-font-size: 16px; }

.preview__brand { display: flex; align-items: center; height: 32px; margin-bottom: 8px; padding: 0 4px; }
.preview__brand img { display: block; width: 93px; height: auto; }

.preview__nav { display: flex; flex-direction: column; gap: 4px; min-width: 0; }

.preview__item {
  position: relative;
  display: flex;
  align-items: center;
  gap: 8px;
  height: var(--preview-row-height);
  padding: 0 9px;
  overflow: hidden;
  border-radius: 8px;
  color: rgb(255 255 255 / 82%);
  font-size: var(--preview-font-size);
  font-weight: 500;
  line-height: 1.2;
  white-space: nowrap;
}

.preview__label { overflow: hidden; text-overflow: ellipsis; }
.preview__item .admin-nav-icon { width: 18px; }

.preview__item--active {
  background: var(--admin-nav-active-bg);
  color: var(--admin-nav-active-color);
  font-weight: 650;
  box-shadow: 0 3px 8px rgb(15 42 110 / 20%);
}

.preview__arrows { top: 50%; right: 9px; transform: translateY(-50%); }
.preview__app--cut .preview__nav { margin-right: -13px; }
.preview__app--cut .preview__item--active { border-radius: 8px 0 0 8px; padding-right: 43px; }

.preview__user {
  display: flex;
  align-items: center;
  gap: 8px;
  margin-top: auto;
  padding: 9px 4px 0;
  color: rgb(255 255 255 / 84%);
  font-size: 10.5px;
  line-height: 1.3;
}

.preview__avatar {
  display: grid;
  place-items: center;
  flex: none;
  width: 25px;
  height: 25px;
  border-radius: 8px;
  background: rgb(255 255 255 / 22%);
  font-size: 11px;
  font-weight: 650;
}

.preview__user small { display: block; color: rgb(255 255 255 / 56%); font-size: 9px; }

.menu-editor__side-foot {
  margin: auto 0 0;
  padding-top: 20px;
  color: var(--text-muted);
  font: 500 9px/1.4 var(--font-mono, ui-monospace, monospace);
  letter-spacing: .08em;
  text-transform: uppercase;
}

.menu-editor__main {
  display: flex;
  flex-direction: column;
  min-width: 0;
  padding: 31px 32px 0;
}

.menu-list { min-width: 0; }

.menu-list__head {
  display: flex;
  align-items: flex-end;
  justify-content: space-between;
  gap: 16px;
  padding-bottom: 14px;
  border-bottom: 1px solid var(--border);
}

.menu-list__eyebrow {
  margin: 0 0 4px;
  color: var(--brand);
  font: 600 9px/1.3 var(--font-mono, ui-monospace, monospace);
  letter-spacing: .12em;
  text-transform: uppercase;
}

.menu-list__head h4 {
  margin: 0;
  color: var(--text);
  font-size: 26px;
  font-weight: 640;
  letter-spacing: -.04em;
  line-height: 1.2;
}

.menu-list__meta { margin: 0 0 2px; color: var(--text-muted); font-size: 11px; white-space: nowrap; }
.menu-list__meta strong { color: var(--text); font-weight: 650; }

.menu-list__rows { display: flex; flex-direction: column; }

.menu-row {
  display: grid;
  grid-template-columns: 19px 28px minmax(0, 1fr) auto;
  align-items: center;
  gap: 9px;
  min-height: 49px;
  padding: 4px 2px 4px 0;
  border-bottom: 1px solid var(--border-soft);
  transition: background .15s ease;
}

.menu-row:last-child { border-bottom: 0; }
.menu-row:hover { background: color-mix(in srgb, var(--brand) 2.8%, var(--surface)); }
.menu-row--hidden .menu-row__input { color: var(--text-muted); }
.menu-row--hidden .menu-row__icon { opacity: .55; }

.menu-row__index { color: var(--text-muted); font: 500 10px/1 var(--font-mono, ui-monospace, monospace); text-align: right; }

.menu-row__icon {
  display: grid;
  place-items: center;
  width: 28px;
  height: 28px;
  border-radius: 8px;
  background: var(--surface-sunken);
  color: var(--text-regular);
  --admin-menu-icon-size: 14px;
}

.menu-row__field { min-width: 0; }

.menu-row__input {
  width: 100%;
  height: 33px;
  padding: 0 9px;
  border: 1px solid transparent;
  border-radius: 8px;
  background: transparent;
  color: var(--text);
  font: inherit;
  font-size: 14px;
  font-weight: 600;
}

.menu-row__input:hover { border-color: var(--border); }

.menu-row__input:focus {
  outline: none;
  border-color: var(--brand);
  background: var(--surface);
  box-shadow: 0 0 0 2px var(--brand-soft);
}

.menu-row__input[aria-invalid="true"] { border-color: var(--danger); }

.menu-row__error { display: block; padding: 0 9px; color: var(--danger); font-size: 10px; line-height: 1.4; }
.menu-row__error:empty { display: none; }

.menu-row__tools { display: grid; grid-template-columns: 1fr repeat(3, 28px); align-items: center; gap: 1px; }
.menu-row__eye, .menu-row__icon-btn--locked { grid-column: 2; }

.menu-row__scrape {
  grid-column: 3;
  display: flex;
  align-items: center;
  gap: 8px;
  padding-left: 12px;
  color: var(--text-muted);
  font-size: 12.5px;
  font-weight: 500;
}

.menu-row__scrape::before {
  content: "";
  width: 12px;
  height: 13px;
  margin-top: -13px;
  border: solid var(--border);
  border-width: 0 0 1.5px 1.5px;
  border-bottom-left-radius: 4px;
}

.menu-row__hidden {
  margin-right: 5px;
  padding: 2px 7px;
  border-radius: var(--radius-pill);
  background: var(--border-soft);
  color: var(--text-muted);
  font-size: 9.5px;
  white-space: nowrap;
}

.menu-row__icon-btn {
  display: grid;
  place-items: center;
  flex: none;
  width: 28px;
  height: 28px;
  padding: 0;
  border: 0;
  border-radius: 7px;
  background: transparent;
  color: var(--text-muted);
  cursor: pointer;
}

.menu-row__icon-btn svg { width: 14px; height: 14px; fill: none; stroke: currentColor; stroke-width: 1.7; stroke-linecap: round; stroke-linejoin: round; }
.menu-row__icon-btn:hover:not(:disabled) { background: var(--border-soft); color: var(--text); }
.menu-row__icon-btn--locked { cursor: not-allowed; opacity: .6; }
.menu-row__icon-btn:disabled { opacity: .25; cursor: default; }

.menu-list__hint { margin: 10px 0 0; color: var(--text-muted); font-size: 10.5px; line-height: 1.5; }

.appearance {
  display: grid;
  grid-template-columns: minmax(0, 1fr) minmax(0, 1fr);
  gap: 30px;
  margin-top: 16px;
  padding-top: 16px;
  border-top: 1px solid var(--border);
}

.appearance__field { min-width: 0; margin: 0; padding: 0; border: 0; }

.appearance__field legend,
.appearance__field-head label {
  padding: 0;
  color: var(--text);
  font-size: 12.5px;
  font-weight: 650;
}

.appearance__field-head { display: flex; align-items: baseline; justify-content: space-between; gap: 10px; }
.appearance__field-head > span { color: var(--text-muted); font-size: 10.5px; }

.appearance__options {
  display: inline-flex;
  max-width: 100%;
  gap: 2px;
  margin-top: 8px;
  padding: 3px;
  border-radius: 10px;
  background: color-mix(in srgb, var(--border-soft) 78%, var(--border));
}

.appearance__options label { position: relative; cursor: pointer; }

.appearance__options span {
  display: grid;
  place-items: center;
  min-height: 27px;
  padding: 0 14px;
  border-radius: 8px;
  color: var(--text-muted);
  font-size: 12px;
  white-space: nowrap;
}

.appearance__options input:checked + span {
  background: var(--surface);
  color: var(--brand);
  font-weight: 650;
  box-shadow: 0 1px 4px rgb(15 34 65 / 12%);
}

.appearance__options input:focus-visible + span { outline: 2px solid var(--brand); outline-offset: 2px; }
.appearance__options input:disabled + span,
.appearance__slider:disabled { opacity: .55; cursor: default; }

.appearance__slider {
  --slider-track: linear-gradient(to right, var(--brand) var(--slider-position), var(--border) var(--slider-position));
  appearance: none;
  display: block;
  width: 100%;
  height: 24px;
  margin: 6px 0 0;
  padding: 0;
  border: 0;
  background: transparent;
  cursor: pointer;
}

.appearance__slider::-webkit-slider-runnable-track { height: 2px; border: 0; border-radius: 1px; background: var(--slider-track); }
.appearance__slider::-moz-range-track { height: 2px; border: 0; border-radius: 1px; background: var(--slider-track); }

.appearance__slider::-webkit-slider-thumb {
  appearance: none;
  width: 11px;
  height: 11px;
  margin-top: -4.5px;
  border: 0;
  border-radius: 50%;
  background: var(--brand);
}

.appearance__slider::-moz-range-thumb { width: 11px; height: 11px; border: 0; border-radius: 50%; background: var(--brand); }
.appearance__slider:focus-visible { outline: none; }
.appearance__slider:focus-visible::-webkit-slider-thumb { box-shadow: 0 0 0 4px var(--brand-soft); }
.appearance__slider:focus-visible::-moz-range-thumb { box-shadow: 0 0 0 4px var(--brand-soft); }

.appearance__ticks {
  display: flex;
  justify-content: space-between;
  padding: 0 1px;
  color: var(--text-muted);
  font-size: 10.5px;
  line-height: 1.25;
}

.appearance__ticks .is-current { color: var(--brand); font-weight: 650; }

.menu-editor__foot {
  display: flex;
  align-items: center;
  gap: 14px;
  margin-top: auto;
  padding: 16px 0 22px;
}

.menu-editor__spacer { flex: 1; }

.menu-editor__save { color: var(--text-regular); background: var(--border-soft); }
.menu-editor__save:hover:not(:disabled) { background: var(--border); }

.menu-editor__reset {
  padding: 3px 0;
  border: 0;
  background: transparent;
  color: var(--text-muted);
  font: inherit;
  font-size: 11.5px;
  font-weight: 550;
}

.menu-editor__reset:hover:not(:disabled) { color: var(--brand); }
.menu-editor__reset:disabled { opacity: .45; cursor: default; }

@media (max-width: 900px) {
  .menu-editor { grid-template-columns: minmax(0, 1fr); }
  .menu-editor__side {
    padding: 24px 20px 18px;
    border-right: 0;
    border-bottom: 1px solid var(--border-soft);
  }
  .menu-editor__title { margin: 22px 0 18px; font-size: 34px; }
  .menu-editor__side-foot { display: none; }
  .menu-editor__mark { top: 30px; left: 64px; font-size: 78px; }
  .menu-editor__main { padding: 22px 20px 0; }
}

@media (max-width: 560px) {
  .menu-editor__side { padding: 20px 16px 16px; }
  .menu-editor__title { font-size: 30px; }
  .menu-editor__main { padding-right: 16px; padding-left: 16px; }
  .menu-list__head { align-items: flex-start; flex-direction: column; gap: 5px; }
  .menu-list__meta { margin: 0; }
  .menu-row { grid-template-columns: 17px 25px minmax(0, 1fr) auto; gap: 5px; }
  .menu-row__hidden { display: none; }
  .appearance { grid-template-columns: minmax(0, 1fr); gap: 14px; }
  .menu-editor__foot { padding-top: 16px; }
}
</style>
