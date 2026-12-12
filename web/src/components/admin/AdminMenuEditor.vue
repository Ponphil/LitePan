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
  normalizeAdminMenuOverrides,
  type AdminMenuAppearance,
  type AdminMenuOverrides,
  type ResolvedAdminPage,
} from "@/config/adminMenu";

const sizes = [
  { value: "small", label: "小" },
  { value: "standard", label: "标准" },
  { value: "large", label: "大" },
] as const;

const props = defineProps<{
  pages: ResolvedAdminPage[];
  activeKey: string;
  appearance: AdminMenuAppearance;
}>();
const emit = defineEmits<{ close: []; saved: [AdminMenuOverrides] }>();

interface DraftPage {
  key: string;
  label: string;
  hidden: boolean;
  lockVisible: boolean;
  icon: string;
}

const draft = ref<DraftPage[]>(
  [...props.pages]
    .sort((a, b) => a.order - b.order || a.defaultOrder - b.defaultOrder)
    .map((page) => ({
      key: page.key,
      label: page.label,
      hidden: page.hidden,
      lockVisible: Boolean(page.lockVisible),
      icon: page.icon,
    })),
);
const draftAppearance = ref({ ...props.appearance });
const sizePosition = computed({
  get: () => sizes.findIndex(({ value }) => value === draftAppearance.value.size),
  set: (index: number) => { draftAppearance.value.size = sizes[index].value; },
});
const saving = ref(false);
const resetting = ref(false);
const errors = ref<Record<string, string>>({});

const visibleDraft = computed(() => draft.value.filter((page) => !page.hidden));
const previewActiveKey = computed(() =>
  visibleDraft.value.find((page) => page.key === props.activeKey)?.key ?? visibleDraft.value[0]?.key,
);
const visibleCount = computed(() => visibleDraft.value.length);
const hiddenCount = computed(() => draft.value.length - visibleCount.value);
const canSave = computed(
  () =>
    !saving.value &&
    !resetting.value &&
    draft.value.every((page) => page.label.trim().length > 0) &&
    Object.keys(errors.value).length === 0,
);

function validate() {
  const next: Record<string, string> = {};
  for (const page of draft.value) {
    const label = page.label.trim();
    if (!label) next[page.key] = "名称不能为空";
    else if (label.length > 6) next[page.key] = "不能超过 6 个字";
  }
  errors.value = next;
  return Object.keys(next).length === 0;
}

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

function buildConfig(): AdminMenuOverrides {
  const pages = draft.value.map((page, index) => {
    const source = props.pages.find((item) => item.key === page.key);
    return {
      ...(source as ResolvedAdminPage),
      label: page.label.trim(),
      hidden: page.lockVisible ? false : page.hidden,
      order: index,
    } as ResolvedAdminPage;
  });
  return buildAdminMenuOverrides(pages, draftAppearance.value);
}

async function save() {
  if (!validate() || !canSave.value) return;
  saving.value = true;
  try {
    const saved = await saveAdminMenuConfig(buildConfig());
    emit("saved", normalizeAdminMenuOverrides(saved));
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
    emit("saved", normalizeAdminMenuOverrides(saved));
  } catch (error) {
    toast.error(getApiErrorMessage(error, "恢复默认菜单失败"));
  } finally {
    resetting.value = false;
  }
}
</script>

