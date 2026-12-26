<template>
  <Teleport to="body">
    <div v-if="visible" class="twp-overlay">
      <div class="twp-modal" @click.stop>
        <div class="twp-body">
          <div class="twp-all-day-row" v-if="!dailyOnly">
            <div v-if="allowManual" class="twp-mode-seg">
              <button
                type="button"
                class="twp-mode-btn"
                :class="{ active: isAllDay && mode !== 'manual' }"
                :disabled="isManualLocked"
                @click="setAllDay"
              >全天</button>
              <button type="button" class="twp-mode-btn" :class="{ active: mode === 'manual' }" @click="setModeManual">不再执行</button>
            </div>
            <button
              v-else
              type="button"
              class="twp-all-day-btn"
              :class="{ active: isAllDay }"
              @click="setAllDay"
            >全天</button>
          </div>

          <div v-if="mode === 'manual'" class="twp-manual-hint">
            <div class="twp-manual-title">不再自动执行</div>
            <div class="twp-manual-desc">该任务不参与定时调度，仅在手动点击执行或被自动联动调用时运行。</div>
            <div v-if="isManualLocked" class="twp-manual-lock">{{ manualLockedReasonText }}</div>
          </div>

          <div class="twp-wheels-section" v-show="mode !== 'manual'">
            <div class="twp-labels-row">
              <template v-if="mode === 'daily'">
                <span class="twp-label twp-label-single">每天执行时间</span>
              </template>
              <template v-else>
                <span class="twp-label">开始</span>
                <span class="twp-label">结束</span>
              </template>
            </div>
            <div class="twp-wheels-row" :class="{ 'twp-daily': mode === 'daily' }">
              <div
                v-for="wheel in wheelColumns"
                :key="wheel.key"
                v-show="mode !== 'daily' || wheel.key === 'startHour' || wheel.key === 'startMin'"
                :ref="(el) => setWheelEl(wheel.key, el)"
                class="twp-wheel"
                @scroll.passive="onWheelScroll(wheel.key, $event)"
                @click="onWheelClick(wheel.key, $event)"
              >
                <div
                  v-for="i in wheel.count * LOOP_COPIES"
                  :key="i"
                  class="twp-item"
                  :class="{ 'twp-sel': isCenter(wheel.key, (i - 1) % wheel.count) }"
                  :data-index="i - 1"
                >{{ valueLabel((i - 1) % wheel.count) }}</div>
              </div>
              <div class="twp-lines" aria-hidden="true">
                <div class="twp-line twp-line-top"></div>
                <div class="twp-line twp-line-bot"></div>
              </div>
              <div class="twp-fade" aria-hidden="true"></div>
            </div>
          </div>
        </div>

        <div class="twp-footer">
          <button type="button" class="twp-btn twp-btn-cancel" @click="$emit('cancel')">取消</button>
          <button type="button" class="twp-btn twp-btn-confirm" @click="confirm">确定</button>
        </div>
      </div>
    </div>
  </Teleport>
</template>

<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, ref, watch } from 'vue'
import type { Ref } from 'vue'
import type { TimeWindowWheelPayload } from '@/composables/useTimeWindowSchedule'

type WheelKey = 'startHour' | 'startMin' | 'endHour' | 'endMin'
type WheelMode = 'allday' | 'window' | 'daily' | 'manual'

const props = withDefaults(defineProps<{
  visible?: boolean
  startTime?: string
  endTime?: string
  allDay?: boolean
  allowManual?: boolean
  dailyOnly?: boolean
  mode?: string
  manualLocked?: boolean
  manualLockedReason?: string
}>(), {
  visible: false,
  startTime: '00:00',
  endTime: '00:00',
  allDay: false,
  allowManual: false,
  dailyOnly: false,
  mode: '',
  manualLocked: false,
  manualLockedReason: '',
})

const emit = defineEmits<{
  confirm: [payload: TimeWindowWheelPayload]
  cancel: []
}>()

const ITEM_H = 44
const LOOP_COPIES = 3
const WHEEL_COUNTS: Record<WheelKey, number> = {
  startHour: 24,
  startMin: 60,
  endHour: 24,
  endMin: 60,
}
const wheelColumns = (Object.keys(WHEEL_COUNTS) as WheelKey[]).map(key => ({ key, count: WHEEL_COUNTS[key] }))

const startH = ref(0)
const startM = ref(0)
const endH = ref(0)
const endM = ref(0)
const isAllDay = ref(false)
const mode = ref<WheelMode>('window')

