// 启动前端后传入其 URL；测试环境需提供 playwright-core 和 Chrome。
const assert = require("node:assert/strict");
const { chromium } = require("playwright-core");

async function checkGuestRedirect(browser, origin) {
  const page = await browser.newPage();
  let checks = 0;
  await page.route(`${origin}/api/auth/status`, (route) => {
    checks++;
    return route.fulfill({ json: { success: true, data: { is_admin: false, public_index_enabled: false } } });
  });
  for (const path of ["/admin?page=tasks", "/", "/login"]) {
    checks = 0;
    await page.goto(origin + path);
    await page.locator("#login-username").waitFor();
    assert.equal(checks, 1, path);
    assert.equal(new URL(page.url()).searchParams.get("redirect"), path === "/login" ? null : path);
  }
  await page.close();
}

async function checkThemeUpgrade(page) {
  await page.evaluate(() => {
    localStorage.setItem("litepan_skin", "brutal");
    localStorage.setItem("litepan_theme", "dark");
  });
  await page.emulateMedia({ colorScheme: "light" });
  await page.reload();
  const toggle = page.getByRole("button", { name: /点击切换主题/ });
  await toggle.waitFor();
  assert.equal(await page.locator("html").getAttribute("data-skin"), null);
  assert.equal(await page.locator("html").getAttribute("data-theme"), "dark");
  await toggle.click();
  assert.equal(await page.evaluate(() => localStorage.getItem("litepan_theme")), "auto");
  await page.locator('html[data-theme="light"]').waitFor();
  await page.emulateMedia({ colorScheme: "dark" });
  await page.locator('html[data-theme="dark"]').waitFor();
  await toggle.click();
  assert.equal(await page.locator("html").getAttribute("data-theme"), "light");
}

