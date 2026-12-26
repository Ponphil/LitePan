import { onScopeDispose, ref } from "vue";

// 预览内的短暂提示：重新触发会重置计时，组件销毁时清理。
export function usePreviewNotice(duration = 1500) {
  const notice = ref("");
  let timer: number | undefined;

  function clearTimer() {
    if (timer !== undefined) {
      window.clearTimeout(timer);
      timer = undefined;
    }
  }

  function showNotice(message: string) {
    clearTimer();
    notice.value = message;
    timer = window.setTimeout(() => {
      notice.value = "";
      timer = undefined;
    }, duration);
  }

  onScopeDispose(clearTimer);

  return { notice, showNotice };
}
