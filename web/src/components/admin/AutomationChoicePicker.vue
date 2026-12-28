<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import AppPlainModal from '@/components/base/AppPlainModal.vue'
import SvgIcon from '@/components/icons/SvgIcon.vue'
import type { AutomationChoiceGroup, AutomationChoiceItem } from '@/types/automation'

const props = withDefaults(defineProps<{
  open: boolean
  kind?: string
  groups?: AutomationChoiceGroup[]
}>(), {
  kind: 'trigger',
  groups: () => []
})
const emit = defineEmits<{ select: [value: string]; close: [] }>()

const activeInfo = ref<AutomationChoiceItem | null>(null)
const isTrigger = computed(() => props.kind === 'trigger')
const title = computed(() => isTrigger.value ? '选择触发条件' : '添加执行动作')
const hint = computed(() => isTrigger.value ? '悬停或触摸触发方式查看说明' : '悬停或触摸动作查看说明')

watch(() => props.open, visible => {
  if (visible) activeInfo.value = null
})

const setInfo = (item: AutomationChoiceItem) => { activeInfo.value = item }
const resetInfo = () => { activeInfo.value = null }
</script>

<template>
  <AppPlainModal
    :open="open"
    :title="title"
    size="md"
    body-flush
    @close="emit('close')"
  >
    <div class="automation-scope">
      <div class="action-picker" :class="{ 'trigger-picker': isTrigger }">
        <div class="action-picker__scroll">
          <template v-for="(group, groupIndex) in groups" :key="group.id || group.name || groupIndex">
            <div class="action-picker__group-title">
              {{ group.name }}<span v-if="!isTrigger" class="action-picker__group-count">{{ (group.items || []).length }}</span>
            </div>
            <div class="action-picker__grid">
              <button
                v-for="item in group.items || []"
                :key="item.value"
                class="action-cell"
                type="button"
                @click="emit('select', item.value)"
                @mouseenter="setInfo(item)"
                @mouseleave="resetInfo"
                @focus="setInfo(item)"
                @blur="resetInfo"
                @touchstart.passive="setInfo(item)"
              >
                <span class="pick-ico action-cell__ico" :class="item.value"><SvgIcon :name="item.icon" size="1em" /></span>
                <span class="action-cell__name">{{ item.label }}</span>
              </button>
            </div>
          </template>
          <div v-if="!isTrigger && !groups.length" class="action-picker__empty">暂无可选动作</div>
        </div>
        <div class="action-picker__info">
          <template v-if="activeInfo">
            <span class="pick-ico action-picker__info-ico" :class="activeInfo.value"><SvgIcon :name="activeInfo.icon" size="1em" /></span>
            <span class="action-picker__info-text"><b>{{ activeInfo.label }}</b>{{ activeInfo.desc }}</span>
          </template>
          <span v-else class="action-picker__info-text action-picker__info-text--hint">{{ hint }}</span>
        </div>
      </div>
    </div>
  </AppPlainModal>
</template>

<style scoped>
.automation-scope {
  --panel: var(--surface);
  --soft: var(--surface-sunken);
  --line: var(--border);
  --ink: var(--text);
  --muted: var(--text-muted);
  --muted2: color-mix(in srgb, var(--text-muted) 72%, transparent);
  --blue: var(--brand);
  --ok: var(--success);
  --warn: var(--warning);
}

.pick-ico {
  display: inline-grid;
  place-items: center;
  flex: 0 0 38px;
  width: 38px;
  height: 38px;
  border-radius: var(--radius-md);
  background: color-mix(in srgb, var(--blue) 16%, var(--panel));
  color: var(--blue);
  font-size: 17px;
}

