import type { StrmRewriteResult } from "@/api/strm";
import { showConfirm } from "@/composables/useConfirm";

export function showStrmRewriteWarning(result: StrmRewriteResult, title: string, recovery: string) {
  const paths = result.failed_paths?.map((path) => path === "." ? "STRM 根目录" : path);
  return showConfirm({
    title,
    message: `已更新 ${result.updated} 个文件，${result.failed} 个文件或目录处理失败。${recovery}`,
    hint: paths?.length ? `失败路径示例（相对 STRM 根目录）　${paths.join("、")}` : undefined,
    icon: "warning",
    showCancel: false,
    danger: false,
    confirmText: "知道了",
  }).catch(() => {});
}
