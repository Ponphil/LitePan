import { ref } from "vue";
import { requestHostAPI, requestHostTool } from "../../../internal/bridge";
import type {
  CoverAccount,
  CoverFile,
  CoverRuntime,
  CoverStyle,
  PluginExtractData,
  PluginFrameData,
  PluginUploadData,
} from "./types";

export const coverFiles = ref<CoverFile[]>([]);
export const coverAccounts = ref<CoverAccount[]>([]);

export const DEFAULT_COVER_STYLE: CoverStyle = {
  shape: "slant",
  height: 0.22,
  panel_color: "#3C4CC3",
  opacity: 0.8,
  text_color: "#fffdf8",
  packaged: false,
};

const STYLE_KEY = "litepan.cover-extract.style.v1";
let seq = 0;

function nextID(prefix: string) {
  seq += 1;
  return `${prefix}-${Date.now().toString(36)}-${seq}`;
}

function readStyle(): CoverStyle {
  try {
    const raw = localStorage.getItem(STYLE_KEY);
    if (!raw) return { ...DEFAULT_COVER_STYLE };
    const got = JSON.parse(raw) as Partial<CoverStyle>;
    return {
      ...DEFAULT_COVER_STYLE,
      ...got,
      shape: got.shape === "straight" ? "straight" : "slant",
    };
  } catch {
    return { ...DEFAULT_COVER_STYLE };
  }
}

function writeStyle(style: CoverStyle) {
  localStorage.setItem(STYLE_KEY, JSON.stringify(style));
}

async function toolData<T>(input: Record<string, unknown>): Promise<T> {
  const response = await requestHostTool<T>("ui", input);
  if (!response.ok) throw new Error("插件工具执行失败");
  if (response.data === undefined) throw new Error("插件工具未返回数据");
  return response.data;
}

function blobBase64(blob: Blob): Promise<string> {
  return new Promise((resolve, reject) => {
    const reader = new FileReader();
    reader.onload = () => {
      const text = String(reader.result || "");
      const comma = text.indexOf(",");
      resolve(comma >= 0 ? text.slice(comma + 1) : text);
    };
    reader.onerror = () => reject(new Error("读取海报图片失败"));
    reader.readAsDataURL(blob);
  });
}

function addFrames(file: CoverFile, frames: PluginFrameData[]) {
  const known = new Set(file.frames.map((frame) => frame.time_ms));
  for (const frame of frames) {
    if (known.has(frame.time_ms)) continue;
    file.frames.push({
      id: nextID("frame"),
      time_ms: frame.time_ms,
      url: `data:image/jpeg;base64,${frame.data_base64}`,
    });
    known.add(frame.time_ms);
  }
}

export const coverExtractApi = {
  files: async () => ({ files: coverFiles.value }),
  runtime: async (): Promise<CoverRuntime> => ({
    enabled: true,
    ready: true,
    manual_path: "",
    auto_download_available: false,
  }),

  download: async (): Promise<CoverRuntime> => ({
    enabled: true, ready: true, manual_path: "", auto_download_available: false,
  }),
  getStyle: async () => readStyle(),
  saveStyle: async (style: CoverStyle) => {
    writeStyle(style);
    return style;
  },
  extract: async (req: {
    session_file_id: string;
    mode: "head" | "random" | "timestamp" | "probe";
    timestamp_ms?: number;
    approx?: boolean;
  }) => {
    const file = coverFiles.value.find((item) => item.id === req.session_file_id);
    if (!file) throw new Error("文件已失效");
    if (req.mode === "probe") {
      const data = await toolData<PluginExtractData>({
        action: "probe", account_id: file.account_id, file_id: file.file_id,
      });
      file.duration_ms = data.duration_ms;
      return file;
    }
    if (req.mode !== "timestamp") throw new Error("取帧模式不支持");
    const data = await toolData<PluginExtractData>({
      action: "extract",
      account_id: file.account_id,
      file_id: file.file_id,
      timestamp_ms: req.timestamp_ms ?? 0,
      approx: Boolean(req.approx),
    });
    if (data.duration_ms) file.duration_ms = data.duration_ms;
    addFrames(file, data.frames ?? []);
    return file;
  },
  saveComposed: async (
    payload: { session_file_id: string; frame_id: string; overwrite: boolean },
    poster: Blob,
  ) => {
    const file = coverFiles.value.find((item) => item.id === payload.session_file_id);
    if (!file) throw new Error("文件已失效");
    const data = await toolData<PluginUploadData>({
      action: "save_poster",
      account_id: file.account_id,
      parent_id: file.target_parent_id,
      filename: "poster.jpg",
      overwrite: payload.overwrite,
      data_base64: await blobBase64(poster),
    });
    if (data.conflict) return { ok: false, conflict: true, filename: data.filename || "poster.jpg" };
    return { ...data, ok: true, filename: data.filename || "poster.jpg" };
  },
  remove: async (id: string) => {
    coverFiles.value = coverFiles.value.filter((file) => file.id !== id);
  },
  removeFrame: async (id: string, frameID: string) => {
    const file = coverFiles.value.find((item) => item.id === id);
    if (file) file.frames = file.frames.filter((frame) => frame.id !== frameID);
  },
  clear: async () => {
    coverFiles.value = [];
  },
  setTarget: async (id: string, payload: { parent_id: string; path: string }) => {
    const file = coverFiles.value.find((item) => item.id === id);
    if (!file) throw new Error("文件已失效");
    file.target_parent_id = payload.parent_id;
    file.target_path = payload.path || "/";
    return file;
  },
  imageURL: (id: string) => {
    for (const file of coverFiles.value) {
      const frame = file.frames.find((item) => item.id === id);
      if (frame) return frame.url;
    }
    return "";
  },
};

export async function loadCoverAccounts() {
  coverAccounts.value = await requestHostAPI<CoverAccount[]>("/api/open/v1/accounts");
}

export function addCoverFile(input: {
  accountId: number;
  fileId: string;
  parentId: string;
  name: string;
  size: number;
  path: string;
}) {
  if (coverFiles.value.length >= 20) throw new Error("待处理影片最多 20 个");
  if (coverFiles.value.some((file) => file.account_id === input.accountId && file.file_id === input.fileId)) {
    throw new Error("该视频已在待处理列表中");
  }
  const file: CoverFile = {
    id: nextID("file"),
    account_id: input.accountId,
    file_id: input.fileId,
    parent_id: input.parentId,
    target_parent_id: input.parentId,
    target_path: input.path || "/",
    name: input.name,
    size: input.size,
    status: "ready",
    frames: [],
  };
  coverFiles.value.push(file);
  return file;
}
