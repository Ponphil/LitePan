<script setup lang="ts">
import { computed, ref } from 'vue'
import AppButton from '@/components/base/AppButton.vue'
import AppModal from '@/components/base/AppModal.vue'
import AppSelect from '@/components/base/AppSelect.vue'
import SvgIcon from '@/components/icons/SvgIcon.vue'
import { conditionLabel } from '@/components/admin/automationDefinitions'
import AutomationFlowRail from '@/components/admin/AutomationFlowRail.vue'
import SplitDialogFrame from '@/components/admin/SplitDialogFrame.vue'
import type { AutomationRule } from '@/api/automation'
import type {
  AutomationActionDraft,
  AutomationDragGhost,
  AutomationFlowItem,
  AutomationForm,
  AutomationSortableActionItem
} from '@/types/automation'

const props = withDefaults(defineProps<{
  open: boolean
  editingRule?: AutomationRule | null
  form: AutomationForm
  flowPreviewItems?: AutomationFlowItem[]
  validationOk?: boolean
  hasValidationError?: boolean
  triggerNodeTitle?: string
  triggerNodeSub?: string
  sortableActionItems?: AutomationSortableActionItem[]
  visibleSortableActionItems?: AutomationSortableActionItem[]
  actionSortMode?: boolean
  draggingActionIndex?: number | null
  actionDropIndex?: number | null
  dragGhost: AutomationDragGhost
  saving?: boolean
  canSave?: boolean
  actionIcon: (type: string) => string
  actionNodeTitle: (action: AutomationActionDraft) => string
  actionNodeSub: (action: AutomationActionDraft) => string
}>(), {
  editingRule: null,
  flowPreviewItems: () => [],
  validationOk: false,
  hasValidationError: false,
  triggerNodeTitle: '',
  triggerNodeSub: '',
  sortableActionItems: () => [],
  visibleSortableActionItems: () => [],
  actionSortMode: false,
  draggingActionIndex: null,
  actionDropIndex: null,
  saving: false,
  canSave: false,
})

defineEmits<{
  close: []
  'open-trigger-picker': []
  'open-action-picker': [index: number]
  'edit-action': [index: number]
  'toggle-sort': []
  'action-pointerdown': [index: number, event: PointerEvent]
  'remove-action': [index: number]
  save: []
}>()

const dragGhostStyle = computed(() => ({
  left: `${props.dragGhost.x}px`,
  top: `${props.dragGhost.y}px`,
  width: `${props.dragGhost.width}px`
}))

const nameTouched = ref(false)

const conditionOptions = ['prev_success', 'prev_failed', 'always'].map(value => ({
  value, label: conditionLabel(value, 1)
}))

const dropPlaceholderIndex = computed(() => {
  if (!props.actionSortMode || props.draggingActionIndex === null) return null
  const from = props.draggingActionIndex
  const raw = props.actionDropIndex === null || props.actionDropIndex === undefined
    ? from
    : props.actionDropIndex
  const target = raw > from ? raw - 1 : raw
  return Math.min(props.visibleSortableActionItems.length, Math.max(0, target))
})

const actionTone = (type: string) => {
  if (type === 'organize') return 'indigo'
  if (type === 'strm') return 'sky'
  if (type === 'strm_scrape') return 'teal'
  if (type === 'delay') return 'amber'
  if (type === 'notify') return 'sky'
  if (type === 'emby_refresh' || type === 'emby_complete_media_info') return 'violet'
  if (type === 'cache_clear') return 'green'
  if (type.startsWith('fnos_')) return 'violet'
  return 'blue'
}
</script>

<template>
<AppModal
  :open="open"
  bare
  size="xl"
  @close="$emit('close')"
