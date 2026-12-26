<script setup lang="ts">
import { computed } from 'vue'
import AppButton from '@/components/base/AppButton.vue'
import AppModal from '@/components/base/AppModal.vue'
import SvgIcon from '@/components/icons/SvgIcon.vue'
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
  dragGhost: AutomationDragGhost
  saving?: boolean
  canSave?: boolean
  isActiveDropIndex: (index: number) => boolean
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
        <div class="builder-editor-kicker">自动联动</div>
        <h2 class="builder-editor-title">{{ editingRule ? '编辑联动' : '新建联动' }}</h2>
      </header>

      <div class="builder-editor-body">
        <div class="sec-title">
          当
          <span class="hint">满足触发条件时启动</span>
        </div>
        <div v-if="form.trigger_type" class="node choice-node" @click="$emit('open-trigger-picker')">
          <div class="node-main compact">
            <div class="node-ico trigger"><SvgIcon name="clock" size="1em" /></div>
            <div class="node-body">
              <div class="node-title">{{ triggerNodeTitle }}</div>
              <div class="node-sub">{{ triggerNodeSub }}</div>
            </div>
            <span class="node-chev"><SvgIcon name="chevron-right" size="1em" /></span>
          </div>
        </div>
        <div v-else class="node add-node" @click="$emit('open-trigger-picker')">
          <div class="node-main">
            <div class="node-ico trigger"><SvgIcon name="clock" size="1em" /></div>
            <div class="node-body">
              <div class="node-title ph">添加触发条件</div>
              <div class="node-sub">时间 / 间隔 / 第三方通知</div>
            </div>
          </div>
        </div>

        <div class="sec-title after-title action-title-row">
          <div>
            执行动作
            <span class="hint">至少一个，按顺序执行；后续动作可设置条件</span>
          </div>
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

        <div class="flow-list">
          <div v-if="form.actions.length === 0" class="node add-node" @click="$emit('open-action-picker', 0)">
            <div class="node-main">
              <div class="node-ico add"><SvgIcon name="plus" size="1em" /></div>
              <div class="node-body">
                <div class="node-title ph">选择要执行的任务</div>
                <div class="node-sub">整理 / STRM / 延迟 / Emby/JF 扫库</div>
              </div>
            </div>
          </div>

          <div
            v-if="actionSortMode && draggingActionIndex !== null && sortableActionItems.length > 0"
            class="action-drop-zone"
            data-action-drop-index="0"
            :class="{ active: isActiveDropIndex(0) }"
          >
            <span>放到这里</span>
          </div>

          <template v-for="item in visibleSortableActionItems" :key="item.action.id">
            <div
              class="node action-node"
              :class="{ sortable: actionSortMode }"
              :data-action-index="item.index"
              @pointerdown="$emit('action-pointerdown', item.index, $event)"
            >
              <div class="node-main compact" @click="$emit('edit-action', item.index)">
                <div class="node-ico act" :class="item.action.type">
                  <SvgIcon :name="actionIcon(item.action.type)" size="1em" />
                </div>
                <div class="node-body">
                  <div class="node-title">{{ actionNodeTitle(item.action) }}</div>
                  <div class="node-sub">{{ actionNodeSub(item.action) }}</div>
                </div>
                <button class="node-del" type="button" title="移除" draggable="false" @dragstart.stop.prevent @click.stop="$emit('remove-action', item.index)">
                  <SvgIcon name="times" size="1em" />
                </button>
              </div>
            </div>
            <div
              v-if="actionSortMode && draggingActionIndex !== null"
              class="action-drop-zone"
              :data-action-drop-index="item.index + 1"
              :class="{ active: isActiveDropIndex(item.index + 1) }"
            >
              <span>放到这里</span>
            </div>
          </template>

          <div class="node add-node" @click="$emit('open-action-picker', form.actions.length)">
            <div class="node-main">
              <div class="node-ico add"><SvgIcon name="plus" size="1em" /></div>
              <div class="node-body">
                <div class="node-title ph">添加执行动作</div>
                <div class="node-sub">按顺序继续串联后续任务</div>
              </div>
            </div>
          </div>
        </div>
      </div>

      <div class="builder-save-footer">
        <div class="save-combo">
          <input v-model="form.name" class="save-name-input" type="text" placeholder="填写联动名称并保存">
          <AppButton class="save-wide" type="button" variant="primary" :disabled="saving || !canSave" @click="$emit('save')">
            <SvgIcon name="save" size="1em" />
            {{ saving ? '保存中...' : '保存' }}
          </AppButton>
        </div>
      </div>
    </section>
  </SplitDialogFrame>

  <div
    v-if="dragGhost.visible"
    class="action-drag-ghost"
    :style="dragGhostStyle"
  >
    <div class="node-ico act" :class="dragGhost.type">
      <SvgIcon :name="actionIcon(dragGhost.type)" size="1em" />
    </div>
    <div class="node-body">
      <div class="node-title">{{ dragGhost.title }}</div>
      <div class="node-sub">{{ dragGhost.sub }}</div>
    </div>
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
  --shadow: var(--shadow-card);
  color: var(--ink);
}