async function checkOverview(page, origin) {
  const url = origin + "/api/admin/overview";
  const now = Date.now();
  const overview = {
    accounts: [
      { id: 1, name: "主库", is_default: true, is_active: true, config: '{"download_mode":"redirect"}' },
      { id: 2, name: "备用", is_default: false, is_active: true, auth_status: "cooldown", config: '{"download_mode":"proxy"}' },
      ...Array.from({ length: 6 }, (_, i) => ({ id: i + 3, name: `媒体库 ${i + 1}`, is_active: true, config: "{}" })),
    ],
    cache_stats: { total_keys: 10, hit_rate: 75 },
    cache_retention_stats: { total: 2, running: 1, paused: 1 },
    cache_retention_tasks: [{ status: "running", last_refresh: new Date(now) }, { status: "paused" }],
    log_stats: { total: 24, by_level: { INFO: 24 }, by_module: { system: 24 },
      hourly: Array.from({ length: 24 }, (_, i) => ({ start: new Date(now - (24 - i) * 3600000), total: 1, errors: 0 })) },
    strm_tasks: [
      { id: 1, name: "已完成", status: "active", last_scan: new Date(now), last_scan_status: "ok",
        generated_count: 12, updated_count: 3, removed_count: 0, scan_mode: "incremental_missing", next_run_at: new Date(now + 3600000) },
      { id: 2, name: "同步电影", status: "running", is_scanning: true, scan_phase: "syncing_metadata", metadata_total: 120, metadata_done: 40 },
      { id: 3, name: "同步剧集", status: "active", last_scan: new Date(now - 3600000), last_scan_status: "partial" },
    ],
    automation_count: 2, automation_enabled: 1,
    last_automation: { id: 1, name: "最近整理", last_run_status: "success", last_run_at: new Date(now) },
    next_automation: { id: 2, name: "每日入库", next_run_at: new Date(now + 3600000) },
    organize_tasks: [
      { task_name: "电影归位", last_run_at: new Date(now), last_run_result: { moved: 7, failed: 1 } },
      { task_name: "剧集", last_run_at: new Date(now - 60000), last_run_result: { moved: 2 } },
      { task_name: "已停止", last_run_result: { stopped: true } },
      { task_name: "尚未启动" },
    ],
    notifications: [], unread_count: 0,
  };
  const tasks = origin + "/api/admin/strm/tasks";
  await page.route(tasks, route => route.fulfill({ json: { success: true, data: overview.strm_tasks } }));
  const refresh = () => page.getByRole("button", { name: "刷新运行概况" }).click();
  overview.accounts.reverse();
  await page.route(url, route => route.fulfill({ json: { success: true, data: overview } }));
  await page.goto(origin + "/admin?page=dashboard");
  await page.locator(".headline").waitFor();
  assert.match(await page.locator(".headline").innerText(), /认证冷却中/);
  await page.locator(".drive").nth(7).waitFor();
  assert.equal(await page.locator(".prime .drive-name").innerText(), "主库");
  assert.equal(await page.locator(".ticket .number").first().innerText(), "02");
  const positions = await page.locator(".drive").evaluateAll(nodes => nodes.map(el => el.getBoundingClientRect().top));
  assert.equal(positions.length, 8);
  assert.equal(new Set(positions).size, 1, "八个账号应同排");
  assert.equal(await page.locator(".mode-nav").count(), 0);
  assert.equal(await page.locator(".accounts").evaluate(el => el.scrollWidth === el.clientWidth), true);
  assert.equal(await page.locator(".prime .drive-mode").textContent(), "302 直链");
  assert.equal(await page.locator(".drive.s-cooldown .drive-mode").textContent(), "本机代理");
  assert.deepEqual(await page.locator(".wrap h2, .signals h3").allTextContents(),
    ["存储账号", "缓存概况", "日志统计近 24 小时", "STRM 任务", "自动扫描计划", "任务动态"]);
  assert.match(await page.locator(".strm-overview .scan").innerText(), /同步电影/);
  assert.equal(await page.locator(".strm-overview progress").getAttribute("value"), "40");
  assert.match(await page.locator(".timeline").innerText(), /补缺/);
  const bars = await page.locator(".signals .bar").evaluateAll(nodes => nodes.map(el => el.getBoundingClientRect().top));
  assert.equal(bars.length, 2);
  assert.equal(bars[0], bars[1], "缓存和日志的分布条应对齐");
  assert.deepEqual(await page.locator(".run-title strong").allTextContents(), ["缓存任务", "目录整理", "自动联动"]);
  assert.equal(await page.locator(".run.cache .segments .on").count(), 1);
  assert.match(await page.locator(".activity .heading").innerText(), /共 8 个任务/);
  assert.equal(await page.locator(".automation .segments .on").count(), 1);
  assert.match(await page.locator(".run.automation").innerText(), /执行成功[\s\S]*已启用 1[\s\S]*已暂停 1/);
  assert.equal(await page.locator(".automation .run-title").getAttribute("title"), "最近整理");
  assert.equal(await page.locator(".next-rule").getAttribute("title"), "每日入库");
  assert.equal(await page.locator(".organize .segments i").count(), 4);
  assert.deepEqual(await page.locator(".organize .run-stats > span:not(.segments)").allTextContents(),
    ["已完成 1", "失败 1", "已停止 1", "未执行 1"]);
  assert.equal(await page.locator(".note").count(), 0);
  await page.locator(".chart svg").press("ArrowLeft");
  assert.match(await page.locator(".chart .tip").innerText(), /日志 1/);
  async function checkStatic(selector) {
    const item = page.locator(selector).first();
    assert.equal(await item.evaluate(el => el.matches('button,a,[role="button"]') || getComputedStyle(el).cursor === "pointer"), false, selector);
    await item.click();
    assert.equal(await page.getByRole("dialog").count(), 0, selector);
  }
  for (const selector of [".headline", ".prime", ".ticket", ".scan", ".run.cache", ".run.organize", ".run.automation"]) {
    await checkStatic(selector);
  }
  overview.accounts.push(...Array.from({ length: 12 }, (_, i) => ({ id: i + 9, name: `归档 ${i}`, is_active: true, config: "{}" })));
  overview.strm_tasks.splice(1, 1);
  await refresh();
  await page.locator(".expand").click();
  assert.equal(await page.locator(".drive").count(), 20);
  assert.equal(await page.locator(".prime").count(), 1);
  assert.match(await page.locator(".scan").innerText(), /部分失败/);
  await page.locator(".expand").click();
  assert.equal(await page.locator(".drive").count(), 8);
  overview.accounts = overview.accounts.filter(a => a.is_default);
  overview.strm_tasks.splice(1);
  delete overview.next_automation;
  overview.notifications.push({ id: 1, title: "测试通知", level: "warning", message: "扫描提示", is_read: false, created_at: new Date(now) });
  overview.unread_count = 1;
  await refresh();
  await page.locator(".storage.single").waitFor();
  assert.equal(await page.locator(".plan").count(), 0);
  assert.equal(await page.locator(".drive-name").innerText(), "主库");
  assert.deepEqual(await page.locator(".metrics .pair b").allTextContents(), ["12", "3", "0"]);
  assert.equal(await page.locator(".next-rule").count(), 0);
  await checkStatic(".note");
  assert.equal(await page.locator(".note").count(), 1);
  overview.accounts[0].is_default = false;
  overview.strm_tasks = [];
  overview.organize_tasks[0].is_running = true;
  overview.organize_tasks[1].last_run_result = { abnormal_skipped: 1 };
  overview.automation_enabled = 0;
  await refresh();
  await page.locator(".organize .segments .s-running").waitFor();
  assert.equal(await page.locator(".organize .segments .s-warning").count(), 1);
  assert.equal(await page.locator(".automation .segments .on").count(), 0);
  assert.equal(await page.locator(".strm-overview").count(), 0);
  assert.equal(await page.locator(".storage.single .prime .drive-name").innerText(), "主库");
  overview.accounts.unshift({ id: 2, name: "停用", is_active: false, config: "{}" });
  await refresh();
  await page.locator(".drive.s-off").waitFor();
  assert.equal(await page.locator(".prime .drive-name").innerText(), "主库");
  overview.accounts.pop();
  await refresh();
  await page.locator(".storage.single .ticket").waitFor();
  assert.equal(await page.locator(".prime").count(), 0);
  await page.unroute(tasks);
  await page.unroute(url);
}

