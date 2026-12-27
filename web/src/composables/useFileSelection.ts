import { computed, watch, type Ref } from "vue";
import type { FileItem } from "@/api/types";

export function fileKey(file: FileItem) {
  return file.id || file.name;
}

export function useFileSelection(files: Ref<FileItem[]>, selectedIds: Ref<string[]>) {
  const selectedFiles = computed(() => {
    const set = new Set(selectedIds.value);
    return files.value.filter((f) => set.has(fileKey(f)));
  });

  watch(files, () => {
    if (selectedIds.value.length && selectedFiles.value.length !== selectedIds.value.length) {
      selectedIds.value = selectedFiles.value.map(fileKey);
    }
  });

  return { selectedFiles };
}