>
  <SplitDialogFrame
    class="automation-builder-frame"
    width="1080px"
    side-width="260px"
    height="auto"
    max-height="none"
    min-height="520px"
    @close="$emit('close')"
  >
    <template #side>
      <AutomationFlowRail
        :items="flowPreviewItems"
        :validation-ok="validationOk"
        :has-validation-error="hasValidationError"
        :has-trigger="Boolean(form.trigger_type)"
      />
    </template>

    <section class="builder-editor" aria-label="联动编辑">
      <header class="builder-editor-head">
        <div class="builder-editor-topline">
          <p class="builder-editor-kicker">AUTOMATION / {{ editingRule ? 'EDIT PLAYBOOK' : 'NEW PLAYBOOK' }}</p>
          <span class="builder-editor-edition">DRAFT · {{ flowPreviewItems.length }} STEPS</span>
        </div>
        <h1 class="builder-editor-title">按你心愿，<em>编排一套工作流。</em></h1>
        <p class="builder-editor-lead">从触发到执行，把每一步按顺序排好；条件和动作都可以直接改。</p>
      </header>

      <div class="builder-name-row">
        <label class="builder-name">
          <span>联动名称</span>
          <input
            v-model="form.name"
            type="text"
            placeholder="给这条联动起个名字"
            autocomplete="off"
            :aria-invalid="nameTouched && !form.name.trim()"
            @blur="nameTouched = true"
          >
          <small v-if="nameTouched && !form.name.trim()" class="builder-name-error">请填写联动名称</small>
        </label>
        <span class="builder-route">{{ form.trigger_type ? triggerNodeTitle : '未设置触发' }} · {{ form.actions.length }} 个动作</span>
      </div>

      <div class="builder-flow">
        <div class="builder-step builder-step--trigger">
          <div class="builder-step-label">
            <span class="builder-step-no">当</span>
            <span class="builder-step-word">WHEN</span>
          </div>
          <button
            v-if="form.trigger_type"
            type="button"
            class="builder-card builder-card--trigger"
            @click="$emit('open-trigger-picker')"
          >
            <span class="builder-card-glyph" data-tone="blue"><SvgIcon name="clock" size="1em" /></span>
            <span class="builder-card-copy">
              <strong class="builder-trigger-title">{{ triggerNodeTitle }}</strong>
              <span>{{ triggerNodeSub }}</span>
            </span>
            <span class="builder-card-side"><span class="builder-card-change">更换</span></span>
          </button>
          <button
            v-else
            type="button"
            class="builder-card builder-card--add"
            @click="$emit('open-trigger-picker')"
          >
            <span class="builder-add-icon"><SvgIcon name="plus" size="1em" /></span>
            <span class="builder-card-copy">
              <strong>添加触发条件</strong>
              <span>时间 / 间隔 / 第三方通知</span>
            </span>
          </button>
        </div>

        <div class="builder-actions-head">
          <span class="builder-actions-title">然后执行</span>
          <span class="builder-actions-hint">至少一个，按顺序执行；后续动作可设置条件</span>
          <button
            v-if="sortableActionItems.length > 1"
            class="sort-mode-btn"
            type="button"
            :class="{ active: actionSortMode }"
            @click="$emit('toggle-sort')"
          >
            <SvgIcon :name="actionSortMode ? 'check' : 'up-down-left-right'" size="1em" />
            {{ actionSortMode ? '完成排序' : '排序' }}
          </button>
        </div>

        <div class="builder-steps">
          <div v-if="form.actions.length === 0" class="builder-step builder-step--action">
            <div class="builder-step-label">
              <span class="builder-step-no">01</span>
              <span class="builder-step-word">THEN</span>
            </div>
            <button class="builder-card builder-card--add" type="button" @click="$emit('open-action-picker', 0)">
              <span class="builder-add-icon"><SvgIcon name="plus" size="1em" /></span>
              <span class="builder-card-copy">
                <strong>选择要执行的任务</strong>
                <span>整理 / STRM / 延迟 / Emby/JF 扫库</span>
              </span>
            </button>
          </div>

          <template v-for="(item, visibleIndex) in visibleSortableActionItems" :key="item.action.id">
            <div
              v-if="dropPlaceholderIndex === visibleIndex"
              class="builder-step builder-step--action builder-drop-placeholder"
              aria-hidden="true"
            >
              <div class="builder-step-label">
                <span class="builder-step-no">{{ String(visibleIndex + 1).padStart(2, '0') }}</span>
                <span class="builder-step-word">THEN</span>
              </div>
              <div class="builder-drop-box">放到这里</div>
            </div>
            <div
              class="builder-step builder-step--action"
              :class="{ 'is-sortable': actionSortMode }"
              :data-action-index="item.index"
              @pointerdown="$emit('action-pointerdown', item.index, $event)"
            >
              <div class="builder-step-label">
                <span class="builder-step-no">{{ String(item.index + 1).padStart(2, '0') }}</span>
                <span class="builder-step-word">THEN</span>
              </div>
              <div class="builder-card" :data-tone="actionTone(item.action.type)">
                <div
                  class="builder-card-main"
                  role="button"
                  tabindex="0"
                  @click="$emit('edit-action', item.index)"
                  @keydown.enter.prevent="$emit('edit-action', item.index)"
                  @keydown.space.prevent="$emit('edit-action', item.index)"
                >
                  <span class="builder-card-glyph">
                    <SvgIcon :name="actionIcon(item.action.type)" size="1em" />
                  </span>
                  <span class="builder-card-copy">
                    <strong>{{ actionNodeTitle(item.action) }}</strong>
                    <span>{{ actionNodeSub(item.action) }}</span>
                  </span>
                </div>
                <div class="builder-card-side">
                  <span v-if="item.index === 0" class="builder-card-cond">{{ conditionLabel(item.action.condition, 0) }}</span>
                  <AppSelect
                    v-else
                    v-model="item.action.condition"
                    class="builder-condition"
                    :options="conditionOptions"
                    :aria-label="`第 ${item.index + 1} 步执行条件`"
                    @pointerdown.stop
                  />
                  <button
                    class="builder-card-del"
                    type="button"
                    title="移除"
                    aria-label="移除"
                    draggable="false"
                    @dragstart.stop.prevent
                    @click.stop="$emit('remove-action', item.index)"
                  >
                    <SvgIcon name="times" size="1em" />
                  </button>
                </div>
              </div>
            </div>
          </template>

          <div
            v-if="dropPlaceholderIndex === visibleSortableActionItems.length"
            class="builder-step builder-step--action builder-drop-placeholder"
            aria-hidden="true"
          >
            <div class="builder-step-label">
              <span class="builder-step-no">{{ String(visibleSortableActionItems.length + 1).padStart(2, '0') }}</span>
              <span class="builder-step-word">THEN</span>
            </div>
            <div class="builder-drop-box">放到这里</div>
          </div>

          <button
            v-if="form.actions.length > 0"
            class="builder-card builder-card--add builder-add-after"
            type="button"
            @click="$emit('open-action-picker', form.actions.length)"
          >
            <span class="builder-add-icon"><SvgIcon name="plus" size="1em" /></span>
            <span class="builder-card-copy">
              <strong>添加执行动作</strong>
              <span>按顺序继续串联后续任务</span>
            </span>
          </button>
        </div>
      </div>

      <div class="builder-save-footer">
        <AppButton type="button" variant="primary" :disabled="saving || !canSave" @click="$emit('save')">
          <SvgIcon name="save" size="1em" />
          {{ saving ? '保存中...' : '保存' }}
        </AppButton>
      </div>
    </section>
  </SplitDialogFrame>

  <div
    v-if="dragGhost.visible"
    class="action-drag-ghost"
    :style="dragGhostStyle"
  >
    <span class="builder-card-glyph" :data-tone="actionTone(dragGhost.type)">
      <SvgIcon :name="actionIcon(dragGhost.type)" size="1em" />
    </span>
    <span class="builder-card-copy">
      <strong>{{ dragGhost.title }}</strong>
      <span>{{ dragGhost.sub }}</span>
    </span>
  </div>
