import assert from "node:assert/strict";
import {
  ADMIN_PAGES,
  buildAdminMenuOverrides,
  emptyAdminMenuOverrides,
  normalizeAdminMenuOverrides,
  resolveAdminMenuAppearance,
  resolveAdminPages,
} from "../src/config/adminMenu.ts";

const defaults = resolveAdminPages(emptyAdminMenuOverrides());
assert.equal(defaults.length, 7);
assert.equal(defaults.find((p) => p.key === "accounts")?.label, "存储管理");
assert.equal(defaults.find((p) => p.key === "settings")?.lockVisible, true);
assert.equal(defaults.find((p) => p.key === "tasks")?.tabs.length, 4);

const overrides = normalizeAdminMenuOverrides({
  version: 1,
  pages: {
    accounts: { label: "  账号管理  ", order: 9 },
    tasks: { hidden: true },
    settings: { hidden: true },
    unknown: { label: "坏数据" },
  },
});
assert.equal(overrides.pages.accounts.label, "账号管理");
assert.equal(overrides.pages.tasks.hidden, true);
assert.equal(overrides.pages.settings?.hidden, undefined);
assert.equal(overrides.pages.unknown, undefined);

const resolved = resolveAdminPages(overrides);
assert.equal(resolved.find((p) => p.key === "accounts")?.label, "账号管理");
assert.equal(resolved.find((p) => p.key === "tasks")?.hidden, true);
assert.equal(resolved.find((p) => p.key === "settings")?.hidden, false);
assert.equal(resolved.at(-1)?.key, "accounts");

// 移动草稿行时保留原 order，保存应采用当前行序。
const moved = defaults.map((page) => ({ ...page }));
moved.unshift(moved.pop());
assert.deepEqual(
  resolveAdminPages(buildAdminMenuOverrides(moved)).map((page) => page.key),
  moved.map((page) => page.key),
);
moved.push(moved.shift());
assert.deepEqual(buildAdminMenuOverrides(moved), emptyAdminMenuOverrides());

const edited = resolved.map((page, index) => ({ ...page, order: index }));
const defaultAppearance = { selection: "cut-owl", size: "standard" };
assert.deepEqual(resolveAdminMenuAppearance(overrides), defaultAppearance);
assert.equal(buildAdminMenuOverrides(edited, defaultAppearance).appearance, undefined);
assert.deepEqual(
  resolveAdminMenuAppearance(normalizeAdminMenuOverrides({ version: 1, pages: {}, appearance: { selection: "bad", size: "bad" } })),
  defaultAppearance,
);

const appearance = { selection: "rounded", size: "small" };
const saved = buildAdminMenuOverrides(edited, appearance);
assert.equal(saved.hide_strm_scrape, undefined);
const hiddenScrape = normalizeAdminMenuOverrides(buildAdminMenuOverrides(edited, appearance, false));
assert.deepEqual(hiddenScrape, { ...saved, hide_strm_scrape: true });
assert.equal(buildAdminMenuOverrides(edited, appearance, true).hide_strm_scrape, undefined);
assert.deepEqual(resolveAdminMenuAppearance(normalizeAdminMenuOverrides(saved)), appearance);
assert.equal(saved.pages.accounts.label, "账号管理");
assert.equal(saved.pages.tasks.hidden, true);
assert.equal(saved.pages.settings?.hidden, undefined);
assert.equal(saved.pages.settings?.label, undefined);
assert.equal(saved.pages.dashboard.order, 0);

const roundTrip = resolveAdminPages(saved);
assert.deepEqual(
  roundTrip.map((p) => p.key),
  edited.map((p) => p.key),
);
assert.equal(roundTrip.find((p) => p.key === "accounts")?.hidden, false);
assert.equal(ADMIN_PAGES.find((p) => p.key === "tools")?.tabs[1]?.label, "增强工具");
assert.deepEqual(
  ADMIN_PAGES.find((p) => p.key === "settings")?.tabs.map((tab) => tab.key),
  ["security", "homepage", "services", "apiKeys"],
);

console.log("admin menu resolver: 7 pages, rename/hide/order/locked/appearance checks passed");
