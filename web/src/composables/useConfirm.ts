import { readonly, ref, shallowRef } from "vue";
import type { ConfirmDialogResult, ConfirmOptions } from "@/types/confirm";

const state = shallowRef<ConfirmOptions & {
  open: boolean;
  resolve?: (result: ConfirmDialogResult) => void;
  reject?: (reason: Error) => void;
}>({ open: false, title: "" });
export const confirmChecked = ref(false);

function reset() {
  state.value = { open: false, title: "" };
  confirmChecked.value = false;
}

function close() {
  state.value.reject?.(new Error("Modal closed"));
  reset();
}

function emitAction(action: string) {
  state.value.resolve?.({ action, checked: confirmChecked.value });
  reset();
}

export function showConfirm(options: ConfirmOptions): Promise<ConfirmDialogResult> {
  return new Promise((resolve, reject) => {
    confirmChecked.value = options.checkboxDefault ?? false;
    state.value = { ...options, open: true, resolve, reject };
  });
}

export function confirm(options: ConfirmOptions): Promise<boolean> {
  return showConfirm(options).then((result) => {
    if (result.action !== "confirm") throw new Error("cancelled");
    return true;
  });
}

export function useConfirm() {
  return {
    state: readonly(state),
    close,
    emitAction,
    confirm,
    showConfirm,
  };
}
