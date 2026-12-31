import { computed, type Ref } from "vue";
import { SCAN_MODES, type StrmTask } from "@/api/strm";

export function isStrmTaskEnabled(task: StrmTask): boolean {
  return task.status === "active" || task.status === "running";
}

export function isStrmTaskScanning(task: StrmTask): boolean {
  return Boolean(task.is_scanning);
}

export function useStrmScanPlan(tasks: Ref<StrmTask[]>) {
  // 部分失败计入分母，保护跳过和主动停止不计入。
  const scanSuccessRate = computed<number | null>(() => {
    let ok = 0;
    let failed = 0;
    for (const task of tasks.value) {
      const status = (task.last_scan_status || "").trim().toLowerCase();
      if (status === "ok" || status === "success") ok += 1;
      else if (status === "failed" || status === "error" || status === "partial") failed += 1;
    }
    if (ok + failed === 0) return null;
    return (ok / (ok + failed)) * 100;
  });

  const upcoming = computed(() => {
    const entries: Array<{ task: StrmTask; name: string; at: Date; mode: string }> = [];
    for (const task of tasks.value) {
      if (!isStrmTaskEnabled(task)) continue;
      const raw = task.next_run_at;
      if (!raw) continue;
      const at = new Date(raw);
      if (Number.isNaN(at.getTime())) continue;
      entries.push({
        task, name: task.name,
        at,
        mode: SCAN_MODES.find((item) => item.value === task.scan_mode)?.label ?? task.scan_mode ?? "",
      });
    }
    entries.sort((a, b) => a.at.getTime() - b.at.getTime());
    return entries.slice(0, 3);
  });

  return { scanSuccessRate, upcoming };
}