const wheelValues: Record<WheelKey, Ref<number>> = {
  startHour: startH,
  startMin: startM,
  endHour: endH,
  endMin: endM,
}
const wheelEls: Partial<Record<WheelKey, HTMLDivElement>> = {}
const scrollSettleTimers: Partial<Record<WheelKey, number>> = {}

const isManualLocked = computed(() => props.allowManual && props.manualLocked && mode.value === 'manual')
const manualLockedReasonText = computed(() => (
  props.manualLockedReason || '当前任务处于不再自动执行状态，不能直接改回全天或时间段；如需恢复定时，请先解除相关自动联动后再调整。'
))

function parse(t: string) {
  try {
    const [h, m] = String(t || '00:00').split(':').map(Number)
    return { h: Math.max(0, Math.min(23, h || 0)), m: Math.max(0, Math.min(59, m || 0)) }
  } catch { return { h: 0, m: 0 } }
}

function checkAllDay() {
  isAllDay.value = (startH.value === 0 && startM.value === 0 && endH.value === 23 && endM.value === 59)
}

function isCenter(key: WheelKey, value: number) {
  return wheelValues[key].value === value
}

function valueLabel(value: number) {
  return String(value).padStart(2, '0')
}

function setWheelValue(key: WheelKey, value: number) {
  wheelValues[key].value = value
  checkAllDay()
}

function setWheelEl(key: WheelKey, el: unknown) {
  if (el instanceof HTMLDivElement) wheelEls[key] = el
  else delete wheelEls[key]
}

function syncAllWheels() {
  for (const wheel of wheelColumns) {
    const el = wheelEls[wheel.key]
    if (!el) continue
    el.scrollTop = (wheel.count + wheelValues[wheel.key].value) * ITEM_H
  }
}

function clearScrollSettleTimers() {
  for (const key of Object.keys(scrollSettleTimers) as WheelKey[]) {
    window.clearTimeout(scrollSettleTimers[key])
    delete scrollSettleTimers[key]
  }
}

function scheduleWheelSync() {
  void nextTick(syncAllWheels)
}

function normalizeWheelScroll(key: WheelKey) {
  const el = wheelEls[key]
  if (!el) return
  const count = WHEEL_COUNTS[key]
  const index = Math.round(el.scrollTop / ITEM_H)
  if (index < count) el.scrollTop = (index + count) * ITEM_H
  else if (index >= count * (LOOP_COPIES - 1)) el.scrollTop = (index - count) * ITEM_H
}

function onWheelScroll(key: WheelKey, event: Event) {
  const el = event.currentTarget as HTMLDivElement
  const count = WHEEL_COUNTS[key]
  const index = Math.round(el.scrollTop / ITEM_H)
  setWheelValue(key, ((index % count) + count) % count)

  const pending = scrollSettleTimers[key]
  if (pending) window.clearTimeout(pending)
  scrollSettleTimers[key] = window.setTimeout(() => {
    delete scrollSettleTimers[key]
    normalizeWheelScroll(key)
  }, 120)
}

function onWheelClick(key: WheelKey, event: Event) {
  const target = event.target instanceof Element ? event.target.closest<HTMLElement>('.twp-item') : null
  if (!target) return
  const el = wheelEls[key]
  const index = Number(target.dataset.index)
  if (!el || !Number.isFinite(index)) return
  if (Math.round(el.scrollTop / ITEM_H) === index) return
  el.scrollTo({ top: index * ITEM_H, behavior: 'smooth' })
}

function onKeydown(event: KeyboardEvent) {
  if (event.key === 'Escape') {
    event.preventDefault?.()
    event.stopPropagation?.()
    event.stopImmediatePropagation?.()
    emit('cancel')
  }
}

onBeforeUnmount(() => {
  clearScrollSettleTimers()
  window.removeEventListener('keydown', onKeydown, true)
})

watch(() => props.visible, (v) => {
  if (v) {
    clearScrollSettleTimers()
    window.addEventListener('keydown', onKeydown, true)
    if (props.dailyOnly) {
      const s = parse(props.startTime)
      startH.value = s.h; startM.value = s.m
      endH.value = 23; endM.value = 59
      isAllDay.value = false
      mode.value = 'daily'
    } else if (props.allDay) {
      startH.value = 0; startM.value = 0
      endH.value = 23; endM.value = 59
      isAllDay.value = true
      mode.value = 'allday'
    } else {
      const s = parse(props.startTime)
      const e = parse(props.endTime)
      startH.value = s.h; startM.value = s.m
      endH.value = e.h; endM.value = e.m
      checkAllDay()
      mode.value = 'window'
    }
    if (props.allowManual && props.mode === 'manual') {
      mode.value = 'manual'
    }
    scheduleWheelSync()
  } else {
    clearScrollSettleTimers()
    window.removeEventListener('keydown', onKeydown, true)
  }
}, { immediate: true })

