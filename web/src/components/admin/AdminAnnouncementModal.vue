<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from "vue";
import type { AnnouncementItem } from "@/api/announcement";
import { useModalDismiss } from "@/composables/useModalDismiss";
import { compareVersions, displayVersion } from "@/utils/announcementVersion";
import { APP_NAME, APP_URL, APP_VERSION, GITHUB_URL } from "@/version";

const props = defineProps<{
  open: boolean;
  item: AnnouncementItem | null;
}>();
const emit = defineEmits<{
  close: [];
}>();

const UPGRADE_URL = `${APP_URL}/guide/start.html#refresh-image`;
const SPONSOR_URL = `${APP_URL}/sponsor.html`;
const CHANGELOG_URL = `${APP_URL}/changelog.html`;

const dialogRef = ref<HTMLDialogElement | null>(null);
const panelRef = ref<HTMLElement | null>(null);
const notesViewportRef = ref<HTMLElement | null>(null);
const notesTrackRef = ref<HTMLElement | null>(null);

const closing = ref(false);
const noteIndex = ref(0);
const noteHovered = ref(false);
const reduceMotion = window.matchMedia("(prefers-reduced-motion: reduce)");

let closeTimer: number | null = null;
let noteTimer: number | null = null;
let noteResetTimer: number | null = null;
let noteStep = 0;

const title = computed(() => props.item?.dialog_title || "公告");
const lead = computed(() => props.item?.lead || "");
const highlights = computed(() => props.item?.highlights ?? []);
const notes = computed(() => props.item?.notes ?? []);

const updateGroups = computed(() => {
  let counter = 0;
  return (props.item?.updates ?? [])
    .map((group) => {
      const items = group.items.map((entry) => {
        counter += 1;
        return { ...entry, number: String(counter).padStart(2, "0") };
      });
      return { category: group.category, items };
    })
    .filter((group) => group.items.length > 0);
});

const totalUpdates = computed(() =>
  updateGroups.value.reduce((total, group) => total + group.items.length, 0),
);
const hasHighlights = computed(() => highlights.value.length > 0);
const hasUpdates = computed(() => totalUpdates.value > 0);
const highlightCountLabel = computed(() =>
  hasHighlights.value ? `${String(highlights.value.length).padStart(2, "0")} 条` : "",
);
const updateCountLabel = computed(() =>
  hasUpdates.value ? `${String(totalUpdates.value).padStart(2, "0")} 项` : "",
);
const notePositionLabel = computed(() => {
  const count = notes.value.length;
  return count > 1 ? `${(noteIndex.value % count) + 1} / ${count}` : "";
});
const updateAvailable = computed(() => {
  if (!props.item?.version) return false;
  const result = compareVersions(APP_VERSION, props.item.version);
  return result !== null && result < 0;
});
const currentVersionLabel = computed(() => displayVersion(APP_VERSION));
const remoteVersionLabel = computed(() =>
  props.item?.version ? displayVersion(props.item.version) : "",
);

function clearCloseTimer() {
  if (closeTimer !== null) {
    window.clearTimeout(closeTimer);
    closeTimer = null;
  }
}

function clearNoteReset() {
  if (noteResetTimer !== null) {
    window.clearTimeout(noteResetTimer);
    noteResetTimer = null;
  }
}

function stopNoteRotation() {
  if (noteTimer !== null) {
    window.clearInterval(noteTimer);
    noteTimer = null;
  }
  clearNoteReset();
  noteHovered.value = false;
}

function setNotePosition(animate: boolean) {
  if (!notes.value.length) return;
  const track = notesTrackRef.value;
  if (!track) return;
  if (!animate) {
    track.style.transition = "none";
    track.style.transform = `translateY(${-noteIndex.value * noteStep}px)`;
    void track.offsetHeight;
    track.style.transition = "";
  } else {
    track.style.transform = `translateY(${-noteIndex.value * noteStep}px)`;
  }
}

function layoutNotes() {
  const track = notesTrackRef.value;
  const viewport = notesViewportRef.value;
  if (!track || !viewport || !notes.value.length) return;
  const items = Array.from(track.children).filter(
    (item): item is HTMLElement => item instanceof HTMLElement,
  );
  if (!items.length) return;
  items.forEach((item) => {
    item.style.minHeight = "";
  });
  noteStep = Math.ceil(Math.max(...items.map((item) => item.offsetHeight)));
  items.forEach((item) => {
    item.style.minHeight = `${noteStep}px`;
  });
  viewport.style.height = `${noteStep}px`;
  setNotePosition(false);
}

