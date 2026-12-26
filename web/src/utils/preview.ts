import type { FileItem } from "@/api/types";

// 输入框等正在编辑时不抢占方向键/空格。
export function isEditableTarget(target: EventTarget | null) {
  return target instanceof HTMLElement && !!target.closest("input, textarea, select, [contenteditable='true']");
}

export function downloadPreviewFile(file: FileItem | null, onDownload: (file: FileItem) => void) {
  if (file) onDownload(file);
}
