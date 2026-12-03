<script setup lang="ts">
import { computed, nextTick, ref } from "vue";
import type { StrmScrapeItem, StrmScrapeWorkDetail } from "@/api/strmScrape";
import AppButton from "@/components/base/AppButton.vue";
import AppModal from "@/components/base/AppModal.vue";
import AppSelect from "@/components/base/AppSelect.vue";
import BusySpinner from "@/components/base/BusySpinner.vue";
import SvgIcon from "@/components/icons/SvgIcon.vue";
import { toast } from "@/composables/useToast";
import {
  externalPlayers,
  openInExternalPlayer,
  resolvePlayURL,
  type ExternalPlayer,
} from "@/utils/externalPlayer";

const props = defineProps<{
  item: StrmScrapeItem;
  detail: StrmScrapeWorkDetail | null;
  loading: boolean;
  error: string;
  busy: boolean;
  action?: { type: "confirm" | "complete" | "rescrape"; label: string };
  statusLabel: string;
}>();

const emit = defineEmits<{
  close: [];
  retry: [];
  match: [];
  action: [];
  season: [number];
}>();

const titleRef = ref<HTMLElement | null>(null);
const actorPreviewCount = 6;
const actorsExpanded = ref(false);
const actors = computed(() => props.detail?.actors ?? []);
const visibleActors = computed(() => actorsExpanded.value ? actors.value : actors.value.slice(0, actorPreviewCount));
const mediaType = computed(() => props.item.media_type === "tv" ? "剧集" : "电影");
const localPath = computed(() => {
  const parts = [props.item.rel_dir, props.item.strm_name].filter(Boolean);
  return parts.length ? parts.join("/") : "STRM 任务根目录";
});
const tvState = computed(() => {
  if (props.item.tv_state === "ended") return "完结";
  if (props.item.tv_state === "updating") return "追更中";
  return "";
});
const tags = computed(() => [...new Set([...(props.detail?.genres ?? []), ...(props.detail?.tags ?? [])])]);
const seasonOptions = computed(() =>
  (props.detail?.seasons ?? []).map((season) => ({
    value: String(season.number),
    label: `${season.number === 0 ? "特别篇" : `第 ${season.number} 季`} · ${season.count} 集`,
  })),
);
const isSeries = computed(() => props.item.media_type === "tv");
const movieFiles = computed(() => props.detail?.play_files ?? []);
const moviePlayURL = computed(() => resolvePlayURL(movieFiles.value[0]?.play_url ?? props.detail?.play_url));
const tmdbUrl = computed(() => {
  const id = String(props.item.tmdb_id || "").trim();
  if (!id) return "";
  return `https://www.themoviedb.org/${props.item.media_type === "tv" ? "tv" : "movie"}/${id}`;
});

const pendingPlayer = ref<ExternalPlayer | null>(null);

function selectSeason(value: string | number | boolean) {
  emit("season", Number(value));
}

function playWith(player: ExternalPlayer, raw?: string): boolean {
  if (!openInExternalPlayer(player, raw)) {
    toast.error("这条作品还没有可用的 STRM 播放地址");
    return false;
  }
  toast.info(`正在调用 ${player.name}…`);
  return true;
}

function handlePlayer(player: ExternalPlayer) {
  if (!isSeries.value && movieFiles.value.length < 2) {
    playWith(player, moviePlayURL.value);
    return;
  }
  if (isSeries.value && !props.detail?.episodes?.length) {
    toast.error("还没有可播放的分集");
    return;
  }
  pendingPlayer.value = player;
}

function closePlayPicker() {
  pendingPlayer.value = null;
}

function playSelectedFile(playURL?: string) {
  const player = pendingPlayer.value;
  if (!player) return;
  if (playWith(player, playURL)) closePlayPicker();
}

async function focusTitle() {
  await nextTick();
  titleRef.value?.focus({ preventScroll: true });
}

function hideBrokenImage(event: Event) {
  (event.target as HTMLImageElement).hidden = true;
}
defineExpose({ focusTitle });
</script>