function startNoteRotation() {
  if (notes.value.length < 2 || noteTimer !== null) return;
  noteTimer = window.setInterval(
    () => {
      if (!props.open || document.hidden || noteHovered.value) return;
      const count = notes.value.length;
      noteIndex.value += 1;
      if (noteIndex.value > count) noteIndex.value = 0;
      setNotePosition(true);
      if (noteIndex.value === count) {
        clearNoteReset();
        noteResetTimer = window.setTimeout(() => {
          noteResetTimer = null;
          if (noteIndex.value !== count) return;
          noteIndex.value = 0;
          setNotePosition(false);
        }, 700);
      }
    },
    reduceMotion.matches ? 8000 : 5000,
  );
}

function resetNotes() {
  stopNoteRotation();
  noteIndex.value = 0;
  if (notes.value.length > 0) {
    layoutNotes();
    startNoteRotation();
  }
}

function openDialog() {
  const dialog = dialogRef.value;
  if (!dialog || !props.item || dialog.open) return;
  clearCloseTimer();
  closing.value = false;
  dialog.showModal();
  panelRef.value?.focus({ preventScroll: true });
  resetNotes();
}

function closeDialogImmediately() {
  clearCloseTimer();
  stopNoteRotation();
  const dialog = dialogRef.value;
  if (dialog?.open) dialog.close();
  closing.value = false;
}

function finishClose() {
  clearCloseTimer();
  stopNoteRotation();
  const dialog = dialogRef.value;
  if (dialog?.open) dialog.close();
  closing.value = false;
  emit("close");
}

function requestClose() {
  const dialog = dialogRef.value;
  if (!dialog?.open || closing.value) return;
  stopNoteRotation();
  if (reduceMotion.matches) {
    finishClose();
    return;
  }
  closing.value = true;
  closeTimer = window.setTimeout(() => {
    closeTimer = null;
    finishClose();
  }, 180);
}

function onDialogClick(event: MouseEvent) {
  if (event.target === event.currentTarget) requestClose();
}

function onCancel(event: Event) {
  event.preventDefault();
  requestClose();
}

function handleResize() {
  if (dialogRef.value?.open && notes.value.length > 0) layoutNotes();
}

watch(
  () => [props.open, props.item] as const,
  async ([open, item]) => {
    if (!open || !item) {
      closeDialogImmediately();
      return;
    }
    await nextTick();
    if (!props.open || !props.item) return;
    if (!dialogRef.value?.open) openDialog();
  },
  { immediate: true },
);

useModalDismiss(
  computed(() => props.open),
  requestClose,
);

onMounted(() => {
  window.addEventListener("resize", handleResize);
});

onBeforeUnmount(() => {
  window.removeEventListener("resize", handleResize);
  clearCloseTimer();
  stopNoteRotation();
  if (dialogRef.value?.open) dialogRef.value.close();
});
</script>

