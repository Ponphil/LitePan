<script setup lang="ts">
import { ref } from "vue";
import { getApiErrorMessage } from "@/api/client";
import { searchMediaOrganizeTmdb, type MediaOrganizeTmdbSearchHit } from "@/api/mediaOrganize";
import AppButton from "@/components/base/AppButton.vue";
import AppInput from "@/components/base/AppInput.vue";
import AppSelect from "@/components/base/AppSelect.vue";
import { toast } from "@/composables/useToast";
import { hitId, hitKey, hitMediaType, hitPosterURL, hitTitle, hitTypeLabel, hitYear } from "@/utils/tmdbHit";

const props = defineProps<{ mode: "organize" | "scrape"; initialQuery: string }>();
const emit = defineEmits<{ preview: [hit: MediaOrganizeTmdbSearchHit] }>();
const selected = defineModel<MediaOrganizeTmdbSearchHit | null>({ required: true });
const mediaType = defineModel<"movie" | "tv" | "auto">("mediaType", { required: true });

const isScrape = props.mode === "scrape";
const prefix = props.mode + "-match";
const typeOptions = [
  { value: "movie", label: "电影" },
  { value: "tv", label: "剧集" },
];
if (isScrape) typeOptions.unshift({ value: "auto", label: "全部" });

const query = ref(props.initialQuery);
const searching = ref(false);
const candidates = ref<MediaOrganizeTmdbSearchHit[]>([]);

async function search() {
  if (searching.value) return;
  const q = query.value.trim();
  if (!q) {
    toast.error("请输入片名或 TMDB ID");
    return;
  }
  searching.value = true;
  try {
    const results = await searchMediaOrganizeTmdb({ query: q, media_type: mediaType.value });
    candidates.value = Array.isArray(results) ? results.slice(0, 20) : [];
    selected.value = candidates.value[0] ?? null;
    if (!candidates.value.length) {
      toast.error(isScrape ? "没有找到候选" : "没有找到候选，可尝试切换类型或直接输入 TMDB ID");
    }
  } catch (e) {
    toast.error(getApiErrorMessage(e, "搜索失败"));
  } finally {
    searching.value = false;
  }
}

function onPosterClick(hit: MediaOrganizeTmdbSearchHit, event: MouseEvent) {
  if (!isScrape || !hitPosterURL(hit)) return;
  event.stopPropagation();
  emit("preview", hit);
}
</script>

<template>
  <div :class="prefix + '__row'">
    <div :class="prefix + '__type'">
      <AppSelect v-model="mediaType" :options="typeOptions" />
    </div>
    <div :class="prefix + '__query'">
      <AppInput v-model="query" placeholder="片名或 TMDB ID" @keydown.enter.prevent="search" />
    </div>
    <AppButton type="button" variant="secondary" :disabled="searching" @click="search">
      {{ searching ? "搜索中…" : "搜索" }}
    </AppButton>
  </div>
  <div :class="prefix + '__grid'">
    <button
      v-for="hit in candidates"
      :key="hitKey(hit)"
      type="button"
      :class="[prefix + '__card', { [prefix + '__card--active']: selected && hitKey(selected) === hitKey(hit) }]"
      @click="selected = hit"
    >
      <div
        :class="[prefix + '__card-poster', { 'scrape-match__card-poster--zoomable': isScrape && hitPosterURL(hit) }]"
        :title="isScrape && hitPosterURL(hit) ? '点击放大' : undefined"
        @click="onPosterClick(hit, $event)"
      >
        <img v-if="hitPosterURL(hit)" :src="hitPosterURL(hit)" :alt="hitTitle(hit)" loading="lazy" />
        <span v-else :class="prefix + '__card-ph'">无图</span>
      </div>
      <div :class="prefix + '__card-body'">
        <div :class="prefix + '__card-title'" :title="hitTitle(hit)">{{ hitTitle(hit) }}</div>
        <div :class="prefix + '__card-sub'">
          <span :class="prefix + '__hit-type'" :data-type="hitMediaType(hit)">{{ hitTypeLabel(hit) }}</span>
          <span v-if="hitYear(hit)">{{ hitYear(hit) }}</span>
          <span :class="prefix + '__card-id'">TMDB {{ hitId(hit) }}</span>
        </div>
      </div>
    </button>
    <p v-if="!candidates.length && !searching" :class="prefix + '__empty'">
      填写片名或 TMDB ID 后点击「搜索」，可凭海报和类型选择
    </p>
  </div>
</template>

<style scoped>
.organize-match__row,
.scrape-match__row {
  display: flex;
  align-items: center;
  gap: 8px;
  min-width: 0;
}

.organize-match__row {
  margin-bottom: 12px;
}

.organize-match__type,
.scrape-match__type {
  width: 96px;
  flex: 0 0 96px;
}

.organize-match__query,
.scrape-match__query {
  flex: 1 1 auto;
  min-width: 0;
}

.organize-match__grid,
.scrape-match__grid {
  display: grid;
}

.organize-match__grid {
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 8px;
  max-height: 300px;
  overflow-y: auto;
}