<template>
  <AppModal :open="true" title="菜单编辑" size="lg" @close="emit('close')">
    <div class="menu-editor">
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
          <label for="admin-menu-size">sidebar缩放</label>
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

      <div class="menu-editor__layout">
        <aside class="preview" aria-label="侧栏预览">
          <div
            class="preview__app"
            :class="{ 'preview__app--cut': draftAppearance.selection === 'cut-owl' }"
            :data-preview-size="draftAppearance.size"
          >
            <div class="preview__brand">
              <img src="/static/img/logo.png" alt="LitePan" />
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
                  aria-hidden="true"
                >
                  <i>›</i><i>›</i><i>›</i>
                </span>
              </div>
            </div>
          </div>
        </aside>

        <section class="panel">
          <div class="panel__head">
            <h4>导航菜单</h4>
            <span class="panel__count">{{ visibleCount }} 项显示 · {{ hiddenCount }} 项隐藏</span>
            <span class="panel__hint">名称最多 6 个字</span>
          </div>

          <div class="panel__list">
            <div
              v-for="(page, index) in draft"
              :key="page.key"
              class="menu-row"
              :class="{ 'menu-row--hidden': page.hidden }"
            >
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
                  @input="validate"
                  @blur="validate"
                />
                <span v-if="errors[page.key]" class="menu-row__error">{{ errors[page.key] }}</span>
              </div>

              <div class="menu-row__controls">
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
                  class="menu-row__icon-btn"
                  :class="{ 'menu-row__icon-btn--off': page.hidden }"
                  :title="page.hidden ? '显示' : '隐藏'"
                  :aria-label="page.hidden ? '显示' : '隐藏'"
                  @click="toggleHidden(index)"
                >
                  <svg v-if="page.hidden" viewBox="0 0 24 24" aria-hidden="true">
                    <path d="M2 12s3.5-6 10-6c2.4 0 4.4.9 6 2.1M22 12s-3.5 6-10 6c-2.4 0-4.4-.9-6-2.1" />
                    <path d="m4 4 16 16" />
                  </svg>
                  <svg v-else viewBox="0 0 24 24" aria-hidden="true">
                    <path d="M2 12s3.5-6 10-6 10 6 10 6-3.5 6-10 6S2 12 2 12Z" />
                    <circle cx="12" cy="12" r="2.5" />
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
                  <SvgIcon name="chevron-up" :size="12" />
                </button>
                <button
                  type="button"
                  class="menu-row__icon-btn"
                  title="下移"
                  aria-label="下移"
                  :disabled="index === draft.length - 1"
                  @click="move(index, 1)"
                >
                  <SvgIcon name="chevron-down" :size="12" />
                </button>
              </div>
            </div>
          </div>
        </section>
      </div>
    </div>

    <template #footer>
      <AppButton variant="secondary" :disabled="saving || resetting" @click="resetDefault">
        {{ resetting ? "恢复中…" : "恢复默认" }}
      </AppButton>
      <span class="menu-editor__spacer" />
      <AppButton variant="primary" :disabled="!canSave" @click="save">
        {{ saving ? "保存中…" : "保存" }}
      </AppButton>
    </template>
  </AppModal>
</template>

<style scoped>
.menu-editor {
  display: flex;
  flex-direction: column;
  gap: 12px;
}

.appearance {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 20px;
  align-items: start;
  padding: 9px 12px 10px;
  border: 1px solid var(--border);
  border-radius: var(--radius-md);
}

.appearance__field {
  min-width: 0;
  margin: 0;
  padding: 0;
  border: 0;
}

.appearance__field legend,
.appearance__field > label {
  padding: 0;
  color: var(--text);
  font-size: 13px;
  font-weight: 650;
}

.appearance__options {
  display: inline-flex;
  max-width: 100%;
  gap: 2px;
  margin-top: 5px;
  padding: 2px;
  border-radius: var(--radius-sm);
  background: var(--surface-sunken);
}

.appearance__options label {
  position: relative;
  cursor: pointer;
}

.appearance__options span {
  display: grid;
  place-items: center;
  min-height: 27px;
  padding: 0 10px;
  border-radius: var(--radius-sm);
  color: var(--text-muted);
  font-size: 12px;
  white-space: nowrap;
}

.appearance__options input:checked + span {
  background: var(--surface);
  color: var(--brand);
  font-weight: 650;
  box-shadow: 0 1px 3px rgb(0 0 0 / 10%);
}

.appearance__options input:focus-visible + span {
  outline: 2px solid var(--brand);
  outline-offset: 2px;
}

.appearance__options input:disabled + span,
.appearance__slider:disabled {
  opacity: 0.55;
  cursor: default;
}