<template>
  <Teleport to="body">
    <dialog
      v-if="item"
      ref="dialogRef"
      class="announcement"
      :class="{ 'is-closing': closing }"
      aria-labelledby="announcement-title"
      @click="onDialogClick"
      @cancel="onCancel"
    >
      <section ref="panelRef" class="panel" tabindex="-1">
        <aside class="hero">
          <span class="hero__glow" aria-hidden="true" />
          <span class="hero__dots" aria-hidden="true" />
          <span class="hero__rings" aria-hidden="true" />

          <div class="hero__top">
            <img
              class="hero__logo"
              src="/static/img/logo.png"
              :alt="APP_NAME"
              height="22"
              draggable="false"
            />
          </div>

          <h2 id="announcement-title">{{ title }}</h2>
          <p v-if="lead" class="lead">{{ lead }}</p>

          <a
            v-if="updateAvailable"
            class="version-note"
            :href="UPGRADE_URL"
            target="_blank"
            rel="noopener noreferrer"
          >
            <span class="version-note__top">
              <span class="version-note__title">
                <svg
                  viewBox="0 0 24 24"
                  fill="none"
                  stroke="currentColor"
                  stroke-width="1.8"
                  stroke-linecap="round"
                  stroke-linejoin="round"
                  aria-hidden="true"
                >
                  <path d="M12 19V5" />
                  <path d="m6 11 6-6 6 6" />
                </svg>
                有新版本
              </span>
              <span class="version-note__action">
                如何升级
                <svg
                  viewBox="0 0 24 24"
                  fill="none"
                  stroke="currentColor"
                  stroke-width="1.8"
                  stroke-linecap="round"
                  stroke-linejoin="round"
                  aria-hidden="true"
                >
                  <path d="M7 17 17 7M8 7h9v9" />
                </svg>
              </span>
            </span>
            <span class="version-note__flow">
              <span>当前</span>
              <strong>{{ currentVersionLabel }}</strong>
              <svg
                viewBox="0 0 24 24"
                fill="none"
                stroke="currentColor"
                stroke-width="1.8"
                stroke-linecap="round"
                stroke-linejoin="round"
                aria-hidden="true"
              >
                <path d="M5 12h14M13 6l6 6-6 6" />
              </svg>
              <span>最新</span>
              <strong>{{ remoteVersionLabel }}</strong>
            </span>
          </a>

          <a
            class="support"
            :href="SPONSOR_URL"
            target="_blank"
            rel="noopener noreferrer"
          >
            <span class="support__icon" aria-hidden="true">
              <svg
                viewBox="0 0 24 24"
                fill="none"
                stroke="currentColor"
                stroke-width="1.7"
                stroke-linecap="round"
                stroke-linejoin="round"
              >
                <path
                  d="M20.84 4.61a5.5 5.5 0 0 0-7.78 0L12 5.67l-1.06-1.06a5.5 5.5 0 0 0-7.78 7.78l1.06 1.06L12 21.23l7.78-7.78 1.06-1.06a5.5 5.5 0 0 0 0-7.78z"
                />
              </svg>
            </span>
            <span class="support__copy">
              <span class="support__top">
                <span class="support__title">支持 LitePan</span>
                <span class="support__cta">打赏支持 ↗</span>
              </span>
              <span class="support__body"
                >如果觉得 LitePan 好用，欢迎打赏支持，帮我回回血。更新能走多远，取决于钱包对 AI
                账单的承受力。</span
              >
            </span>
          </a>

          <span class="hero__spacer" aria-hidden="true" />

          <nav class="hero__links" aria-label="相关链接">
            <a
              class="hero__link"
              :href="GITHUB_URL"
              target="_blank"
              rel="noopener noreferrer"
            >
              <span class="hero__link-label">
                <svg
                  viewBox="0 0 24 24"
                  fill="none"
                  stroke="currentColor"
                  stroke-width="1.7"
                  stroke-linecap="round"
                  stroke-linejoin="round"
                  aria-hidden="true"
                >
                  <path
                    d="M9 19c-5 1.5-5-2.5-7-3m14 6v-3.87a3.37 3.37 0 0 0-.94-2.61c3.14-.35 6.44-1.54 6.44-7A5.44 5.44 0 0 0 20 4.77 5.07 5.07 0 0 0 19.91 1S18.73.65 16 2.48a13.38 13.38 0 0 0-7 0C6.27.65 5.09 1 5.09 1A5.07 5.07 0 0 0 5 4.77a5.44 5.44 0 0 0-1.5 3.78c0 5.42 3.3 6.61 6.44 7A3.37 3.37 0 0 0 9 18.13V22"
                  />
                </svg>
                GitHub 仓库
              </span>
              <svg
                class="hero__link-arrow"
                viewBox="0 0 24 24"
                fill="none"
                stroke="currentColor"
                stroke-width="1.8"
                stroke-linecap="round"
                stroke-linejoin="round"
                aria-hidden="true"
              >
                <path d="M7 17 17 7M8 7h9v9" />
              </svg>
            </a>
            <a
              class="hero__link"
              :href="CHANGELOG_URL"
              target="_blank"
              rel="noopener noreferrer"
            >
              <span class="hero__link-label">
                <svg
                  viewBox="0 0 24 24"
                  fill="none"
                  stroke="currentColor"
                  stroke-width="1.7"
                  stroke-linecap="round"
                  stroke-linejoin="round"
                  aria-hidden="true"
                >
                  <path d="M8 6h13M8 12h13M8 18h13" />
                  <path d="M3.5 6h.01M3.5 12h.01M3.5 18h.01" />
                </svg>
                更新日志
              </span>
              <svg
                class="hero__link-arrow"
                viewBox="0 0 24 24"
                fill="none"
                stroke="currentColor"
                stroke-width="1.8"
                stroke-linecap="round"
                stroke-linejoin="round"
                aria-hidden="true"
              >
                <path d="M7 17 17 7M8 7h9v9" />
              </svg>
            </a>
          </nav>
        </aside>

        <section class="content">
          <div class="content__scroll">
            <div v-if="hasHighlights || hasUpdates" class="body-grid">
              <section
                v-if="hasHighlights"
                class="highlights"
                aria-labelledby="highlights-title"
              >
                <header class="module-head">
                  <div>
                    <h3 id="highlights-title">本期看点</h3>
                  </div>
                  <span class="module-count">{{ highlightCountLabel }}</span>
                </header>
                <div class="highlights__list">
                  <article
                    v-for="(entry, index) in highlights"
                    :key="index"
                    class="highlight"
                    :class="{ 'highlight--body-only': !entry.title }"
                  >
                    <h4 v-if="entry.title">
                      <span class="highlight__mark" aria-hidden="true" />
                      {{ entry.title }}
                    </h4>
                    <p v-if="entry.body">{{ entry.body }}</p>
                  </article>
                </div>
              </section>

              <section
                v-if="hasUpdates"
                class="updates"
                aria-labelledby="updates-title"
              >
                <header class="module-head">
                  <div>
                    <h3 id="updates-title">更新列表</h3>
                  </div>
                  <span class="module-count">{{ updateCountLabel }}</span>
                </header>
                <div class="updates__categories">
                  <section
                    v-for="(group, groupIndex) in updateGroups"
                    :key="groupIndex"
                    class="category"
                  >
                    <header v-if="group.category" class="category__head">
                      <h4 class="category__name">{{ group.category }}</h4>
                    </header>
                    <div class="category__items">
                      <article
                        v-for="entry in group.items"
                        :key="entry.number"
                        class="update"
                        :class="{ 'update--body-only': !entry.title }"
                      >
                        <span class="update__num" aria-hidden="true">{{ entry.number }}</span>
                        <div class="update__copy">
                          <h5 v-if="entry.title">{{ entry.title }}</h5>
                          <p v-if="entry.body">{{ entry.body }}</p>
                        </div>
                      </article>
                    </div>
                  </section>
                </div>
              </section>
            </div>
          </div>

          <footer class="footer">
            <div
              v-if="notes.length > 0"
              class="notes"
              role="note"
              aria-label="注意事项"
              @pointerenter="noteHovered = true"
              @pointerleave="noteHovered = false"
            >
              <span class="notes__label">
                <svg
                  viewBox="0 0 24 24"
                  fill="none"
                  stroke="currentColor"
                  stroke-width="1.7"
                  stroke-linecap="round"
                  stroke-linejoin="round"
                  aria-hidden="true"
                >
                  <circle cx="12" cy="12" r="9" />
                  <path d="M12 11v5" />
                  <path d="M12 7.6h.01" />
                </svg>
                注意事项
              </span>
              <div ref="notesViewportRef" class="notes__viewport">
                <div ref="notesTrackRef" class="notes__track">
                  <div
                    v-for="(note, index) in notes"
                    :key="index"
                    class="notes__item"
                  >
                    {{ note }}
                  </div>
                  <div v-if="notes.length > 1" class="notes__item" aria-hidden="true">
                    {{ notes[0] }}
                  </div>
                </div>
              </div>
              <span class="notes__count" aria-hidden="true">{{ notePositionLabel }}</span>
            </div>
            <span v-else class="footer__hint"><kbd>Esc</kbd>关闭公告</span>
            <button class="cta" type="button" @click="requestClose">
              <span>知道了</span>
              <svg
                viewBox="0 0 24 24"
                fill="none"
                stroke="currentColor"
                stroke-width="2"
                stroke-linecap="round"
                stroke-linejoin="round"
                aria-hidden="true"
              >
                <path d="M20 6 9 17l-5-5" />
              </svg>
            </button>
          </footer>
        </section>
      </section>
    </dialog>
  </Teleport>
