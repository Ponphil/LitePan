import { ref } from "vue";
import { getApiErrorMessage } from "@/api/client";
import { toast } from "@/composables/useToast";

type RunLoadOptions = {
  silent?: boolean;
};

export function useSettingsLoad(initialLoading = true) {
  const loading = ref(initialLoading);
  const loaded = ref(false);
  let loadSeq = 0;

  async function runLoad<T>(
    fn: () => Promise<T>,
    errorMessage = "加载设置失败",
    options?: RunLoadOptions,
  ): Promise<T | undefined> {
    const seq = ++loadSeq;
    const silent = options?.silent === true;
    if (!silent) loading.value = true;
    try {
      const result = await fn();
      if (seq !== loadSeq) return undefined;
      loaded.value = true;
      return result;
    } catch (e) {
      if (seq !== loadSeq) return undefined;
      loaded.value = false;
      toast.error(getApiErrorMessage(e, errorMessage));
      return undefined;
    } finally {
      if (seq === loadSeq) loading.value = false;
    }
  }

  return { loading, loaded, runLoad };
}
