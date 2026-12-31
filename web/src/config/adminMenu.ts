// 后台一级菜单和二级 tab 的唯一默认数据源。
// 这里只放稳定 key、默认名称、图标和默认顺序；用户改名/隐藏/排序走独立的覆盖配置。
export interface AdminMenuTab {
  key: string;
  label: string;
}

export interface AdminMenuPage {
  key: string;
  label: string;
  icon: string;
  defaultTab: string;
  tabs: AdminMenuTab[];
  /** 是否禁止隐藏。存储管理、系统设置必须始终可达。 */
  lockVisible?: boolean;
}

export const ADMIN_PAGES: AdminMenuPage[] = [
  {
    key: "dashboard",
    label: "仪表盘",
    icon: "tachometer-alt",
    defaultTab: "overview",
    tabs: [
      { key: "overview", label: "运行概况" },
      { key: "logs", label: "系统日志" },
    ],
  },
  {
    key: "accounts",
    label: "存储管理",
    icon: "hdd",
    defaultTab: "accounts",
    tabs: [{ key: "accounts", label: "账号管理" }],
    lockVisible: true,
  },
  {
    key: "settings",
    label: "系统设置",
    icon: "cogs",
    defaultTab: "security",
    tabs: [
      { key: "security", label: "账号安全" },
      { key: "homepage", label: "首页设置" },
      { key: "services", label: "其他设置" },
      { key: "apiKeys", label: "API 秘钥" },
    ],
    lockVisible: true,
  },
  {
    key: "tasks",
    label: "任务管理",
    icon: "tasks",
    defaultTab: "strm",
    tabs: [
      { key: "strm", label: "STRM 任务" },
      { key: "cache", label: "缓存任务" },
      { key: "organize", label: "目录整理" },
      { key: "automation", label: "自动联动" },
    ],
  },
  {
    key: "tools",
    label: "辅助工具",
    icon: "toolbox",
    defaultTab: "scrape",
    tabs: [
      { key: "scrape", label: "STRM 刮削" },
      { key: "enhanced", label: "增强工具" },
      { key: "backup", label: "备份管理" },
    ],
  },
  {
    key: "cross-transfer",
    label: "跨盘传输",
    icon: "right-left",
    defaultTab: "plain",
    tabs: [
      { key: "plain", label: "跨盘普传" },
      { key: "rapid", label: "跨盘秒传" },
    ],
  },
  {
    key: "share",
    label: "文件共享",
    icon: "share-alt",
    defaultTab: "webdav",
    tabs: [
      { key: "webdav", label: "WebDAV" },
      { key: "fuse", label: "本地挂载" },
    ],
  },
];

export const ADMIN_PAGE_KEYS: string[] = ADMIN_PAGES.map((page) => page.key);

export function getAdminPage(key: string): AdminMenuPage | undefined {
  return ADMIN_PAGES.find((page) => page.key === key);
}

export function getAdminPageTabs(key: string): AdminMenuTab[] {
  const page = getAdminPage(key);
  return page ? page.tabs.map((tab) => ({ ...tab })) : [];
}

export interface AdminMenuPageOverride {
  label?: string;
  hidden?: boolean;
  order?: number;
}

// cut-owl 是历史存储值，界面和效果已升级为“逐风箭”。
export type AdminMenuSelection = "rounded" | "cut-owl";
export type AdminMenuSize = "small" | "standard" | "large";

export interface AdminMenuAppearance {
  selection: AdminMenuSelection;
  size: AdminMenuSize;
}

export interface AdminMenuOverrides {
  hide_strm_scrape?: boolean;
  appearance?: Partial<AdminMenuAppearance>;
  version: 1;
  pages: Record<string, AdminMenuPageOverride>;
}

export interface ResolvedAdminPage extends AdminMenuPage {
  defaultOrder: number;
  order: number;
  hidden: boolean;
}

export function emptyAdminMenuOverrides(): AdminMenuOverrides {
  return { version: 1, pages: {} };
}

