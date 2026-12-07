<script setup lang="ts">
// 增强工具卡片的公共外壳。
type ToolCardTag = {
  label: string;
  variant?: "default" | "warn";
};

withDefaults(defineProps<{
  enabled: boolean;
  name: string;
  driver: string;
  logoSrc?: string;
  logoAlt?: string;
  logoText?: string;
  // 带留白的品牌 Logo 可用 contain 避免裁切。
  logoFit?: "cover" | "contain";
  tags?: ToolCardTag[];
  statValue?: string | number;
  statLabel?: string;
  compactStat?: boolean;
  // 重点卡：加宽左侧 logo 栏，不改变右侧内容结构。
  feature?: boolean;
}>(), {
  logoSrc: "",
  logoAlt: "",
  logoText: "",
  logoFit: "cover",
  tags: () => [],
  statValue: "",
  statLabel: "",
  compactStat: false,
  feature: false,
});

</script>

<template>
  <article class="tool-card" :class="{ 'tool-card--feature': feature }">
    <div class="tool-card__rail">
      <slot name="logo">
        <img
          v-if="logoSrc"
          class="tool-card__logo"
          :src="logoSrc"
          :alt="logoAlt || name"
          :style="{ objectFit: logoFit }"
        />
        <div v-else-if="logoText" class="tool-card__logo tool-card__logo--text" aria-hidden="true">{{ logoText }}</div>
      </slot>
    </div>

    <div class="tool-card__main">
      <div class="tool-card__head">
        <div class="tool-card__meta">
          <h3 class="tool-card__name">
            {{ name }}
            <span
              v-for="tag in tags"
              :key="`${name}-${tag.label}`"
              class="tool-card__tag"
              :class="{ 'tool-card__tag--warn': tag.variant === 'warn' }"
            >
              {{ tag.label }}
            </span>
          </h3>
          <p class="tool-card__driver">{{ driver }}</p>
        </div>

        <slot name="toggle" />
      </div>

      <div class="tool-card__desc">
        <slot />
      </div>

      <div class="tool-card__row">
        <div class="tool-card__stat" :class="{ 'tool-card__stat--compact': compactStat }">
          <span class="tool-card__num">{{ statValue }}</span>
          <span v-if="statLabel" class="tool-card__label">{{ statLabel }}</span>
        </div>
        <div class="tool-card__actions">
          <slot name="actions" />
        </div>
      </div>
    </div>
  </article>
</template>

<style scoped>
.tool-card {
  position: relative;
  min-width: 0;
  display: grid;
  grid-template-columns: 54px minmax(0, 1fr);
  background: var(--surface);
  border: 1px solid var(--border);
  border-radius: var(--radius-card);
  overflow: hidden;
  box-shadow: 0 1px 2px rgba(15, 23, 42, 0.03);
  transition: var(--transition);
}

.tool-card:hover {
  border-color: color-mix(in srgb, var(--brand) 24%, var(--border));
  box-shadow: var(--shadow-card);
}

.tool-card__rail {
  display: flex;
  justify-content: center;
  align-items: flex-start;
  padding-top: 12px;
  background: var(--surface-sunken);
  border-right: 1px dashed color-mix(in srgb, var(--border) 72%, var(--text-muted) 28%);
}

.tool-card__logo {
  width: 30px;
  height: 30px;
  border-radius: var(--radius-sm);
  flex-shrink: 0;
  object-fit: cover;
}

.tool-card__logo--text {
  display: grid;
  place-items: center;
  color: #fff;
  font-size: 12px;
  font-weight: 700;
  letter-spacing: -0.3px;
  background: linear-gradient(145deg, #7167e8, #3f8eea);
}

.tool-card__main {
  display: flex;
  flex-direction: column;
  min-width: 0;
  padding: 12px 13px;
}

.tool-card__head {
  display: flex;
  align-items: flex-start;
  gap: 8px;
  min-width: 0;
}

.tool-card__meta {
  flex: 1;
  min-width: 0;
}

.tool-card__name {
  margin: 0;
  font-size: 13px;
  font-weight: 650;
  display: flex;
  align-items: center;
  gap: 6px;
  flex-wrap: wrap;
  line-height: 1.35;
  color: var(--text);
}

.tool-card__tag {
  font-size: 9px;
  font-weight: 600;
  padding: 1px 6px;
  border-radius: var(--radius-pill);
  background: var(--info-soft);
  color: var(--info);
}

.tool-card__tag--warn {
  background: color-mix(in srgb, var(--warning) 14%, var(--surface));
  color: #b45309;
}

.tool-card__driver {
  margin: 3px 0 0;
  font-size: 10.5px;
  line-height: 1.4;
  color: var(--text-muted);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.tool-card__desc {
  display: -webkit-box;
  flex: 0 0 36px;
  height: 36px;
  margin: 8px 0 0;
  overflow: hidden;
  -webkit-box-orient: vertical;
  -webkit-line-clamp: 2;
  font-size: 11.5px;
  line-height: 18px;
  color: var(--text-regular);
}

.tool-card__desc :deep(code) {
  background: var(--surface-sunken);
  border: 1px solid var(--border-soft);
  border-radius: var(--radius-xs);
  padding: 1px 5px;
  font-size: 11px;
}

.tool-card__row {
  display: flex;
  align-items: flex-end;
  justify-content: space-between;
  gap: 8px;
  min-width: 0;
  margin-top: auto;
  padding-top: 10px;
}

.tool-card__stat {
  display: flex;
  align-items: baseline;
  min-width: 0;
  gap: 5px;
}

.tool-card__stat--compact {
  min-width: 0;
}

.tool-card__stat--compact .tool-card__num {
  max-width: 120px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.tool-card__num {
  font-size: 14px;
  font-weight: 700;
  color: var(--text);
  font-variant-numeric: tabular-nums;
}

.tool-card__label {
  font-size: 9.5px;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
  color: var(--text-muted);
}

.tool-card__actions {
  display: flex;
  align-items: center;
  flex: 0 0 auto;
  gap: 8px;
}

.tool-card--feature {
  grid-template-columns: 54px minmax(0, 1fr);
  min-height: 154px;
}

.tool-card--feature .tool-card__rail {
  padding-top: 16px;
}

.tool-card--feature .tool-card__logo {
  width: 42px;
  height: 42px;
  border-radius: var(--radius-md);
}

.tool-card--feature .tool-card__logo--text {
  font-size: 16px;
}

.tool-card--feature .tool-card__main {
  padding: 15px 18px;
}

.tool-card--feature .tool-card__name {
  font-size: 17px;
}

.tool-card--feature .tool-card__driver {
  font-size: 11.5px;
  margin-top: 4px;
}

.tool-card--feature .tool-card__desc {
  flex: 0 0 auto;
  height: auto;
  max-width: 68ch;
  margin-top: 9px;
  font-size: 13px;
  line-height: 19px;
}

.tool-card--feature .tool-card__row {
  padding-top: 12px;
}

.tool-card--feature .tool-card__num {
  font-size: 20px;
}

.tool-card--feature .tool-card__label {
  font-size: 10.5px;
}

@media (max-width: 720px) {
  .tool-card--feature .tool-card__logo {
    width: 34px;
    height: 34px;
  }

  .tool-card--feature .tool-card__main {
    padding: 13px 14px;
  }
}
</style>