</template>

<style scoped>
.announcement {
  --ink: #18263f;
  --line: #edf1f7;
  --brand: #4c74df;
  --brand-2: #02a6f0;
  --ease: cubic-bezier(0.16, 1, 0.3, 1);
  --font: -apple-system, BlinkMacSystemFont, "SF Pro Text", "Helvetica Neue", "PingFang SC",
    "Hiragino Sans GB", "Microsoft YaHei", sans-serif;

  position: fixed;
  inset: 0;
  width: 100vw;
  height: 100vh;
  height: 100dvh;
  max-width: none;
  max-height: none;
  margin: 0;
  padding: 26px;
  border: 0;
  background: transparent;
  color: var(--ink);
  color-scheme: light;
  font-family: var(--font);
  font-size: 16px;
  line-height: normal;
  overflow: hidden;
  -webkit-tap-highlight-color: transparent;
}
.announcement[open] {
  display: flex;
  align-items: center;
  justify-content: center;
}
.announcement::backdrop {
  background: rgba(11, 22, 44, 0.46);
  -webkit-backdrop-filter: blur(13px) saturate(112%);
  backdrop-filter: blur(13px) saturate(112%);
}
.announcement :focus-visible {
  outline: 2px solid rgba(76, 116, 223, 0.9);
  outline-offset: 3px;
}
.announcement .hero :focus-visible {
  outline-color: rgba(255, 255, 255, 0.92);
}
.announcement .panel:focus {
  outline: none;
}

.panel {
  position: relative;
  isolation: isolate;
  display: flex;
  width: min(1080px, 100%);
  min-height: 90vh;
  min-height: 90dvh;
  max-height: 90vh;
  max-height: 90dvh;
  overflow: hidden;
  border-radius: 26px;
  background: #fff;
  box-shadow:
    0 60px 140px -40px rgba(14, 38, 98, 0.66),
    0 20px 44px -24px rgba(14, 38, 98, 0.4);
}