<template>
  <section class="work-detail" aria-labelledby="scrape-work-title">
    <AppButton class="work-detail__back" variant="secondary" @click="emit('close')">
      <SvgIcon name="arrow-left" :size="14" /> 返回海报墙
    </AppButton>
    <header class="work-hero">
      <div class="work-hero__banner" aria-hidden="true">
        <div class="work-hero__backdrop">
          <img v-if="detail?.backdrop_url" :key="detail.backdrop_url" :src="detail.backdrop_url" alt="" @error="hideBrokenImage" />
        </div>
        <img v-if="detail?.logo_url" :key="detail.logo_url" :src="detail.logo_url" class="work-hero__logo" alt="" @error="hideBrokenImage" />
      </div>
      <div class="work-hero__body">
        <div class="work-hero__poster" aria-hidden="true">
          <img v-if="item.poster_url" :key="item.poster_url" :src="item.poster_url" alt="" @error="hideBrokenImage" />
          <span>{{ item.title.slice(0, 1) }}</span>
        </div>
        <div class="work-hero__summary">
          <h2 id="scrape-work-title" ref="titleRef" tabindex="-1">{{ item.title }}</h2>
          <div class="work-hero__metadata">
            <div class="work-hero__facts">
              <span v-if="detail?.rating" class="work-hero__score" :aria-label="`评分 ${detail.rating.toFixed(1)} 分，满分 10 分`">
                <SvgIcon name="hand-star" :size="16" /> {{ detail.rating.toFixed(1) }}
              </span>
              <span v-if="item.year">{{ item.year }}</span>
              <span>{{ mediaType }}</span>
              <span v-if="tvState">{{ tvState }}</span>
            </div>
            <ul v-if="tags.length" class="work-hero__tags" aria-label="作品标签">
              <li v-for="tag in tags" :key="tag">{{ tag }}</li>
            </ul>
          </div>
        </div>
        <div class="work-hero__actions">
          <div class="work-hero__manage" role="group" aria-label="刮削操作">
            <AppButton v-if="action" type="button" variant="primary" size="sm" :disabled="busy" @click="emit('action')">
              {{ action.label }}
            </AppButton>
            <AppButton type="button" variant="secondary" size="sm" :disabled="busy" @click="emit('match')">重新匹配</AppButton>
          </div>
          <span v-if="externalPlayers.length" class="work-hero__actions-sep" aria-hidden="true"></span>
          <div class="work-hero__players" role="group" aria-label="外部播放器">
            <button
              v-for="player in externalPlayers"
              :key="player.id"
              type="button"
              class="work-hero__player"
              :disabled="isSeries ? !detail?.episodes?.length : !moviePlayURL"
              :aria-label="isSeries ? `用 ${player.name} 选择分集播放` : moviePlayURL ? `用 ${player.name} 播放` : '没有可用的播放地址'"
              @click="handlePlayer(player)"
            >
              <span class="work-hero__player-tip" aria-hidden="true">{{ player.name }}</span>
              <img v-if="player.iconSrc" :src="player.iconSrc" alt="" class="work-hero__player-icon" />
              <SvgIcon v-else name="hand-play" :size="18" />
            </button>
          </div>
        </div>
      </div>
    </header>
    <div class="work-detail__body">
      <div class="work-story" :aria-busy="loading">
        <div v-if="loading && !detail" class="work-detail__loading"><BusySpinner :size="18" /> 读取作品资料…</div>
        <div v-if="error" class="work-story__error" role="status">
          <span>{{ error }}</span>
          <AppButton variant="secondary" size="sm" @click="emit('retry')">重试</AppButton>
        </div>
        <template v-if="detail">
          <section>
            <h3>简介</h3>
            <p class="work-story__plot">{{ detail.plot || "暂无简介" }}</p>
          </section>
          <section v-if="actors.length">
            <div class="work-actors__head">
              <h3>演职人员</h3>
              <AppButton
                v-if="actors.length > actorPreviewCount"
                type="button"
                variant="ghost"
                size="sm"
                aria-controls="scrape-work-actors"
                :aria-expanded="actorsExpanded"
                @click="actorsExpanded = !actorsExpanded"
              >{{ actorsExpanded ? "收起" : `查看全部 ${actors.length} 人` }}</AppButton>
            </div>
            <ul id="scrape-work-actors" class="work-actors">
              <li v-for="(actor, index) in visibleActors" :key="index" class="work-actors__person">
                <div class="work-actors__photo" aria-hidden="true">
                  <SvgIcon name="hand-user" :size="29" />
                  <img
                    v-if="actor.thumb_url"
                    :key="actor.thumb_url"
                    :src="actor.thumb_url"
                    alt=""
                    loading="lazy"
                    decoding="async"
                    referrerpolicy="no-referrer"
                    @error="hideBrokenImage"
                  />
                </div>
                <strong>{{ actor.name }}</strong>
                <small v-if="actor.role">{{ actor.role }}</small>
              </li>
            </ul>
          </section>
          <section v-if="detail.seasons?.length">
            <div class="work-episodes__head">
              <h3>分集</h3>
              <div class="work-episodes__season">
                <AppSelect
                  :model-value="detail.season != null ? String(detail.season) : ''"
                  :options="seasonOptions"
                  :disabled="loading"
                  aria-label="选择季度"
                  @update:model-value="selectSeason"
                />
              </div>
            </div>
            <ul class="work-episodes">
              <li v-for="episode in detail.episodes" :key="episode.number" class="work-episodes__row">
                <img v-if="episode.thumb_url" :src="episode.thumb_url" alt="" loading="lazy" @error="hideBrokenImage" />
                <span class="work-episodes__number">E{{ String(episode.number).padStart(2, "0") }}</span>
                <span>{{ episode.title || `第 ${episode.number} 集` }}</span>
                <small>{{ episode.scraped ? "已刮削" : "待刮削" }}</small>
              </li>
            </ul>
          </section>
        </template>
      </div>
      <aside class="work-info" aria-label="刮削信息">
        <div class="work-info__head">
          <h3>刮削信息</h3>
          <span class="work-info__status" :data-status="item.status">{{ statusLabel }}</span>
        </div>
        <div class="work-info__body">
          <dl class="work-info__list">
            <div>
              <dt>TMDB</dt>
              <dd>
                <a v-if="item.tmdb_id" :href="tmdbUrl" target="_blank" rel="noopener noreferrer">{{ item.tmdb_id }} ↗</a>
                <span v-else>—</span>
              </dd>
            </div>
            <div><dt>STRM 文件</dt><dd>{{ item.file_count || 0 }} 个</dd></div>
          </dl>
          <div>
            <div class="work-info__label">本地位置</div>
            <div class="work-info__path">{{ localPath }}</div>
          </div>
        </div>
      </aside>
    </div>

    <AppModal
      :open="Boolean(pendingPlayer)"
      :title="pendingPlayer ? `用 ${pendingPlayer.name} 选择${isSeries ? '分集' : '版本'}` : ''"
      size="account"
      @close="closePlayPicker"
    >
      <div v-if="isSeries" class="episode-picker">
        <div v-if="(detail?.seasons?.length ?? 0) > 1" class="episode-picker__season">
          <span>季度</span>
          <div class="episode-picker__season-select">
            <AppSelect
              :model-value="detail?.season != null ? String(detail.season) : ''"
              :options="seasonOptions"
              :disabled="loading"
              aria-label="选择季度"
              @update:model-value="selectSeason"
            />
          </div>
        </div>
        <div v-if="loading" class="episode-picker__hint"><BusySpinner :size="16" /> 读取分集…</div>
        <ul v-else-if="detail?.episodes?.length" class="episode-picker__list">
          <li v-for="episode in detail.episodes" :key="episode.number">
            <button
              type="button"
              class="episode-picker__item"
              :disabled="!resolvePlayURL(episode.play_url)"
              :title="episode.play_url ? `用 ${pendingPlayer?.name ?? ''} 播放本集` : '本集没有可用的 STRM 地址'"
              @click="playSelectedFile(episode.play_url)"
            >
              <span class="episode-picker__num">E{{ String(episode.number).padStart(2, "0") }}</span>
              <span class="episode-picker__title">{{ episode.title || `第 ${episode.number} 集` }}</span>
              <small>{{ episode.scraped ? "已刮削" : "待刮削" }}</small>
              <img v-if="pendingPlayer?.iconSrc" :src="pendingPlayer.iconSrc" alt="" class="episode-picker__icon" />
              <SvgIcon v-else name="hand-play" :size="14" />
            </button>
          </li>
        </ul>
        <div v-else class="episode-picker__hint">这个季度还没有分集。</div>
      </div>
      <ul v-else class="episode-picker__list">
        <li v-for="file in movieFiles" :key="file.name">
          <button type="button" class="episode-picker__item" :title="file.name" @click="playSelectedFile(file.play_url)">
            <span class="episode-picker__title">{{ file.name }}</span>
            <SvgIcon name="hand-play" :size="16" />
          </button>
        </li>
      </ul>
    </AppModal>
  </section>