.pick-ico.trigger,
.pick-ico.interval,
.pick-ico.advanced {
  background: color-mix(in srgb, #6366f1 16%, var(--panel));
  color: #6366f1;
}

.pick-ico.external_event {
  background: color-mix(in srgb, var(--ok) 16%, var(--panel));
  color: var(--ok);
}

.pick-ico.cache_clear {
  background: color-mix(in srgb, var(--ok) 16%, var(--panel));
  color: var(--ok);
}

.pick-ico.strm_scrape {
  background: color-mix(in srgb, #0ea5e9 16%, var(--panel));
  color: #0ea5e9;
}

.pick-ico.delay {
  background: color-mix(in srgb, var(--warn) 16%, var(--panel));
  color: var(--warn);
}

.pick-ico.notify {
  background: color-mix(in srgb, var(--blue) 16%, var(--panel));
  color: var(--blue);
}

.pick-ico.emby_refresh,
.pick-ico.emby_complete_media_info {
  background: color-mix(in srgb, #8b5cf6 18%, var(--panel));
  color: #8b5cf6;
}

/* ---- 动作选择面板：图标矩阵（Launchpad 风），深色模式跟随主题变量 ---- */
/* 超高时不设内部滚动，沿用弹窗统一模式：滚动条在视口右侧（overlay 滚动） */
.action-picker__scroll {
  padding: 0 20px 8px;
}

.action-picker__group-title {
  margin: 12px 4px 7px;
  color: var(--muted);
  font-size: 12px;
  font-weight: 600;
  letter-spacing: 0.04em;
}

.action-picker__group-title:first-child {
  margin-top: 4px;
}

.action-picker__group-count {
  margin-left: 4px;
  color: var(--muted2);
  font-weight: 400;
}

.action-picker__grid {
  display: grid;
  grid-template-columns: repeat(4, 1fr);
  gap: 4px;
}

.action-cell {
  position: relative;
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 6px;
  padding: 10px 4px 9px;
  border: 0;
  border-radius: var(--radius-md);
  background: none;
  cursor: pointer;
  font-family: inherit;
  transition: background 0.15s ease;
}

.action-cell:hover {
  background: var(--surface-hover);
}

.action-cell:focus-visible {
  outline: 2px solid var(--blue);
  outline-offset: -2px;
}

.action-cell__ico.pick-ico {
  flex: none;
  width: 46px;
  height: 46px;
  border-radius: var(--radius-md);
  font-size: 19px;
  box-shadow: var(--shadow-soft);
  transition: transform 0.18s ease;
}

.action-cell:hover .action-cell__ico {
  transform: scale(1.06);
}

.action-cell__name {
  display: -webkit-box;
  -webkit-line-clamp: 2;
  -webkit-box-orient: vertical;
  overflow: hidden;
  min-height: calc(1.35em * 2);
  color: var(--text-regular);
  font-size: 12px;
  line-height: 1.35;
  text-align: center;
}

.action-picker__empty {
  padding: 40px 20px;
  color: var(--muted2);
  font-size: 13px;
  text-align: center;
}

.action-picker__info {
  display: flex;
  align-items: center;
  gap: 9px;
  height: 38px;
  margin: 2px 20px 12px;
  padding: 8px 12px;
  flex-shrink: 0;
  border: 1px solid var(--border-soft);
  border-radius: var(--radius-sm);
  background: var(--soft);
  box-sizing: border-box;
  overflow: hidden;
}

.action-picker__info-ico.pick-ico {
  flex: none;
  width: 22px;
  height: 22px;
  border-radius: var(--radius-xs);
  font-size: 11px;
}

/* 固定单行 + 省略号：hover 切换内容时面板高度不变，避免视觉抖动 */
.action-picker__info-text {
  flex: 1;
  min-width: 0;
  overflow: hidden;
  color: var(--muted);
  font-size: 12.5px;
  line-height: 1.45;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.action-picker__info-text b {
  margin-right: 6px;
  color: var(--ink);
  font-weight: 600;
}

.action-picker__info-text--hint {
  color: var(--muted2);
}

/* 手机小屏：3 列并收紧留白 */
@media (max-width: 480px) {
  .action-picker__scroll {
    padding: 0 12px 6px;
  }

  .action-picker__grid {
    grid-template-columns: repeat(3, 1fr);
    gap: 2px;
  }

  .action-cell {
    padding: 8px 2px 7px;
  }

  .action-cell__ico.pick-ico {
    width: 42px;
    height: 42px;
    border-radius: var(--radius-md);
    font-size: 17px;
  }

  .action-picker__info {
    margin: 2px 12px 10px;
  }
}
</style>