.node {
  border: 1px solid var(--line);
  border-radius: var(--radius-card);
  background: var(--panel);
  box-shadow: var(--shadow);
}

.builder-editor {
  display: flex;
  flex-direction: column;
  min-width: 0;
  min-height: 0;
  background: var(--panel);
}

.builder-editor-head {
  flex: none;
  padding: 16px 60px 12px 26px;
  border-bottom: 1px solid var(--line);
}

.builder-editor-kicker {
  margin-bottom: 2px;
  color: var(--muted);
  font-size: 10.5px;
  font-weight: 700;
  letter-spacing: 0.12em;
}

.builder-editor-title {
  margin: 0;
  color: var(--ink);
  font-size: 18px;
  line-height: 1.3;
  font-weight: 800;
  letter-spacing: -0.01em;
}

.builder-editor-body {
  flex: 1 1 auto;
  padding: 4px 26px 16px;
}

.sec-title {
  margin: 6px 2px 12px;
  color: var(--ink);
  font-size: 17px;
  font-weight: 800;
}

.sec-title .hint {
  margin-left: 8px;
  color: var(--muted2);
  font-size: 12px;
  font-weight: 400;
}

.after-title {
  margin-top: 20px;
}

.action-title-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
}

.sort-mode-btn {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  height: 30px;
  padding: 0 10px;
  border: 1px solid var(--line);
  border-radius: var(--radius-sm);
  background: color-mix(in srgb, var(--panel) 72%, transparent);
  color: var(--muted);
  cursor: pointer;
  font-size: 12px;
  font-weight: 850;
  transition: all 0.18s ease;
}

.sort-mode-btn:hover,
.sort-mode-btn.active {
  border-color: color-mix(in srgb, var(--blue) 38%, var(--line));
  background: color-mix(in srgb, var(--blue) 12%, var(--panel));
  color: var(--blue);
}

.flow-list {
  display: grid;
  gap: 14px;
}

.action-drop-zone {
  display: grid;
  place-items: center;
  min-height: 18px;
  margin: -8px 0;
  border: 1.5px dashed transparent;
  border-radius: var(--radius-card);
  color: transparent;
  font-size: 12px;
  font-weight: 850;
  opacity: 0.18;
  pointer-events: auto;
  transition: all 0.16s ease;
}

.action-drop-zone.active {
  min-height: 92px;
  margin: 0;
  border-color: color-mix(in srgb, var(--blue) 42%, var(--line));
  background: color-mix(in srgb, var(--blue) 8%, var(--panel));
  color: var(--blue);
  opacity: 1;
  box-shadow: inset 0 0 0 1px rgba(47, 125, 243, 0.08);
}

.node {
  overflow: hidden;
  box-shadow: 0 4px 12px rgba(20, 30, 60, 0.04);
}

.action-node {
  position: relative;
  cursor: pointer;
  transition: opacity 0.16s ease, transform 0.16s ease, border-color 0.16s ease;
}


.action-node.sortable {
  cursor: grab;
}

.action-node.sortable:active {
  cursor: grabbing;
}


