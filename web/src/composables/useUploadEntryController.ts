import { ref } from "vue";
import { localUploadApi, type LocalUploadMapping } from "@/api/cloudTools";

type UploadKind = "file" | "folder";

type UseUploadEntryControllerOptions = {
  ensureUploadNoticeConfirmed: () => Promise<boolean>;
  handleTerminalUploadFile: () => Promise<void>;
  handleTerminalUploadFolder: () => Promise<void>;
  handleTerminalUploadFileChange: (event: Event) => Promise<void>;
  handleTerminalUploadFolderChange: (event: Event) => Promise<void>;
};

export function useUploadEntryController(options: UseUploadEntryControllerOptions) {
  const localUploadMappings = ref<LocalUploadMapping[] | null>(null);
  const localUploadKind = ref<UploadKind>("file");

  function closeLocalUploadPanel() {
    localUploadMappings.value = null;
  }

  async function openUploadEntry(kind: UploadKind) {
    const cfg = await localUploadApi.getConfig().catch(() => null);
    if (cfg?.enabled) {
      if (!(await options.ensureUploadNoticeConfirmed())) return;
      localUploadKind.value = kind;
      localUploadMappings.value = cfg.mappings ?? [];
      return;
    }
    if (kind === "folder") {
      await options.handleTerminalUploadFolder();
      return;
    }
    await options.handleTerminalUploadFile();
  }

  async function handleUploadFile() {
    await openUploadEntry("file");
  }

  async function handleUploadFolder() {
    await openUploadEntry("folder");
  }

  async function handleUploadFileChange(event: Event) {
    await options.handleTerminalUploadFileChange(event);
    closeLocalUploadPanel();
  }

  async function handleUploadFolderChange(event: Event) {
    await options.handleTerminalUploadFolderChange(event);
    closeLocalUploadPanel();
  }

  return {
    localUploadMappings,
    localUploadKind,
    closeLocalUploadPanel,
    handleUploadFile,
    handleUploadFolder,
    handleUploadFileChange,
    handleUploadFolderChange,
  };
}