async function checkScrapeDetail(page, origin) {
  const wall = origin + "/admin?page=tools&tab=scrape&scrape_task=1";
  const work = (id) => ({ id, title: id, media_type: "tv", status: "ok", has_poster: true });
  const poster = "/logos/local.png";
  const movies = Array.from({ length: 60 }, (_, i) => ({
    ...work(`影片${i + 1}`), media_type: "movie", poster_url: poster,
  }));
  let empty = false;
  let lists = 0;
  let details = 0;
  await page.route(`${origin}/api/admin/strm*/**`, (route) => {
    const url = new URL(route.request().url());
    const ok = (data) => route.fulfill({ json: { success: true, data } });
    switch (url.pathname.split("/").pop()) {
      case "tasks": return ok([{ id: 1, name: "测试" }]);
      case "items":
        lists++;
        return ok({ items: empty ? [] : movies, stats: { ok: empty ? 0 : movies.length } });
      case "featured": return ok([{ item: work("轮播"), backdrop_url: poster, logo_url: poster }]);
      case "detail": {
        details++;
        const id = url.searchParams.get("item_id");
        if (id === "missing") return route.fulfill({ status: 404, json: { success: false, message: "作品不存在" } });
        return ok({ item: work(id), plot: "测试简介" });
      }
      default: return ok({});
    }
  });
  const title = page.locator("#scrape-work-title");
  await page.goto(wall);
  await page.locator(".scrape-card__title").first().waitFor();
  const main = page.locator(".admin__body");
  const bar = page.locator(".global-loading-bar");
  await bar.waitFor({ state: "hidden" });
  const firstPoster = await page.locator(".scrape-card__poster img").first().elementHandle();
  await main.evaluate((el) => el.scrollTo(0, 2000));
  await page.getByText("影片1", { exact: true }).waitFor({ state: "hidden" });
  assert.equal(await firstPoster.getAttribute("src"), null, "移出虚拟列表时释放图片请求");
  const loaded = lists;
  const panel = Promise.withResolvers();
  await page.route("**/CloudToolsPanel*", panel.resolve, { times: 1 });
  await page.getByRole("button", { name: "增强工具", exact: true }).click();
  await bar.waitFor();
  assert.equal(await page.locator(".scrape-catalog img[src]").count(), 0, "隐藏后释放图片请求");
  await (await panel.promise).continue();
  await page.locator(".cloud-tools .tool-card").first().waitFor();
  await bar.waitFor({ state: "hidden" });
  await page.getByRole("button", { name: "STRM 刮削" }).click();
  await page.locator(".scrape-card__poster img[src]").first().waitFor();
  assert.equal(await main.evaluate((el) => el.scrollTop), 2000, "恢复海报墙滚动位置");
  await page.locator(".nav-item").filter({ hasText: "存储管理" }).click();
  await page.locator(".accounts").waitFor();
  await page.locator(".nav-item").filter({ hasText: "辅助工具" }).click();
  await page.locator(".scrape-card__poster img[src]").first().waitFor();
  assert.equal(await main.evaluate((el) => el.scrollTop), 2000, "跨菜单返回时恢复海报墙滚动位置");
  assert.equal(lists, loaded, "切换标签和菜单不重载列表");
  await main.evaluate((el) => el.scrollTo(0, 0));
  lists = 0;
  await page.getByRole("button", { name: "搜索片名" }).click();
  await Promise.all([
    page.waitForResponse((res) => res.url().includes("/strm-scrape/items?") && new URL(res.url()).searchParams.get("keyword") === "movie"),
    page.locator('input[aria-label="搜索片名"]').pressSequentially("movie", { delay: 35 }),
  ]);
  assert.equal(lists, 1, "连续输入只搜索最终关键词");
  await page.getByRole("button", { name: "收起搜索" }).click();
  await Promise.all([
    page.waitForResponse((res) => res.url().includes("/strm-scrape/items?") && new URL(res.url()).searchParams.get("media_type") === "movie"),
    page.locator(".scrape-types").getByText("电影", { exact: true }).click(),
  ]);
  await page.locator(".scrape-feature__cta").click();
  await title.filter({ hasText: "轮播" }).waitFor();
  await page.getByText("测试简介", { exact: true }).waitFor();
  await page.waitForURL(/work=/);
  await page.goBack();
  await title.waitFor({ state: "hidden" });
  await page.goto(wall + "&work=121");
  await title.filter({ hasText: "121" }).waitFor();
  await page.reload();
  await title.filter({ hasText: "121" }).waitFor();
  assert.equal(details, 3);
  await page.locator(".admin-settings-drawer--detail .admin-settings-drawer__close").click();
  await page.waitForURL(wall);
  empty = true;
  lists = details = 0;
  await page.goto(wall + "&work=missing");
  await page.waitForURL(wall);
  assert.deepEqual([lists, details], [1, 1]);
}