function setAllDay() {
  if (isManualLocked.value) return
  if (mode.value === 'manual') mode.value = 'allday'
  isAllDay.value = true
  startH.value = 0; startM.value = 0
  endH.value = 23; endM.value = 59
  scheduleWheelSync()
}

function setModeManual() {
  mode.value = 'manual'
}

function confirm() {
  const fmt = (h: number, m: number) => `${String(h).padStart(2, '0')}:${String(m).padStart(2, '0')}`
  if (props.allowManual && mode.value === 'manual') {
    emit('confirm', { mode: 'manual', allDay: false, startTime: fmt(startH.value, startM.value), endTime: fmt(endH.value, endM.value) })
    return
  }
  if (props.dailyOnly) {
    const t = fmt(startH.value, startM.value)
    emit('confirm', { mode: 'daily', allDay: false, startTime: t, endTime: t })
    return
  }
  const allDay = startH.value === 0 && startM.value === 0 && endH.value === 23 && endM.value === 59
  emit('confirm', { mode: allDay ? 'allday' : 'window', allDay, startTime: fmt(startH.value, startM.value), endTime: fmt(endH.value, endM.value) })
}
</script>

<style scoped>
.twp-overlay {
  position: fixed;
  inset: 0;
  background: rgba(0, 0, 0, 0.45);
  display: flex;
  align-items: center;
  justify-content: center;
  z-index: 200000;
  backdrop-filter: blur(4px);
}

.twp-modal {
  background: var(--surface);
  color: var(--text);
  border-radius: var(--radius-xl);
  box-shadow: 0 20px 60px rgba(0, 0, 0, 0.2);
  width: 420px;
  overflow: hidden;
  animation: twpIn 0.25s ease-out;
  font-family: inherit;
}

@keyframes twpIn {
  from { opacity: 0; transform: scale(0.92) translateY(20px); }
  to { opacity: 1; transform: scale(1) translateY(0); }
}

.twp-body {
  padding: 20px 20px 8px;
}

.twp-all-day-row {
  display: flex;
  justify-content: center;
  margin-bottom: 14px;
}

.twp-all-day-btn {
  padding: 7px 24px;
  border: 1.5px solid var(--border);
  border-radius: 20px;
  background: var(--surface);
  color: var(--text-muted);
  font-size: 14px;
  font-weight: 600;
  font-family: inherit;
  cursor: pointer;
  transition: all 0.2s;
}

.twp-all-day-btn:hover {
  border-color: #3b82f6;
  color: #3b82f6;
}

.twp-all-day-btn.active {
  background: #3b82f6;
  border-color: #3b82f6;
  color: #fff;
}

.twp-mode-seg {
  display: inline-flex;
  background: var(--surface-sunken);
  border: 1.5px solid var(--border);
  border-radius: 22px;
  padding: 3px;
}

.twp-mode-btn {
  padding: 6px 18px;
  border: 0;
  background: transparent;
  border-radius: var(--radius-xl);
  color: var(--text-muted);
  font-size: 13px;
  font-weight: 600;
  font-family: inherit;
  cursor: pointer;
  transition: all 0.2s;
  white-space: nowrap;
}

.twp-mode-btn:hover {
  color: #3b82f6;
}

.twp-mode-btn.active {
  background: #3b82f6;
  color: #fff;
  box-shadow: 0 2px 6px rgba(59, 130, 246, 0.35);
}

.twp-mode-btn:disabled {
  opacity: 0.4;
  cursor: not-allowed;
}

.twp-mode-btn:disabled:hover {
  color: var(--text-muted);
}

.twp-label-single {
  letter-spacing: 2px;
}

.twp-manual-hint {
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 8px;
  height: 220px;
  justify-content: center;
  background: var(--surface-sunken);
  border-radius: var(--radius-card);
  padding: 0 24px;
  text-align: center;
}

.twp-manual-title {
  font-size: 15px;
  font-weight: 700;
  color: var(--text);
}