.scrape-match__grid {
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: 10px;
  max-height: calc(3 * 116px + 2 * 10px);
  overflow: auto;
  padding: 2px;
}

.organize-match__card,
.scrape-match__card {
  display: flex;
  gap: 10px;
  padding: 8px;
  cursor: pointer;
  text-align: left;
}

.organize-match__card {
  border: 1px solid var(--border-soft);
  border-radius: var(--radius-control);
  background: var(--surface-sunken);
  transition: border-color 0.15s;
}

.scrape-match__card {
  flex-direction: row;
  align-items: center;
  border-radius: var(--radius-sm);
  border: 1px solid var(--border);
  background: var(--surface);
  color: var(--text);
  overflow: hidden;
  min-width: 0;
  min-height: 0;
  height: 116px;
  box-sizing: border-box;
}

.scrape-match__card:hover {
  border-color: var(--tab-active-border);
}

.organize-match__card--active,
.scrape-match__card--active {
  border-color: var(--brand);
}

.scrape-match__card--active {
  background: var(--tab-active-bg);
  box-shadow: none;
}

.organize-match__card-poster,
.scrape-match__card-poster {
  border-radius: var(--radius-xs);
  overflow: hidden;
}

.organize-match__card-poster {
  width: 52px;
  height: 74px;
  flex: none;
  background: color-mix(in srgb, var(--brand) 12%, var(--surface));
  display: flex;
  align-items: center;
  justify-content: center;
}

.scrape-match__card-poster {
  width: 66px;
  flex: 0 0 66px;
  height: 99px;
  background: var(--surface-sunken);
}

.organize-match__card-poster img,
.scrape-match__card-poster img {
  width: 100%;
  height: 100%;
  object-fit: cover;
}

.scrape-match__card-poster img {
  display: block;
}

.organize-match__card-ph,
.scrape-match__card-ph {
  font-size: 10px;
  color: var(--text-muted);
}

.scrape-match__card-ph {
  width: 100%;
  height: 100%;
  display: grid;
  place-items: center;
}

.organize-match__card-body,
.scrape-match__card-body {
  min-width: 0;
  display: flex;
  flex-direction: column;
  gap: 4px;
}

.scrape-match__card-body {
  padding: 0;
  justify-content: center;
  min-height: 0;
  flex: 1 1 auto;
}

.organize-match__card-title,
.scrape-match__card-title {
  color: var(--text);
  overflow: hidden;
}

.organize-match__card-title {
  font-size: 13px;
  font-weight: 600;
  line-height: 1.3;
  display: -webkit-box;
  -webkit-line-clamp: 2;
  -webkit-box-orient: vertical;
}

.scrape-match__card-title {
  font-size: 12px;
  font-weight: 700;
  white-space: nowrap;
  text-overflow: ellipsis;
  line-height: 1.2;
}

.organize-match__card-sub,
.scrape-match__card-sub {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  font-size: 11px;
  color: var(--text-muted);
}

.organize-match__card-sub {
  gap: 5px;
}

.scrape-match__card-sub {
  gap: 4px 6px;
  min-width: 0;
}

.organize-match__hit-type,
.scrape-match__hit-type {
  padding: 1px 6px;
  border-radius: var(--radius-pill);
  font-weight: 700;
}

.organize-match__hit-type {
  font-size: 10px;
}

.scrape-match__hit-type {
  display: inline-flex;
  align-items: center;
  font-size: 11px;
  background: var(--surface-sunken);
  color: var(--text-regular);
}

.organize-match__hit-type[data-type="tv"] {
  background: color-mix(in srgb, #8b5cf6 15%, var(--surface));
  color: #8b5cf6;
}

.scrape-match__hit-type[data-type="tv"] {
  background: color-mix(in srgb, var(--brand) 18%, var(--surface));
  color: var(--brand-strong);
}

.organize-match__hit-type[data-type="movie"] {
  background: color-mix(in srgb, var(--brand) 15%, var(--surface));
  color: var(--brand);
}

.scrape-match__hit-type[data-type="movie"] {
  background: color-mix(in srgb, var(--warning) 22%, var(--surface));
  color: color-mix(in srgb, var(--warning) 72%, var(--text));
}

.organize-match__card-id,
.scrape-match__card-id {
  color: var(--text-muted);
}

.scrape-match__card-id {
  font-variant-numeric: tabular-nums;
}

.organize-match__empty,
.scrape-match__empty {
  grid-column: 1 / -1;
  text-align: center;
  color: var(--text-muted);
}

.organize-match__empty {
  margin: 0;
  padding: 24px 0;
  font-size: 12px;
}

.scrape-match__empty {
  margin: 16px 0;
  font-size: 13px;
}

.scrape-match__card-poster--zoomable {
  cursor: zoom-in;
}

.scrape-match__card-poster--zoomable:hover {
  outline: 2px solid var(--brand);
  outline-offset: 1px;
}

@media (max-width: 560px) {
  .scrape-match__grid {
    grid-template-columns: repeat(2, minmax(0, 1fr));
    max-height: calc(4 * 116px + 3 * 10px);
  }
  .scrape-match__type {
    width: 84px;
    flex-basis: 84px;
  }
}
</style>
