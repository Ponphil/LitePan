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