.twp-manual-desc {
  font-size: 12px;
  line-height: 1.6;
  color: var(--text-muted);
}

.twp-manual-lock {
  max-width: 280px;
  padding: 8px 12px;
  border-radius: var(--radius-control);
  background: color-mix(in srgb, var(--warning) 14%, var(--surface));
  color: var(--warning);
  font-size: 12px;
  line-height: 1.6;
}

.twp-wheels-row.twp-daily {
  justify-content: center;
}

.twp-wheels-row.twp-daily .twp-wheel {
  flex: 0 0 96px;
}

.twp-labels-row {
  display: flex;
  padding: 0 8px;
  margin-bottom: 6px;
}

.twp-label {
  flex: 1;
  text-align: center;
  font-size: 11px;
  font-weight: 500;
  color: var(--text-muted);
  letter-spacing: 1px;
}

.twp-wheels-row {
  position: relative;
  display: flex;
  height: 220px;
  background: var(--surface-sunken);
  border-radius: var(--radius-card);
  overflow: hidden;
  --twp-item-color: #9aa6b6;
  --twp-item-active: #3b82f6;
}

.twp-wheel {
  flex: 1;
  width: 78px;
  height: 100%;
  position: relative;
  z-index: 1;
  cursor: default;
  padding: 88px 0;
  overflow-x: hidden;
  overflow-y: auto;
  overscroll-behavior: contain;
  scroll-snap-type: y mandatory;
  scrollbar-width: none;
  touch-action: pan-y;
  -webkit-overflow-scrolling: touch;
}

.twp-wheel::-webkit-scrollbar {
  display: none;
}

.twp-item {
  display: flex;
  align-items: center;
  justify-content: center;
  height: 44px;
  color: var(--twp-item-color);
  font-size: 15px;
  font-weight: 500;
  line-height: 1;
  font-family: inherit;
  font-variant-numeric: tabular-nums;
  cursor: pointer;
  scroll-snap-align: center;
  user-select: none;
  transition:
    color 0.16s ease,
    font-size 0.18s ease,
    font-weight 0.18s ease;
}

.twp-item.twp-sel {
  color: var(--twp-item-active);
  font-size: 22px;
  font-weight: 600;
}

.twp-lines {
  position: absolute;
  inset: 0;
  pointer-events: none;
  z-index: 3;
}

.twp-line {
  position: absolute;
  left: 8px;
  right: 8px;
  height: 1px;
  background: var(--border);
}

.twp-line-top {
  top: calc(50% - 22px);
}

.twp-line-bot {
  top: calc(50% + 22px);
}

.twp-fade {
  position: absolute;
  inset: 0;
  pointer-events: none;
  z-index: 2;
  background:
    linear-gradient(to bottom,
      var(--surface-sunken) 0%,
      color-mix(in srgb, var(--surface-sunken) 60%, transparent) 22%,
      transparent 36%,
      transparent 64%,
      color-mix(in srgb, var(--surface-sunken) 60%, transparent) 78%,
      var(--surface-sunken) 100%
    );
}

.twp-footer {
  display: flex;
  gap: 12px;
  padding: 8px 20px 20px;
  justify-content: center;
}

.twp-btn {
  flex: 1;
  height: 42px;
  border-radius: var(--radius-control);
  font-size: 14px;
  font-weight: 600;
  font-family: inherit;
  border: none;
  cursor: pointer;
  transition: all 0.2s;
}

.twp-btn-cancel {
  background: var(--surface-sunken);
  color: var(--text-muted);
}

.twp-btn-cancel:hover {
  background: var(--surface-hover);
  color: var(--text);
}

.twp-btn-confirm {
  background: linear-gradient(135deg, #4c74df, #02a6f0);
  color: #fff;
  box-shadow: 0 2px 8px rgba(76, 116, 223, 0.3);
}

.twp-btn-confirm:hover {
  box-shadow: 0 4px 16px rgba(76, 116, 223, 0.45);
  transform: translateY(-1px);
}

:global(:root[data-theme="dark"] .twp-overlay) {
  background: rgba(0, 0, 0, 0.62);
}

:global(:root[data-theme="dark"] .twp-modal) {
  box-shadow: 0 24px 72px rgba(0, 0, 0, 0.5);
}

:global(:root[data-theme="dark"] .twp-wheels-row) {
  --twp-item-color: rgba(148, 163, 184, 0.78);
  --twp-item-active: #60a5fa;
}
</style>