/* ---------- 左侧品牌栏 ---------- */
.hero {
  position: relative;
  isolation: isolate;
  flex: 0 0 348px;
  display: flex;
  flex-direction: column;
  min-height: 0;
  padding: 28px 30px 26px;
  overflow: hidden;
  color: #fff;
  background: linear-gradient(158deg, #101f4d 0%, #2543a1 38%, #4b72dc 67%, #08a6ee 114%);
}
.hero__glow {
  position: absolute;
  z-index: -1;
  top: -130px;
  left: -90px;
  width: 360px;
  height: 360px;
  border-radius: 50%;
  background: rgba(255, 255, 255, 0.2);
  filter: blur(84px);
  pointer-events: none;
}
.hero__dots {
  position: absolute;
  z-index: -1;
  inset: 0;
  background-image: radial-gradient(rgba(255, 255, 255, 0.22) 1px, transparent 1.25px);
  background-size: 24px 24px;
  opacity: 0.5;
  -webkit-mask-image: linear-gradient(180deg, transparent 0%, #000 32%, #000 72%, transparent 100%);
  mask-image: linear-gradient(180deg, transparent 0%, #000 32%, #000 72%, transparent 100%);
  pointer-events: none;
}
.hero__rings {
  position: absolute;
  z-index: -1;
  right: -260px;
  bottom: -250px;
  width: 560px;
  height: 560px;
  border: 1px solid rgba(255, 255, 255, 0.17);
  border-radius: 50%;
  pointer-events: none;
}
.hero__rings::before,
.hero__rings::after {
  content: "";
  position: absolute;
  border: 1px solid rgba(255, 255, 255, 0.12);
  border-radius: 50%;
}
.hero__rings::before {
  inset: 68px;
}
.hero__rings::after {
  inset: 160px;
  border-color: rgba(255, 255, 255, 0.1);
  background: radial-gradient(circle at 34% 30%, rgba(255, 255, 255, 0.22), transparent 62%);
}
.hero__top {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 16px;
  --i: 0;
}
.hero__logo {
  display: block;
  height: 22px;
  width: auto;
  opacity: 0.97;
}
.hero h2 {
  margin: 32px 0 0;
  color: #fff;
  font-size: clamp(28px, 3.2vw, 36px);
  font-weight: 750;
  line-height: 1.18;
  letter-spacing: -0.025em;
  text-shadow: 0 1px 1px rgba(4, 16, 48, 0.14);
  text-wrap: balance;
  overflow-wrap: anywhere;
  --i: 1;
}
.lead {
  margin: 12px 0 0;
  color: rgba(255, 255, 255, 0.86);
  font-size: 13px;
  line-height: 1.8;
  text-wrap: pretty;
  white-space: pre-line;
  overflow-wrap: anywhere;
  --i: 2;
}
.version-note {
  display: flex;
  flex-direction: column;
  gap: 7px;
  margin-top: 18px;
  padding: 12px 14px;
  border: 1px solid rgba(255, 255, 255, 0.22);
  border-radius: 13px;
  background: rgba(255, 255, 255, 0.11);
  color: #fff;
  text-decoration: none;
  transition:
    background 0.2s ease,
    border-color 0.2s ease;
  --i: 3;
}
.version-note:hover {
  background: rgba(255, 255, 255, 0.17);
  border-color: rgba(255, 255, 255, 0.34);
}
.version-note__top {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
}
.version-note__title {
  display: inline-flex;
  align-items: center;
  gap: 7px;
  font-size: 12px;
  font-weight: 650;
  line-height: 1.4;
}
.version-note__title svg {
  flex: none;
  width: 14px;
  height: 14px;
}
.version-note__action {
  flex: none;
  display: inline-flex;
  align-items: center;
  gap: 4px;
  color: rgba(255, 255, 255, 0.74);
  font-size: 11px;
  white-space: nowrap;
}
.version-note__action svg {
  width: 11px;
  height: 11px;
  opacity: 0.7;
}
.version-note__flow {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 6px;
  color: rgba(255, 255, 255, 0.7);
  font-size: 11px;
  line-height: 1.3;
  font-variant-numeric: tabular-nums;
}
.version-note__flow strong {
  color: #fff;
  font-weight: 650;
}
.version-note__flow > svg {
  flex: none;
  width: 11px;
  height: 11px;
  opacity: 0.55;
}
.support {
  display: flex;
  align-items: flex-start;
  gap: 10px;
  margin-top: 12px;
  padding: 12px 13px;
  border: 1px solid rgba(255, 196, 196, 0.22);
  border-radius: 13px;
  background: linear-gradient(135deg, rgba(255, 213, 213, 0.12), rgba(255, 255, 255, 0.06));
  color: #fff;
  text-decoration: none;
  transition:
    background 0.2s ease,
    border-color 0.2s ease;
}
.support:hover {
  background: linear-gradient(135deg, rgba(255, 213, 213, 0.19), rgba(255, 255, 255, 0.1));
  border-color: rgba(255, 196, 196, 0.36);
}
.support__icon {
  flex: none;
  display: grid;
  place-items: center;
  width: 28px;
  height: 28px;
  border-radius: 9px;
  background: rgba(255, 187, 187, 0.16);
  color: #ffc9c9;
}
.support__icon svg {
  width: 14px;
  height: 14px;
}
.support__copy {
  min-width: 0;
  display: flex;
  flex-direction: column;
  gap: 4px;
}
.support__top {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
}
.support__title {
  font-size: 12px;
  font-weight: 650;
  line-height: 1.4;
}
.support__cta {
  flex: none;
  color: rgba(255, 255, 255, 0.7);
  font-size: 10.5px;
  white-space: nowrap;
}
.support__body {
  color: rgba(255, 255, 255, 0.72);
  font-size: 11px;
  line-height: 1.7;
}
.hero__spacer {
  flex: 1 1 26px;
  min-height: 26px;
}
.hero__links {
  display: flex;
  flex-direction: column;
  margin-top: 8px;
  border-top: 1px solid rgba(255, 255, 255, 0.18);
  --i: 4;
}
.hero__link {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  padding: 11px 2px;
  border-bottom: 1px solid rgba(255, 255, 255, 0.14);
  color: rgba(255, 255, 255, 0.87);
  font-size: 12px;
  line-height: 1.3;
  text-decoration: none;
  transition:
    color 0.2s ease,
    padding 0.25s var(--ease);
}
.hero__link:hover {
  color: #fff;
  padding-left: 7px;
}
.hero__link-label {
  display: inline-flex;
  align-items: center;
  gap: 8px;
  min-width: 0;
}
.hero__link-label svg {
  flex: none;
  width: 14px;
  height: 14px;
  opacity: 0.86;
}
.hero__link-arrow {
  flex: none;
  width: 12px;
  height: 12px;
  opacity: 0.58;
  transition:
    opacity 0.2s ease,
    transform 0.25s var(--ease);
}
.hero__link:hover .hero__link-arrow {
  opacity: 1;
  transform: translate(2px, -2px);
}

/* ---------- 右侧内容区 ---------- */
.content {
  flex: 1 1 auto;
  display: flex;
  flex-direction: column;
  min-width: 0;
  min-height: 0;
  background: #fff;
}
.content__scroll {
  flex: 1 1 auto;
  min-height: 0;
  display: flex;
  flex-direction: column;
  gap: 12px;
  overflow-y: auto;
  overscroll-behavior: contain;
  padding: 24px 34px 4px;
  background: #fff;
  scrollbar-width: thin;
  scrollbar-color: #d3dcec transparent;
}
.content__scroll > * {
  flex: none;
}
.content__scroll::-webkit-scrollbar {
  width: 8px;
}
.content__scroll::-webkit-scrollbar-track {
  background: transparent;
}
.content__scroll::-webkit-scrollbar-thumb {
  border: 2px solid transparent;
  border-radius: 999px;
  background: #d3dcec;
  background-clip: padding-box;
}

.module-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  padding-bottom: 10px;
  border-bottom: 1px solid var(--line);
}
.module-head h3 {
  margin: 0;
  color: #1a2943;
  font-size: 15.5px;
  font-weight: 700;
  line-height: 1.35;
  letter-spacing: 0.01em;
}
.module-count {
  flex: none;
  color: #8b99ae;
  font-size: 10.5px;
  letter-spacing: 0.05em;
  white-space: nowrap;
  font-variant-numeric: tabular-nums;
}

.body-grid {
  display: flex;
  flex-direction: column;
  gap: 16px;
  min-width: 0;
  --i: 5;
}
.highlights {
  min-width: 0;
}
.highlights__list {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(165px, 1fr));
  column-gap: 24px;
  margin-top: 8px;
}
.highlight {
  min-width: 0;
  padding: 12px 0 13px;
}
.highlight h4 {
  display: flex;
  align-items: flex-start;
  gap: 8px;
  margin: 0;
  color: #1d2e4a;
  font-size: 13px;
  font-weight: 650;
  line-height: 1.5;
  overflow-wrap: anywhere;
}
.highlight__mark {
  flex: none;
  width: 5px;
  height: 5px;
  margin-top: 7px;
  border-radius: 50%;
  background: linear-gradient(135deg, var(--brand), var(--brand-2));
  box-shadow: 0 0 0 3px rgba(76, 116, 223, 0.08);
}
.highlight p {
  margin: 5px 0 0;
  padding-left: 13px;
  color: #66748b;
  font-size: 11.8px;
  line-height: 1.72;
  text-wrap: pretty;
  white-space: pre-line;
  overflow-wrap: anywhere;
}
.highlight--body-only p {
  padding-left: 0;
}

.updates {
  min-width: 0;
}
.updates__categories {
  position: relative;
  margin-top: 8px;
}
.updates__categories::before {
  content: "";
  position: absolute;
  left: 4px;
  top: 10px;
  bottom: 4px;
  width: 1px;
  background: linear-gradient(180deg, #bfd2f2 0%, #d6e3f8 72%, rgba(214, 227, 248, 0) 100%);
  pointer-events: none;
}
.category {
  position: relative;
  padding-left: 20px;
}
.category + .category {
  margin-top: 18px;
}
.category__head {
  position: relative;
  padding: 2px 0 4px;
}
.category__head::before {
  content: "";
  position: absolute;
  left: -20px;
  top: 10px;
  width: 9px;
  height: 9px;
  border: 2px solid #6f90dd;
  border-radius: 50%;
  background: #fff;
  transform: translateY(-50%);
}
.category__name {
  display: inline-flex;
  align-items: center;
  margin: 0;
  padding: 0;
  color: #2f3f5c;
  font-size: 12px;
  font-weight: 700;
  line-height: 1.4;
  letter-spacing: 0.06em;
}
.category__items {
  min-width: 0;
}
.update {
  display: grid;
  grid-template-columns: 24px minmax(0, 1fr);
  align-items: baseline;
  gap: 0 8px;
  padding: 12px 0 13px;
}
.update__num {
  display: block;
  margin-top: 0;
  color: #7f95b9;
  font-size: 10.5px;
  font-weight: 700;
  line-height: 1.5;
  font-variant-numeric: tabular-nums;
}
.update__copy {
  min-width: 0;
}
.update h5 {
  margin: 0;
  color: #1c2b44;
  font-size: 13px;
  font-weight: 650;
  line-height: 1.5;
  overflow-wrap: anywhere;
}
.update p {
  margin: 5px 0 0;
  color: #68758c;
  font-size: 11.8px;
  line-height: 1.72;
  text-wrap: pretty;
  white-space: pre-line;
  overflow-wrap: anywhere;
}
.update--body-only h5 {
  display: none;
}
.update--body-only p {
  margin-top: 2px;
}

/* 注意事项：放在底栏原 Esc 提示位置，按 notes 条数垂直轮播，一次只露一条。 */
.notes {
  flex: 1 1 auto;
  min-width: 0;
  display: flex;
  align-items: center;
  gap: 10px;
}
.notes__label {
  flex: none;
  display: inline-flex;
  align-items: center;
  gap: 6px;
  color: #6f7c91;
  font-size: 11px;
  font-weight: 650;
  white-space: nowrap;
}
.notes__label svg {
  flex: none;
  width: 14px;
  height: 14px;
  color: #b59257;
}
.notes__viewport {
  flex: 1 1 auto;
  min-width: 0;
  height: 32px;
  overflow: hidden;
}
.notes__track {
  display: flex;
  flex-direction: column;
  transition: transform 0.55s var(--ease);
  will-change: transform;
}
.notes__item {
  display: flex;
  align-items: center;
  min-height: 0;
  color: #6f7c91;
  font-size: 11px;
  line-height: 1.65;
  overflow-wrap: anywhere;
}
.notes__count {
  flex: none;
  color: #8d99ab;
  font-size: 10.5px;
  white-space: nowrap;
  font-variant-numeric: tabular-nums;
}

/* ---------- 底栏 ---------- */
.footer {
  flex: none;
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 16px;
  padding: 14px 34px 18px;
  border-top: 1px solid var(--line);
  background: #fff;
  --i: 7;
}
.footer__hint {
  display: inline-flex;
  align-items: center;
  gap: 7px;
  color: #7d8a9f;
  font-size: 11px;
  white-space: nowrap;
}
.footer__hint kbd {
  display: inline-grid;
  place-items: center;
  min-width: 24px;
  height: 20px;
  padding: 0 6px;
  border: 1px solid #e7ecf4;
  border-radius: 6px;
  background: #f8fafc;
  color: #7d8aa0;
  font-family: ui-monospace, "SF Mono", Menlo, Consolas, monospace;
  font-size: 9.5px;
  line-height: 1;
}
.cta {
  flex: none;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  gap: 8px;
  height: 42px;
  padding: 0 22px;
  border: 0;
  border-radius: 999px;
  background: linear-gradient(135deg, var(--brand), var(--brand-2));
  box-shadow:
    0 12px 26px -12px rgba(76, 116, 223, 0.75),
    inset 0 1px 0 rgba(255, 255, 255, 0.35);
  color: #fff;
  font-size: 13px;
  font-weight: 650;
  letter-spacing: 0.02em;
  white-space: nowrap;
  cursor: pointer;
  transition:
    transform 0.2s ease,
    box-shadow 0.25s ease,
    filter 0.2s ease;
}
.cta svg {
  width: 14px;
  height: 14px;
}
.cta:hover {
  filter: brightness(1.05);
  transform: translateY(-1px);
  box-shadow:
    0 16px 32px -12px rgba(76, 116, 223, 0.82),
    inset 0 1px 0 rgba(255, 255, 255, 0.35);
}
.cta:active {
  transform: translateY(0) scale(0.985);
}

/* ---------- 进场 ---------- */
.announcement[open] .panel {
  animation: panel-in 0.5s var(--ease) both;
}
.announcement[open]::backdrop {
  animation: backdrop-in 0.4s ease both;
}
.announcement[open] .hero__top,
.announcement[open] .hero h2,
.announcement[open] .hero .lead,
.announcement[open] .hero .version-note,
.announcement[open] .hero__links,
.announcement[open] .content__scroll > *,
.announcement[open] .footer {
  animation: rise 0.6s var(--ease) both;
  animation-delay: calc(80ms + var(--i, 0) * 38ms);
}
.announcement.is-closing .panel {
  animation: panel-out 0.18s ease both;
}
.announcement.is-closing::backdrop {
  animation: backdrop-out 0.18s ease both;
}

@keyframes panel-in {
  from {
    opacity: 0;
    transform: translateY(18px) scale(0.985);
  }
  to {
    opacity: 1;
    transform: none;
  }
}
@keyframes panel-out {
  to {
    opacity: 0;
    transform: translateY(8px) scale(0.99);
  }
}
@keyframes backdrop-in {
  from {
    opacity: 0;
  }
  to {
    opacity: 1;
  }
}
@keyframes backdrop-out {
  to {
    opacity: 0;
  }
}
@keyframes rise {
  from {
    opacity: 0;
    transform: translateY(9px);
  }
  to {
    opacity: 1;
    transform: none;
  }
}

/* ---------- 移动端 ---------- */
@media (max-width: 860px) {
  .announcement {
    padding: 10px;
  }
  .panel {
    flex-direction: column;
    width: 100%;
    max-height: 92vh;
    max-height: 92dvh;
    overflow: hidden;
    border-radius: 22px;
  }
  .hero {
    flex: none;
    width: 100%;
    padding: 20px 22px 18px;
    overflow: hidden;
  }
  .hero__logo {
    height: 20px;
  }
  .hero h2 {
    margin-top: 22px;
    font-size: clamp(26px, 7.6vw, 32px);
    line-height: 1.18;
  }
  .hero .lead {
    margin-top: 8px;
    font-size: 12.5px;
    line-height: 1.7;
  }
  .version-note {
    margin-top: 14px;
    padding: 11px 12px;
  }
  .hero__spacer {
    display: none;
  }
  .hero__links {
    flex-direction: row;
    flex-wrap: wrap;
    gap: 4px 16px;
    margin-top: 16px;
    border-top: 0;
  }
  .hero__link {
    border-bottom: 0;
    padding: 0;
    font-size: 11.5px;
    gap: 7px;
  }
  .hero__link:hover {
    padding-left: 0;
  }
  .hero__link-arrow {
    display: none;
  }
  .hero__rings {
    right: -230px;
    bottom: -360px;
  }
  .content {
    flex: 1 1 auto;
    min-height: 0;
    overflow: hidden;
  }
  .content__scroll {
    padding: 20px 20px 6px;
  }
  .body-grid {
    gap: 16px;
  }
  .highlights__list {
    grid-template-columns: 1fr;
    margin-top: 7px;
  }
  .highlight {
    padding: 12px 0 13px;
  }
  .highlight p {
    line-height: 1.7;
  }
  .updates__categories {
    margin-top: 7px;
  }
  .update {
    padding: 12px 0 13px;
  }
  .update p {
    line-height: 1.7;
  }
  .footer {
    flex-direction: column;
    align-items: stretch;
    gap: 10px;
    padding: 12px 20px calc(16px + env(safe-area-inset-bottom));
  }
  .notes {
    flex: none;
    width: 100%;
  }
  .footer__hint {
    display: none;
  }
  .cta {
    width: 100%;
  }
}

@media (max-width: 860px) and (max-height: 640px) {
  .hero {
    padding: 16px 20px 14px;
  }
  .hero h2 {
    margin-top: 16px;
    font-size: 24px;
  }
  .hero .lead {
    display: none;
  }
  .hero__links {
    margin-top: 10px;
  }
  .content__scroll {
    padding-top: 16px;
  }
}

@media (max-height: 620px) and (min-width: 861px) {
  .hero {
    padding-top: 20px;
    padding-bottom: 18px;
  }
  .content__scroll {
    padding-top: 22px;
  }
}

@media (prefers-reduced-motion: reduce) {
  .announcement,
  .announcement *,
  .announcement *::before,
  .announcement *::after {
    animation: none !important;
    transition: none !important;
    scroll-behavior: auto !important;
  }
  .announcement::backdrop {
    animation: none !important;
  }
}
</style>
