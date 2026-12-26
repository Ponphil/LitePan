import { reactive, readonly } from "vue";

// 首页布局和任务状态由 FileBrowser 统一提供。
export interface HomeFooterStatus {
  compactHome: boolean;
  responseTime: string;
  cacheRate: string;
  uploadTaskActive: boolean;
  uploadTaskFailed: boolean;
  uploadTaskSuccess: boolean;
  uploadTaskCount: number;
  uploadTaskLabel: string;
}

const status = reactive<HomeFooterStatus>({
  compactHome: false,
  responseTime: "",
  cacheRate: "",
  uploadTaskActive: false,
  uploadTaskFailed: false,
  uploadTaskSuccess: false,
  uploadTaskCount: 0,
  uploadTaskLabel: "",
});

// 打开上传任务面板的入口由 FileBrowser 注册（任务面板在 FileBrowser 内渲染）。
let openTaskPanelFn: (() => void) | null = null;

export function useHomeFooterStatus() {
  function update(next: Partial<HomeFooterStatus>): void {
    Object.assign(status, next);
  }

  function onOpenTaskPanel(fn: (() => void) | null): void {
    openTaskPanelFn = fn;
  }

  function openTaskPanel(): void {
    openTaskPanelFn?.();
  }

  return {
    status: readonly(status),
    update,
    onOpenTaskPanel,
    openTaskPanel,
  };
}