.appearance__slider {
  --slider-track: linear-gradient(
    to right,
    var(--brand) var(--slider-position),
    var(--border) var(--slider-position)
  );
  appearance: none;
  display: block;
  width: 100%;
  height: 22px;
  margin: 1px 0 0;
  padding: 0;
  border: 0;
  background: transparent;
  cursor: pointer;
}

.appearance__slider::-webkit-slider-runnable-track {
  height: 2px;
  border: 0;
  border-radius: 1px;
  background: var(--slider-track);
}

.appearance__slider::-moz-range-track {
  height: 2px;
  border: 0;
  border-radius: 1px;
  background: var(--slider-track);
}

.appearance__slider::-webkit-slider-thumb {
  appearance: none;
  width: 10px;
  height: 10px;
  margin-top: -4px;
  border: 0;
  border-radius: 50%;
  background: var(--brand);
}

.appearance__slider::-moz-range-thumb {
  width: 10px;
  height: 10px;
  border: 0;
  border-radius: 50%;
  background: var(--brand);
}

.appearance__slider:focus-visible {
  outline: none;
}

.appearance__slider:focus-visible::-webkit-slider-thumb {
  box-shadow: 0 0 0 3px var(--brand-soft);
}

.appearance__slider:focus-visible::-moz-range-thumb {
  box-shadow: 0 0 0 3px var(--brand-soft);
}

.appearance__ticks {
  display: flex;
  justify-content: space-between;
  padding: 0 1px;
  color: var(--text-muted);
  font-size: 11px;
  line-height: 1.25;
}

.appearance__ticks .is-current {
  color: var(--brand);
  font-weight: 650;
}

.menu-editor__layout {
  display: grid;
  grid-template-columns: 190px minmax(0, 1fr);
  gap: 12px;
}

.preview {
  position: relative;
  min-width: 0;
}

.preview__app {
  --preview-row-height: 29px;
  --preview-font-size: 13px;
  --admin-menu-icon-size: 15px;
  position: absolute;
  inset: 0;
  padding: 10px;
  overflow: hidden;
  border-radius: var(--radius-md);
  background: var(--admin-sidebar-bg);
  color: #fff;
}

.preview__app[data-preview-size="small"] {
  --preview-row-height: 26px;
  --preview-font-size: 12px;
  --admin-menu-icon-size: 13px;
}

.preview__app[data-preview-size="large"] {
  --preview-row-height: 33px;
  --preview-font-size: 14px;
  --admin-menu-icon-size: 17px;
}

.preview__brand {
  display: flex;
  align-items: center;
  height: 34px;
  margin-bottom: 6px;
  padding-inline: 9px;
}

.preview__brand img {
  display: block;
  width: 60px;
}

.preview__nav {
  display: flex;
  flex-direction: column;
  gap: 3px;
}

.preview__item {
  position: relative;
  display: flex;
  align-items: center;
  gap: 7px;
  height: var(--preview-row-height);
  padding: 0 9px;
  border-radius: 7px;
  color: rgba(255, 255, 255, 0.82);
  font-size: var(--preview-font-size);
  white-space: nowrap;
  overflow: hidden;
}

.preview__label {
  overflow: hidden;
  text-overflow: ellipsis;
}

.preview__item .preview__arrows {
  right: 8px;
  font-size: 16px;
  letter-spacing: -2px;
}

.preview__item--active {
  background: var(--admin-nav-active-bg);
  color: var(--admin-nav-active-color);
  font-weight: 600;
  box-shadow: 0 2px 6px rgba(18, 42, 99, 0.18);
}

.preview__app--cut .preview__nav {
  margin-inline-end: -10px;
}

.preview__app--cut .preview__item--active {
  border-radius: 7px 0 0 7px;
  padding-inline-end: 46px;
}

.panel {
  min-width: 0;
  border: 1px solid var(--border);
  border-radius: var(--radius-md);
  overflow: hidden;
  background: var(--surface);
}

.panel__head {
  display: flex;
  align-items: center;
  gap: 10px;
  min-height: 36px;
  padding: 6px 12px;
  border-bottom: 1px solid var(--border-soft);
  background: var(--surface-sunken);
}

.panel__head h4 {
  margin: 0;
  font-size: 13px;
  font-weight: 650;
  color: var(--text);
}