function normalizeLabel(value: unknown): string {
  return typeof value === "string" ? value.trim().slice(0, 6) : "";
}

function normalizeOrder(value: unknown): number | undefined {
  if (typeof value !== "number" || !Number.isFinite(value)) return undefined;
  const n = Math.trunc(value);
  return n >= 0 && n <= 10000 ? n : undefined;
}

function normalizeAppearance(value: unknown): Partial<AdminMenuAppearance> | undefined {
  if (!value || typeof value !== "object") return;
  const raw = value as Record<string, unknown>;
  const appearance: Partial<AdminMenuAppearance> = {};
  if (raw.selection === "rounded") appearance.selection = raw.selection;
  if (raw.size === "small" || raw.size === "large") appearance.size = raw.size;
  return appearance.selection || appearance.size ? appearance : undefined;
}

export function resolveAdminMenuAppearance(overrides: AdminMenuOverrides): AdminMenuAppearance {
  return {
    selection: overrides.appearance?.selection ?? "cut-owl",
    size: overrides.appearance?.size ?? "standard",
  };
}

export function normalizeAdminMenuOverrides(value: unknown): AdminMenuOverrides {
  const result = emptyAdminMenuOverrides();
  if (!value || typeof value !== "object") return result;
  const raw = value as Partial<AdminMenuOverrides>;
  if (raw.version !== 1 || !raw.pages || typeof raw.pages !== "object") return result;

  if (raw.hide_strm_scrape === true) result.hide_strm_scrape = true;
  const appearance = normalizeAppearance(raw.appearance);
  if (appearance) result.appearance = appearance;
  for (const [key, item] of Object.entries(raw.pages as Record<string, unknown>)) {
    const page = getAdminPage(key);
    if (!page || !item || typeof item !== "object") continue;
    const entry = item as Record<string, unknown>;
    const override: AdminMenuPageOverride = {};
    const label = normalizeLabel(entry.label);
    if (label) override.label = label;
    if (entry.hidden === true && !page.lockVisible) override.hidden = true;
    const order = normalizeOrder(entry.order);
    if (order !== undefined) override.order = order;
    if (Object.keys(override).length) result.pages[key] = override;
  }
  return result;
}

export function resolveAdminPages(overrides: AdminMenuOverrides): ResolvedAdminPage[] {
  return ADMIN_PAGES.map((page, index) => {
    const override = overrides.pages[page.key];
    const label = normalizeLabel(override?.label) || page.label;
    const hidden = page.lockVisible ? false : override?.hidden === true;
    const order = normalizeOrder(override?.order) ?? index;
    return {
      ...page,
      label,
      hidden,
      order,
      defaultOrder: index,
    };
  }).sort((a, b) => a.order - b.order || a.defaultOrder - b.defaultOrder);
}

// 只保存与默认值不同的字段，便于以后调整默认名称/默认顺序时自动继承。
export function buildAdminMenuOverrides(
  pages: ResolvedAdminPage[],
  appearance?: AdminMenuAppearance,
  showStrmScrape = true,
): AdminMenuOverrides {
  const result = emptyAdminMenuOverrides();
  if (!showStrmScrape) result.hide_strm_scrape = true;
  const override = normalizeAppearance(appearance);
  if (override) result.appearance = override;
  // 编辑器按数组顺序移动行，原 order 仅代表加载时的顺序。
  const orderChanged = pages.some((page, index) => page.defaultOrder !== index);

  pages.forEach((page, index) => {
    const defaultPage = getAdminPage(page.key);
    if (!defaultPage) return;
    const override: AdminMenuPageOverride = {};
    const label = normalizeLabel(page.label);
    if (label && label !== defaultPage.label) override.label = label;
    if (!defaultPage.lockVisible && page.hidden) override.hidden = true;
    if (orderChanged) override.order = index;
    if (Object.keys(override).length) result.pages[page.key] = override;
  });
  return result;
}