async function checkHiddenScrape(page, origin) {
  const tools = origin + "/admin?page=tools";
  const requests = [];
  page.on("request", (req) => {
    if (/StrmScrapePanel|\/admin\/strm-scrape\//.test(req.url())) requests.push(req.url());
  });
  let config = { version: 1, pages: {} };
  await page.route(origin + "/api/admin/menu-config", (route) => {
    if (route.request().method() === "PUT") config = route.request().postDataJSON();
    return route.fulfill({ json: { success: true, data: config } });
  });
  await page.locator(".acct-chip").click();
  await page.getByText("菜单编辑", { exact: true }).click();
  const toggle = page.getByRole("switch", { name: "显示 STRM 刮削页面" });
  assert.equal(await toggle.getAttribute("aria-checked"), "true");
  await toggle.click();
  await page.locator(".menu-editor__foot").getByRole("button", { name: "保存", exact: true }).click();
  await page.locator(".cloud-tools .tool-card").first().waitFor();
  assert.equal(config.hide_strm_scrape, true);
  for (const url of [tools, tools + "&tab=scrape&scrape_task=1&work=121", origin + "/admin?page=tasks&tab=aggregate"]) {
    await page.goto(url);
    await page.locator(".cloud-tools .tool-card").first().waitFor();
    assert.deepEqual(await page.locator(".tabbar__tab").allTextContents(), ["增强工具", "备份管理"]);
    assert.equal(new URL(page.url()).searchParams.has("work"), false);
  }
  await page.getByRole("button", { name: "备份管理", exact: true }).click();
  await page.locator(".backup-panel").waitFor();
  assert.deepEqual(requests, [], "隐藏刮削后不加载页面和数据");
}

async function main() {
  const origin = process.argv[2] || "http://127.0.0.1:5173";
  const browser = await chromium.launch({ channel: "chrome" });
  try {
    await checkGuestRedirect(browser, origin);
    for (const locked of [false, true]) {
      const page = await browser.newPage();
      await page.route(`${origin}/api/**`, (route) => {
        const path = new URL(route.request().url()).pathname;
        if (path === "/api/auth/status") {
          return route.fulfill({ json: { success: true, data: { is_admin: true, must_change_password: locked } } });
        }
        if (path === "/api/admin/menu-config") {
          return route.fulfill({ json: { success: true, data: { version: 1, pages: {} } } });
        }
        return route.fulfill({ status: 503, json: { success: false } });
      });
      await page.goto(`${origin}/admin?page=${locked ? "accounts" : "unknown"}`);
      await page.locator(locked ? ".settings" : ".dashboard-page").waitFor();
      if (locked) {
        await page.locator(".warning-banner").waitFor();
        const query = new URL(page.url()).searchParams;
        assert.equal(query.get("page"), "settings");
        assert.equal(query.get("tab"), "security");
      } else {
        await checkThemeUpgrade(page);
        await checkOverview(page, origin);
        await checkScrapeDetail(page, origin);
        await checkHiddenScrape(page, origin);
      }
      await page.close();
    }
  } finally {
    await browser.close();
  }
}

main().catch((error) => { console.error(error); process.exitCode = 1; });