.panel__count,
.panel__hint {
  color: var(--text-muted);
  font-size: 11px;
}

.panel__hint {
  margin-inline-start: auto;
}

.panel__list {
  display: flex;
  flex-direction: column;
}

.menu-row {
  display: grid;
  grid-template-columns: 26px minmax(0, 1fr) auto;
  align-items: center;
  gap: 8px;
  min-height: 38px;
  padding: 3px 10px;
  border-bottom: 1px solid var(--border-soft);
  transition: background 0.15s ease;
}

.menu-row:last-child {
  border-bottom: 0;
}

.menu-row:hover {
  background: color-mix(in srgb, var(--brand) 3%, var(--surface));
}

.menu-row--hidden {
  background: var(--surface-sunken);
}

.menu-row__icon {
  width: 26px;
  height: 26px;
  display: grid;
  place-items: center;
  border-radius: var(--radius-sm);
  color: var(--text-muted);
  background: var(--surface-sunken);
  font-size: 12px;
}

.menu-row--hidden .menu-row__icon {
  opacity: 0.55;
}

.menu-row__field {
  min-width: 0;
}

.menu-row__input {
  width: 100%;
  height: 30px;
  box-sizing: border-box;
  padding: 0 7px;
  border: 1px solid transparent;
  border-radius: var(--radius-sm);
  background: transparent;
  color: var(--text);
  font: inherit;
  font-size: 12.5px;
}

.menu-row__input:hover {
  border-color: var(--border-soft);
}

.menu-row__input:focus {
  outline: none;
  border-color: var(--brand);
  background: var(--surface);
  box-shadow: 0 0 0 2px var(--brand-soft);
}

.menu-row__input[aria-invalid="true"] {
  border-color: var(--danger);
}

.menu-row__error {
  display: block;
  padding: 1px 7px 0;
  color: var(--danger);
  font-size: 9px;
}

.menu-row__hidden {
  flex: none;
  padding: 1px 6px;
  border-radius: var(--radius-pill);
  background: var(--border-soft);
  color: var(--text-muted);
  font-size: 9px;
  white-space: nowrap;
}

.menu-row__controls {
  display: flex;
  align-items: center;
  gap: 2px;
}

.menu-row__icon-btn {
  width: 26px;
  height: 26px;
  display: grid;
  place-items: center;
  border: 0;
  border-radius: var(--radius-sm);
  background: transparent;
  color: var(--text-muted);
  cursor: pointer;
}

.menu-row__icon-btn svg {
  width: 14px;
  height: 14px;
  fill: none;
  stroke: currentColor;
  stroke-width: 1.7;
  stroke-linecap: round;
  stroke-linejoin: round;
}

.menu-row__icon-btn:hover:not(:disabled) {
  background: var(--border-soft);
  color: var(--text);
}

.menu-row__icon-btn--off {
  color: var(--text-muted);
}

.menu-row__icon-btn--locked {
  cursor: not-allowed;
  opacity: 0.6;
}

.menu-row__icon-btn:disabled {
  opacity: 0.25;
  cursor: default;
}


.menu-editor__spacer {
  flex: 1;
}

.sr-only {
  position: absolute;
  width: 1px;
  height: 1px;
  padding: 0;
  margin: -1px;
  overflow: hidden;
  clip: rect(0, 0, 0, 0);
  white-space: nowrap;
  border: 0;
}

@media (max-width: 640px) {
  .appearance {
    gap: 10px;
  }

  .menu-editor__layout {
    grid-template-columns: minmax(0, 1fr);
    gap: 10px;
  }

  .preview {
    min-height: 50px;
  }

  .preview__app {
    display: flex;
    flex-direction: column;
    justify-content: center;
  }

  .preview__brand,
  .preview__item:not(.preview__item--active) {
    display: none;
  }

  .menu-row {
    min-height: 39px;
    padding-inline: 8px;
  }

  .panel__hint {
    display: none;
  }
}

@media (max-width: 370px) {
  .appearance {
    grid-template-columns: minmax(0, 1fr);
  }
}
</style>