.action-drag-ghost {
  position: fixed;
  z-index: 3000;
  display: flex;
  align-items: center;
  gap: 13px;
  min-height: 92px;
  padding: 20px 22px;
  border: 1px solid color-mix(in srgb, var(--blue) 42%, var(--line));
  border-radius: var(--radius-card);
  background: color-mix(in srgb, var(--panel) 82%, transparent);
  box-shadow: 0 22px 46px rgba(31, 42, 61, 0.18);
  pointer-events: none;
  opacity: 0.88;
  backdrop-filter: blur(10px);
}

.node-main {
  display: flex;
  align-items: flex-start;
  gap: 13px;
  padding: 20px 22px;
}

.node-main.compact {
  align-items: center;
  cursor: pointer;
}

.add-node .node-main {
  align-items: center;
}

.node-main.compact:hover .node-title {
  color: var(--blue);
}

.node-ico {
  display: flex;
  align-items: center;
  justify-content: center;
  flex: 0 0 50px;
  width: 50px;
  height: 50px;
  border-radius: var(--radius-md);
  background: color-mix(in srgb, #6366f1 16%, var(--panel));
  color: #6366f1;
  font-size: 18px;
}

.node-ico.act {
  background: color-mix(in srgb, var(--blue) 16%, var(--panel));
  color: var(--blue);
}

.node-ico.cache_clear {
  background: color-mix(in srgb, var(--ok) 16%, var(--panel));
  color: var(--ok);
}

.node-ico.strm_scrape {
  background: color-mix(in srgb, #0ea5e9 16%, var(--panel));
  color: #0ea5e9;
}

.node-ico.delay {
  background: color-mix(in srgb, var(--warn) 16%, var(--panel));
  color: var(--warn);
}

.node-ico.emby_refresh,
.node-ico.emby_complete_media_info {
  background: color-mix(in srgb, #8b5cf6 18%, var(--panel));
  color: #8b5cf6;
}

.node-ico.add {
  background: color-mix(in srgb, var(--ok) 16%, var(--panel));
  color: var(--ok);
}

.node-body {
  flex: 1;
  min-width: 0;
}

.node-title {
  color: var(--ink);
  font-size: 16px;
  font-weight: 800;
  line-height: 1.3;
}

.node-title.ph {
  color: var(--blue);
}

.node-sub {
  margin-top: 5px;
  color: var(--muted);
  font-size: 13px;
  line-height: 1.4;
}

.node-chev {
  color: var(--muted2);
  font-size: 18px;
}

.node-del {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  flex: 0 0 26px;
  width: 26px;
  height: 26px;
  margin-top: 8px;
  border: 0;
  border-radius: 50%;
  background: var(--soft);
  color: var(--muted2);
  cursor: pointer;
}

.node-del:hover {
  background: color-mix(in srgb, var(--bad) 16%, var(--panel));
  color: var(--bad);
}

.node-main.compact .node-del {
  margin-top: 0;
}

.add-node {
  border-style: dashed;
  background: color-mix(in srgb, var(--panel) 55%, transparent);
  box-shadow: none;
  cursor: pointer;
}

.choice-node,
.action-node {
  border-style: dashed;
  background: color-mix(in srgb, var(--panel) 72%, transparent);
}

.builder-save-footer {
  display: flex;
  justify-content: center;
  flex: none;
  margin-top: 0;
  padding: 8px 24px 16px;
}

.save-combo {
  display: flex;
  width: min(560px, 100%);
  min-height: 48px;
  border: 1px solid var(--line);
  border-radius: var(--radius-card);
  overflow: hidden;
  background: var(--panel);
  box-shadow: 0 14px 30px rgba(31, 42, 61, 0.08);
}

.save-name-input {
  min-width: 0;
  flex: 1;
  height: 48px;
  border: 0;
  padding: 0 18px;
  outline: none;
  color: var(--ink);
  font-size: 14px;
  font-weight: 700;
}

.save-name-input::placeholder {
  color: var(--muted2);
  font-weight: 600;
}

.builder-save-footer .save-wide {
  flex: 0 0 118px;
  width: 118px;
  height: 48px;
  border-radius: 0;
  box-shadow: none;
}


@media (max-width: 768px) {
  .automation-builder-frame {
    max-height: none !important;
  }
}
</style>