</AppModal>
</template>

<style scoped>
:global(body.automation-action-dragging) {
  cursor: grabbing;
  user-select: none;
}

.automation-page,
.automation-builder-frame {
  --panel: var(--surface);
  --soft: var(--surface-sunken);
  --line: var(--border);
  --line2: color-mix(in srgb, var(--border) 82%, var(--text-muted));
  --ink: var(--text);
  --muted: var(--text-muted);
  --muted2: color-mix(in srgb, var(--text-muted) 72%, transparent);
  --blue: var(--brand);
  --ok: var(--success);
  --warn: var(--warning);
  --bad: var(--danger);
  color: var(--ink);
}

[data-tone="blue"] { --tone: var(--blue); }
[data-tone="indigo"] { --tone: #6366f1; }
[data-tone="sky"] { --tone: #0ea5e9; }
[data-tone="teal"] { --tone: #14b8a6; }
[data-tone="violet"] { --tone: #8b5cf6; }
[data-tone="amber"] { --tone: var(--warn); }
[data-tone="green"] { --tone: var(--ok); }

.builder-editor {
  display: flex;
  flex-direction: column;
  min-width: 0;
  min-height: 0;
  background: var(--panel);
}

.builder-editor-head {
  flex: none;
  padding: 24px 64px 0 30px;
}

.builder-editor-topline {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 16px;
}

.builder-editor-kicker {
  margin: 0;
  color: var(--blue);
  font: 600 10px/1.4 var(--font-mono, ui-monospace, monospace);
  letter-spacing: .13em;
  text-transform: uppercase;
}

.builder-editor-edition {
  color: var(--muted2);
  font: 600 9px/1.4 var(--font-mono, ui-monospace, monospace);
  letter-spacing: .12em;
}

.builder-editor-title {
  max-width: 640px;
  margin: 10px 0 0;
  color: var(--ink);
  font-size: 35px;
  font-weight: 660;
  letter-spacing: -.06em;
  line-height: 1.22;
}

.builder-editor-title em {
  color: var(--blue);
  font-style: normal;
}

.builder-editor-lead {
  max-width: 610px;
  margin: 8px 0 0;
  color: var(--muted);
  font-size: 12.5px;
  line-height: 1.8;
}

.builder-name-row {
  display: flex;
  align-items: flex-end;
  justify-content: space-between;
  gap: 18px;
  margin: 14px 30px 0;
  padding: 11px 0 10px;
  border-top: 1px solid var(--line);
  border-bottom: 1px solid var(--line);
}

.builder-name {
  display: flex;
  flex: 1;
  align-items: baseline;
  gap: 13px;
  min-width: 0;
}

.builder-name > span:first-child {
  flex: none;
  color: var(--muted2);
  font-size: 10.5px;
  line-height: 1.5;
}

.builder-name input {
  min-width: 0;
  flex: 1;
  padding: 0;
  border: 0;
  outline: none;
  background: transparent;
  color: var(--ink);
  font-size: 20px;
  font-weight: 670;
  letter-spacing: -.035em;
}

.builder-name-error {
  flex: none;
  color: var(--bad);
  font-size: 10.5px;
}

.builder-route {
  flex: none;
  padding-bottom: 4px;
  color: var(--muted2);
  font-size: 10.5px;
  white-space: nowrap;
}

.builder-flow {
  padding: 14px 30px 0;
}

.builder-step {
  display: grid;
  grid-template-columns: 54px minmax(0, 1fr);
  align-items: center;
  gap: 11px;
  min-width: 0;
}

.builder-step-label {
  display: flex;
  flex-direction: column;
  gap: 4px;
  padding-top: 2px;
}

.builder-step-no {
  color: var(--blue);
  font: 600 21px/1 var(--font-mono, ui-monospace, monospace);
  letter-spacing: -.05em;
}

.builder-step-word {
  color: var(--muted2);
  font: 600 8px/1.2 var(--font-mono, ui-monospace, monospace);
  letter-spacing: .12em;
}

.builder-step.is-sortable {
  cursor: grab;
}

.builder-step.is-sortable:active {
  cursor: grabbing;
}

.builder-step.is-sortable .builder-card-main {
  cursor: grab;
}

.builder-step.is-sortable:active .builder-card-main {
  cursor: grabbing;
}

.builder-steps {
  display: grid;
  gap: 8px;
}

.builder-card {
  display: flex;
  align-items: center;
  gap: 12px;
  width: 100%;
  min-width: 0;
  min-height: 60px;
  padding: 8px 11px 8px 14px;
  border: 1px solid var(--line);
  border-radius: 12px;
  background: var(--panel);
  box-shadow: 0 1px 2px rgb(17 35 65 / 4%);
  color: var(--ink);
  font: inherit;
  text-align: left;
  transition: border-color .16s ease, background .16s ease;
}

.builder-card:hover {
  border-color: color-mix(in srgb, var(--blue) 28%, var(--line));
}

.builder-card--trigger {
  border-color: color-mix(in srgb, var(--blue) 16%, var(--line));
  background: color-mix(in srgb, var(--blue) 2.8%, var(--panel));
}

.builder-card--add {
  border-style: dashed;
  border-color: color-mix(in srgb, var(--blue) 30%, var(--line));
  background: color-mix(in srgb, var(--blue) 1.5%, transparent);
  box-shadow: none;
  cursor: pointer;
}

.builder-card--add:hover {
  border-color: color-mix(in srgb, var(--blue) 52%, var(--line));
  background: color-mix(in srgb, var(--blue) 8%, var(--panel));
}

.builder-add-after {
  width: calc(100% - 65px);
  margin-left: 65px;
}

.builder-add-icon {
  display: grid;
  place-items: center;
  flex: none;
  width: 26px;
  height: 26px;
  border-radius: 8px;
  background: color-mix(in srgb, var(--blue) 12%, var(--panel));
  color: var(--blue);
  font-size: 14px;
}

.builder-card-glyph {
  display: grid;
  place-items: center;
  flex: none;
  width: 30px;
  height: 30px;
  border-radius: 8px;
  background: color-mix(in srgb, var(--tone, var(--blue)) 16%, var(--panel));
  color: var(--tone, var(--blue));
  font-size: 15px;
}

.builder-card-main {
  display: flex;
  align-items: center;
  flex: 1 1 auto;
  gap: 11px;
  min-width: 0;
  padding: 0;
  border: 0;
  background: transparent;
  color: inherit;
  cursor: pointer;
  text-align: left;
}

.builder-card-main:hover .builder-card-copy strong,
.builder-card--trigger:hover .builder-card-copy strong {
  color: var(--blue);
}

.builder-card-copy {
  display: flex;
  flex-direction: column;
  gap: 3px;
  min-width: 0;
  padding-top: 1px;
}

.builder-card-copy strong {
  color: var(--ink);
  font-size: 15.5px;
  font-weight: 660;
  letter-spacing: -.015em;
  line-height: 1.35;
}

.builder-card-copy > span {
  color: var(--muted);
  font-size: 11px;
  line-height: 1.5;
}

.builder-card--trigger .builder-card-copy strong {
  font-size: 20px;
  letter-spacing: -.035em;
  line-height: 1.2;
}

.builder-card-side {
  display: flex;
  align-items: center;
  flex: none;
  gap: 9px;
  white-space: nowrap;
}

.builder-card-cond {
  color: var(--muted2);
  font-size: 10.5px;
}

.builder-condition {
  width: 136px;
}

.builder-condition :deep(.select__trigger) {
  padding: 5px 8px;
  font-size: 12px;
  color: var(--muted);
}

.builder-card-change {
  padding: 2px 0;
  border: 0;
  background: transparent;
  color: var(--muted2);
  font-size: 10.5px;
}

.builder-card-change:hover {
  color: var(--blue);
}

.builder-card-del {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  flex: 0 0 26px;
  width: 26px;
  height: 26px;
  padding: 0;
  border: 0;
  border-radius: 50%;
  background: transparent;
  color: var(--muted2);
  font-size: 14px;
  cursor: pointer;
}

.builder-card-del:hover {
  background: color-mix(in srgb, var(--bad) 12%, var(--panel));
  color: var(--bad);
}

.builder-actions-head {
  display: flex;
  align-items: baseline;
  flex-wrap: wrap;
  gap: 8px;
  min-height: 28px;
  margin: 16px 0 8px;
}

.builder-actions-title {
  color: var(--ink);
  font-size: 13.5px;
  font-weight: 680;
}

.builder-actions-hint {
  color: var(--muted2);
  font-size: 10.5px;
  line-height: 1.5;
}

.sort-mode-btn {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  margin-left: auto;
  height: 26px;
  padding: 0 8px;
  border: 1px solid var(--line);
  border-radius: 7px;
  background: transparent;
  color: var(--muted);
  cursor: pointer;
  font-size: 10.5px;
  transition: all .16s ease;
}

.sort-mode-btn:hover,
.sort-mode-btn.active {
  border-color: color-mix(in srgb, var(--blue) 38%, var(--line));
  background: color-mix(in srgb, var(--blue) 9%, var(--panel));
  color: var(--blue);
}

.builder-drop-box {
  display: grid;
  place-items: center;
  width: 100%;
  min-height: 60px;
  border: 1.5px dashed color-mix(in srgb, var(--blue) 42%, var(--line));
  border-radius: 12px;
  background: color-mix(in srgb, var(--blue) 8%, var(--panel));
  color: var(--blue);
  font-size: 11.5px;
  font-weight: 650;
  pointer-events: none;
}

.builder-save-footer {
  display: flex;
  align-items: center;
  justify-content: flex-end;
  gap: 16px;
  flex: none;
  margin-top: auto;
  padding: 12px 30px 20px;
}

.action-drag-ghost {
  position: fixed;
  z-index: 3000;
  display: flex;
  align-items: center;
  gap: 11px;
  min-height: 60px;
  padding: 8px 14px;
  border: 1px solid color-mix(in srgb, var(--blue) 42%, var(--line));
  border-radius: 12px;
  background: color-mix(in srgb, var(--panel) 82%, transparent);
  box-shadow: 0 22px 46px rgb(31 42 61 / 18%);
  pointer-events: none;
  opacity: .88;
  backdrop-filter: blur(10px);
}

.action-drag-ghost .builder-card-copy {
  max-width: 100%;
}

@media (max-width: 768px) {
  .automation-builder-frame {
    max-height: none !important;
  }

  .builder-editor-head {
    padding: 20px 58px 0 20px;
  }

  .builder-editor-title {
    font-size: 30px;
  }

  .builder-name-row {
    margin: 12px 20px 0;
  }

  .builder-flow {
    padding: 12px 20px 0;
  }

  .builder-save-footer {
    padding: 14px 20px 18px;
  }

  .builder-step {
    grid-template-columns: 44px minmax(0, 1fr);
    gap: 8px;
  }

  .builder-step--action .builder-card {
    flex-wrap: wrap;
    row-gap: 6px;
  }

  .builder-card-main {
    flex-basis: 160px;
  }

  .builder-card-side {
    margin-left: auto;
  }

  .builder-add-after {
    width: calc(100% - 52px);
    margin-left: 52px;
  }

}
</style>
