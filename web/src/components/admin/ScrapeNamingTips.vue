<template>
  <div class="scrape-naming-panel">
    <div class="scrape-naming-panel__title">刮削小提示</div>
    <p class="scrape-naming-panel__lead">
      这里是辅助刮削，识别能力有限。若库里的命名比较杂乱，可能会出现漏刮或认不准；把目录和文件名整理得清楚一些，成功率会高很多。
    </p>
    <div class="scrape-naming-panel__subtitle">可以参考这样命名</div>
    <ul class="scrape-naming-panel__list">
      <li>电影目录：<code>片名 (年份)</code></li>
      <li>剧集目录：<code>剧名 (年份)</code>，集文件用 <code>SxxExx</code></li>
      <li>发布组、分辨率等信息，尽量别塞进作品目录名里</li>
      <li>已经比较乱的库，先稍微整理一下再刮，会轻松不少</li>
    </ul>
  </div>
</template>

<style scoped>
.scrape-naming-panel {
  padding: 12px 14px;
  max-width: 360px;
}
.scrape-naming-panel__title {
  margin-bottom: 6px;
  color: var(--text);
  font-size: 13px;
  font-weight: 700;
}
.scrape-naming-panel__subtitle {
  margin: 10px 0 6px;
  color: var(--text);
  font-size: 12px;
  font-weight: 700;
}
.scrape-naming-panel__lead {
  margin: 0;
  color: var(--text-muted);
  font-size: 12px;
  line-height: 1.55;
}
.scrape-naming-panel__list {
  margin: 0;
  padding-left: 1.1em;
  color: var(--text);
  font-size: 12px;
  line-height: 1.65;
}
.scrape-naming-panel__list code {
  padding: 1px 5px;
  border-radius: 4px;
  background: var(--border-soft);
  font-size: 11px;
}
</style>