</template>

<style scoped>
.work-detail { display: grid; gap: 12px; padding: 14px 16px 24px; }
.work-detail__back { justify-self: start; }
.work-hero { --poster-width: clamp(88px, 12vw, 156px); position: relative; container-type: inline-size; }
.work-hero__banner { position: relative; }
.work-hero__backdrop {
  position: relative;
  overflow: hidden;
  height: clamp(181px, 30vw, 380px);
  border-radius: var(--radius-md);
  background: var(--surface-sunken);
}
.work-hero__backdrop img:not([hidden]) { display: block; width: 100%; height: 100%; object-fit: cover; object-position: center 37%; }
.work-hero__backdrop:has(img:not([hidden]))::after {
  content: "";
  position: absolute;
  inset: auto 0 0;
  height: clamp(24px, 4vw, 52px);
  background: linear-gradient(transparent, #0c142208 50%, #0c14222e);
  pointer-events: none;
}
.work-hero__logo { position: absolute; top: clamp(13px, 2vw, 26px); left: clamp(13px, 2vw, 26px); max-width: min(47%, 290px); max-height: clamp(48px, 8vw, 88px); object-fit: contain; filter: drop-shadow(0 2px 5px #080c15b3); }
.work-hero__body {
  position: relative;
  display: grid;
  grid-template-columns: var(--poster-width) minmax(0, 1fr);
  grid-template-areas: "poster summary" "poster actions";
  gap: 10px clamp(13px, 2.5vw, 28px);
  margin-top: calc(var(--poster-width) * -.75);
  padding-inline: clamp(6px, 2vw, 24px);
}
.work-hero__poster { grid-area: poster; align-self: end; display: grid; place-items: center; aspect-ratio: 2 / 3; overflow: hidden; border-radius: var(--radius-md); background: var(--surface-sunken); box-shadow: 0 0 0 3px var(--surface), 0 12px 24px #0f172a2e; }
.work-hero__poster > * { grid-area: 1 / 1; }
.work-hero__poster img:not([hidden]) { width: 100%; height: 100%; object-fit: cover; }
.work-hero__poster span { color: var(--text-muted); font-size: 30px; font-weight: 750; }
.work-hero__poster img:not([hidden]) + span { display: none; }
.work-hero__summary { grid-area: summary; display: grid; align-content: start; gap: 6px; min-width: 0; padding-top: calc(var(--poster-width) * .75 + 4px); }
.work-hero__summary h2 { min-width: 0; margin: 0; color: var(--text); font-size: clamp(23px, 3.4vw, 44px); font-weight: 750; line-height: 1.14; overflow-wrap: anywhere; }
.work-hero__metadata { display: flex; flex-wrap: wrap; align-items: center; gap: 6px 12px; min-width: 0; }
.work-hero__facts { display: flex; flex-wrap: wrap; color: var(--text-muted); gap: 5px 10px; align-items: center; font-size: 13px; }
.work-hero__facts > span + span::before { content: "·"; margin-right: 10px; }
.work-hero__score { display: inline-flex; align-items: center; gap: 3px; color: color-mix(in srgb, var(--warning) 70%, var(--text)); font-weight: 700; font-variant-numeric: tabular-nums; }
.work-hero__score svg { color: var(--warning); }
.work-hero__tags { display: flex; flex-wrap: wrap; gap: 5px 7px; list-style: none; margin: 0; padding: 0; }
.work-hero__tags li { padding: 3px 9px; border: 1px solid var(--border); border-radius: 999px; font-size: 11px; background: var(--surface-sunken); color: var(--text-muted); overflow-wrap: anywhere; }
.work-hero__actions, .work-hero__players, .work-hero__manage { display: flex; flex-wrap: wrap; align-items: center; gap: 7px; }
.work-hero__actions { grid-area: actions; align-self: end; gap: 8px 14px; }
.work-hero__actions-sep { flex: 0 0 auto; width: 1px; height: 22px; margin: 0 2px; background: var(--border); }
.work-hero__player {
  position: relative;
  display: grid;
  place-items: center;
  width: 38px;
  height: 38px;
  padding: 0;
  border: 0;
  border-radius: 50%;
  background: transparent;
  color: var(--brand);
  cursor: pointer;
  transition: transform .15s ease, opacity .15s ease;
}
.work-hero__player:hover:not(:disabled) { transform: scale(1.06); }
.work-hero__player:disabled { opacity: .4; cursor: not-allowed; }
.work-hero__player-icon { display: block; width: 26px; height: 26px; object-fit: contain; }
.work-hero__player-tip {
  position: absolute;
  left: 50%;
  bottom: calc(100% + 9px);
  z-index: 30;
  padding: 6px 10px;
  border-radius: var(--radius-sm);
  background: rgba(15, 23, 42, .92);
  color: #fff;
  font-size: 12px;
  line-height: 1.2;
  white-space: nowrap;
  opacity: 0;
  pointer-events: none;
  transform: translate(-50%, 4px);
  transition: opacity .15s ease, transform .15s ease;
}
.work-hero__player-tip::after {
  content: "";
  position: absolute;
  top: 100%;
  left: 50%;
  transform: translateX(-50%);
  border: 5px solid transparent;
  border-top-color: rgba(15, 23, 42, .92);
}
.work-hero__player:hover .work-hero__player-tip,
.work-hero__player:focus-visible .work-hero__player-tip {
  opacity: 1;
  transform: translate(-50%, 0);
}

.episode-picker { display: flex; flex-direction: column; gap: 12px; }
.episode-picker__season { display: flex; align-items: center; gap: 10px; color: var(--text-muted); font-size: 12px; }
.episode-picker__season-select { width: 190px; }
.episode-picker__hint { display: flex; align-items: center; justify-content: center; gap: 8px; padding: 18px 0; color: var(--text-muted); font-size: 12.5px; }
.episode-picker__list { display: flex; flex-direction: column; gap: 2px; max-height: min(56vh, 460px); margin: 0; padding: 0; overflow: auto; list-style: none; }
.episode-picker__item { display: flex; align-items: center; gap: 10px; width: 100%; padding: 8px 10px; border: 0; border-radius: 8px; background: transparent; color: var(--text); font-size: 13px; text-align: left; cursor: pointer; }
.episode-picker__item:hover:not(:disabled) { background: var(--surface-sunken); }
.episode-picker__item:disabled { opacity: .45; cursor: not-allowed; }
.episode-picker__num { min-width: 44px; color: var(--brand); font-weight: 700; font-variant-numeric: tabular-nums; }
.episode-picker__title { flex: 1; min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.episode-picker__item small { color: var(--text-muted); white-space: nowrap; }
.episode-picker__icon { display: block; width: 16px; height: 16px; object-fit: contain; }
.work-detail__body { display: grid; grid-template-columns: minmax(0, 1fr) minmax(190px, 28%); gap: clamp(18px, 3vw, 36px); padding: 12px clamp(6px, 2vw, 24px) 4px; }
.work-story { display: grid; align-content: start; gap: 22px; min-width: 0; }
.work-story h3 { margin: 0 0 10px; font-size: 16px; }
.work-story__plot { line-height: 1.75; margin: 0; color: var(--text-secondary, var(--text-muted)); white-space: pre-line; max-width: none; }
.work-actors__head { display: flex; align-items: center; justify-content: space-between; gap: 8px; min-height: 27px; margin-bottom: 10px; }
.work-story .work-actors__head h3 { margin: 0; }
.work-actors, .work-episodes { padding: 0; margin: 0; list-style: none; }
.work-actors { display: grid; grid-template-columns: repeat(auto-fill, minmax(82px, 1fr)); gap: 14px 10px; }
.work-actors__person { display: flex; flex-direction: column; align-items: center; gap: 4px; text-align: center; overflow-wrap: anywhere; }
.work-actors__photo { display: grid; place-items: center; width: 56px; height: 56px; overflow: hidden; border-radius: 50%; background: var(--surface-sunken); }
.work-actors__photo > * { grid-area: 1 / 1; }
.work-actors__photo img:not([hidden]) { display: block; width: 100%; height: 100%; object-fit: cover; object-position: center 33%; background: var(--surface-sunken); }
.work-actors small, .work-episodes small { color: var(--text-muted); }
.work-episodes__head, .work-episodes__row, .work-story__error, .work-detail__loading { display: flex; align-items: center; gap: 10px; }
.work-episodes__head { justify-content: space-between; }
.work-episodes__season { width: 180px; flex: 0 0 auto; }
.work-episodes__row { border-bottom: 1px solid var(--border-soft); min-height: 40px; padding-block: 6px; }
.work-episodes__row img { width: 66px; aspect-ratio: 16 / 9; object-fit: cover; border-radius: var(--radius-sm); }
.work-episodes__row small { white-space: nowrap; margin-left: auto; }
.work-episodes__number { color: var(--brand); font-weight: 700; font-variant-numeric: tabular-nums; }
.work-info {
  min-width: 0;
  padding-left: clamp(14px, 2vw, 24px);
  border-left: 1px solid var(--border-soft);
}
.work-info__head { display: flex; align-items: center; justify-content: space-between; gap: 10px; padding: 0 0 14px; }
.work-info__head h3 { margin: 0; font-size: 15px; }
.work-info__status { display: inline-flex; align-items: center; gap: 5px; padding: 3px 8px; border-radius: 999px; background: var(--surface-sunken); color: var(--text-muted); font-size: 12px; font-weight: 600; white-space: nowrap; }
.work-info__status::before { content: ""; width: 5px; height: 5px; border-radius: 50%; background: currentColor; }
.work-info__status[data-status="doubt"] { background: color-mix(in srgb, var(--warning) 14%, var(--surface)); color: var(--warning); }
.work-info__status[data-status="miss"] { background: color-mix(in srgb, var(--danger) 14%, var(--surface)); color: var(--danger); }
.work-info__body { display: flex; flex-direction: column; gap: 16px; }
.work-info__list { display: flex; flex-direction: column; gap: 10px; margin: 0; }
.work-info__list > div { display: flex; align-items: center; justify-content: space-between; gap: 12px; min-height: 24px; }
.work-info__list dt { flex: 0 0 auto; color: var(--text-muted); font-size: 13.5px; }
.work-info__list dd { margin: 0; color: var(--text); font-size: 13.5px; text-align: right; overflow-wrap: anywhere; }
.work-info__list a { color: var(--text); text-decoration: underline; text-decoration-color: var(--border); text-underline-offset: 2px; }
.work-info__list a:hover { color: var(--brand); text-decoration-color: currentColor; }
.work-info__label { margin-bottom: 8px; color: var(--text-muted); font-size: 13.5px; }
.work-info__path { padding: 10px 12px; border: 1px solid var(--border-soft); border-radius: var(--radius-sm); background: var(--surface-sunken); color: var(--text-muted); font-size: 13.5px; line-height: 1.7; overflow-wrap: anywhere; }
.work-detail__loading, .work-story__error { color: var(--text-muted); }
@container (max-width: 620px) {
  .work-hero__body { grid-template-areas: "poster summary" "actions actions"; row-gap: 14px; }
  .work-hero__poster { align-self: start; }
  .work-hero__facts > span + span::before { content: none; }
}
@media (max-width: 720px) {
  .work-hero__actions-sep { display: none; }
  .work-detail__body { grid-template-columns: 1fr; }
  .work-info { padding: 15px 0 0; border-left: 0; border-top: 1px solid var(--border-soft); }
}
</style>
