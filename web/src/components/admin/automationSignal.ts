import type { AutomationRule } from "@/api/automation";

export interface AutomationSignalStats {
  total: number;
  healthy: number;
  running: number;
  failed: number;
  partial: number;
  paused: number;
  success: number;
  nextRunAt: string;
}

export function emptyAutomationSignalStats(): AutomationSignalStats {
  return { total: 0, healthy: 0, running: 0, failed: 0, partial: 0, paused: 0, success: 0, nextRunAt: "" };
}

export function computeAutomationSignalStats(rules: AutomationRule[]): AutomationSignalStats {
  const stats = emptyAutomationSignalStats();
  stats.total = rules.length;
  let nextTime = Number.POSITIVE_INFINITY;

  for (const rule of rules) {
    const running = Boolean(rule.is_running) || rule.last_run_status === "running";
    if (running) stats.running += 1;
    else if (rule.last_run_status === "failed") stats.failed += 1;
    else if (rule.last_run_status === "partial") stats.partial += 1;
    else if (rule.status === "running") stats.healthy += 1;
    else stats.paused += 1;

    if (!running && rule.last_run_status === "success") stats.success += 1;
    if (rule.next_run_at) {
      const time = Date.parse(rule.next_run_at);
      if (Number.isFinite(time) && time < nextTime) {
        nextTime = time;
        stats.nextRunAt = rule.next_run_at;
      }
    }
  }

  return stats;
}
