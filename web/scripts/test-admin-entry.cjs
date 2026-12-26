// 启动前端后传入其 URL；测试环境需提供 playwright-core 和 Chrome。
const assert = require("node:assert/strict");
const { chromium } = require("playwright-core");

async function checkScrapeDetail(page, origin) {
  const wall = origin + "/admin?page=tools&tab=scrape&scrape_task=1";
  const work = (id) => ({ id, title: id, media_type: "tv", status: "ok", has_poster: true });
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
        return ok({ items: empty ? [] : [{ ...work("首屏"), media_type: "movie" }], stats: { ok: empty ? 0 : 2 } });
      case "featured": return ok([{ item: work("轮播") }]);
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

async function main() {
  const origin = process.argv[2] || "http://127.0.0.1:5173";
  const browser = await chromium.launch({ channel: "chrome" });
  try {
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
      }
      await page.close();
    }
  } finally {
    await browser.close();
  }
}

main().catch((error) => { console.error(error); process.exitCode = 1; });
