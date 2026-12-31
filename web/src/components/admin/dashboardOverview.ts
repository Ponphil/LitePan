import type { DashboardOverview } from "@/api/dashboard";
import type { Account } from "@/api/types";
import { isStrmTaskEnabled } from "@/composables/useStrmScanPlan";

export const states = { ok: "正常", expired: "失效", cooldown: "冷却", off: "停用" };
export const modes = {
  redirect: { label: "302 直链", icon: "bolt" },
  proxy: { label: "本机代理", icon: "right-left" },
  auto: { label: "自动", icon: "sliders" },
};

function accountState(account: Account): keyof typeof states {
  if (!account.is_active) return "off";
  if (account.auth_status === "token_expired" || account.auth_status === "failed") return "expired";
  if (account.auth_status === "cooldown") return "cooldown";
  return "ok";
}

function downloadMode(config: string): keyof typeof modes {
  const mode = JSON.parse(config || "{}").download_mode;
  return mode === "redirect" || mode === "proxy" ? mode : "auto";
}

export function dashboardAccounts(accounts: Account[]) {
  const primary = accounts.find(a => a.is_active && a.is_default) ?? accounts.find(a => a.is_active);
  return accounts.map(a => ({
    id: a.id, name: a.name, logo: a.driver_card_logo, driver: a.driver_card_name || a.driver_type,
    state: accountState(a), mode: downloadMode(a.config), color: a.driver_card_color, isDefault: a === primary,
  })).sort((a, b) => Number(b.isDefault) - Number(a.isDefault));
}

type Result = { text: string; tone: "success" | "warning" | "error" | "idle" | "running" | "stopped" };
type Scan = DashboardOverview["strm_tasks"][number];
type Organize = DashboardOverview["organize_tasks"][number];
type Rule = NonNullable<DashboardOverview["last_automation"]>;

const phases = {
  scanning: "正在扫描", comparing_metadata: "比对元数据", syncing_metadata: "下载元数据",
  uploading_metadata: "上传元数据", cleaning_metadata: "清理元数据",
};

export function scanResult(task: Scan): Result {
  if (task.is_scanning) return { text: phases[task.scan_phase || "scanning"], tone: "running" };
  if (task.status === "error") return { text: "扫描失败", tone: "error" };
  switch (task.last_scan_status) {
    case "success":
    case "ok": return { text: "扫描完成", tone: "success" };
    case "failed":
    case "error": return { text: "扫描失败", tone: "error" };
    case "partial": return { text: "部分失败", tone: "warning" };
    case "protected": return { text: "保护跳过", tone: "warning" };
    case "stopped": return { text: "已停止", tone: "idle" };
    default: return { text: task.last_scan ? "已扫描" : "尚未扫描", tone: "idle" };
  }
}

function organizeResult(task: Organize): Result {
  if (task.is_running) return { text: "整理中", tone: "running" };
  const result = task.last_run_result;
  if (!result) return { text: task.last_run_at ? "已执行" : "尚未整理", tone: "idle" };
  if (result.stopped) return { text: "已停止", tone: "stopped" };
  if (result.scan_failed_dirs) return { text: "扫描不完整", tone: "error" };
  if (result.failed) return { text: `${result.failed} 项失败`, tone: "error" };
  if (result.abnormal_skipped) return { text: "有异常跳过", tone: "warning" };
  if (result.pending) return { text: `${result.pending} 项待处理`, tone: "warning" };
  return { text: `改名 ${result.renamed ?? 0} · 移动 ${result.moved ?? 0}`, tone: "success" };
}

function automationResult(rule: Rule): Result {
  if (rule.is_running || rule.last_run_status === "running") return { text: "执行中", tone: "running" };
  switch (rule.last_run_status) {
    case "success": return { text: "执行成功", tone: "success" };
    case "failed": return { text: "执行失败", tone: "error" };
    case "partial": return { text: "部分完成", tone: "warning" };
    default: return { text: rule.last_run_at ? "已执行" : "尚未执行", tone: "idle" };
  }
}

function needsAttention(result?: Result) {
  return result?.tone === "error" || result?.tone === "warning";
}

export function dashboardActivity(data: DashboardOverview, scans = data.strm_tasks) {
  const cache = data.cache_retention_stats;
  const refreshed = data.cache_retention_tasks.reduce(
    (latest, t) => t.last_refresh && t.last_refresh > latest ? t.last_refresh : latest, "",
  );
  const recent = [...scans].sort((a, b) => (b.last_scan ?? "").localeCompare(a.last_scan ?? ""));
  const scanIssue = recent.find(t => needsAttention(scanResult(t)));
  const focus = scans.find(t => t.is_scanning) ?? scanIssue ?? recent[0];
  const strm = {
    total: scans.length,
    enabled: scans.filter(isStrmTaskEnabled).length, paused: scans.filter(t => t.status === "paused").length,
    result: focus && scanResult(focus), focus,
    recent: recent.filter(t => t !== focus && t.last_scan && !t.is_scanning).slice(0, 3),
  };
  // 整理任务没有启停开关，每格表示一个任务当前或最近一次的结果。
  const groups = {
    success: { label: "已完成", count: 0 }, running: { label: "整理中", count: 0 },
    error: { label: "失败", count: 0 }, warning: { label: "需关注", count: 0 },
    stopped: { label: "已停止", count: 0 }, idle: { label: "未执行", count: 0 },
  };
  let task: Organize | undefined;
  for (const item of data.organize_tasks) {
    groups[organizeResult(item).tone].count++;
    if (!task || (!task.is_running && (item.is_running || (item.last_run_at ?? "") > (task.last_run_at ?? "")))) task = item;
  }
  const organize = {
    title: "目录整理", total: data.organize_tasks.length, name: task?.task_name,
    time: task?.is_running ? undefined : task?.last_run_at, result: task && organizeResult(task),
    groups,
  };
  const rule = data.last_automation;
  const automation = {
    title: "自动联动", total: data.automation_count, enabled: data.automation_enabled, name: rule?.name,
    time: rule?.is_running ? undefined : rule?.last_run_at, result: rule && automationResult(rule),
  };
  const issue = scanIssue ? "STRM 任务" : [organize, automation].find(row => needsAttention(row.result))?.title;
  return { retention: cache, strm, organize, automation, issue, refreshed, total: cache.total + organize.total + automation.total };
}
