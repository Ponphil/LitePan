const DB_NAME = "litepan-cover-extract";
const STORE_NAME = "state";
const DRAFT_KEY = "draft";

export interface CoverDraftSummary {
  videos: number;
  frames: number;
  bytes: number;
}

export function summarizeCoverDraft(draft: unknown): CoverDraftSummary {
  let videos = 0;
  let frames = 0;
  if (draft && typeof draft === "object") {
    const files = (draft as { files?: unknown }).files;
    if (Array.isArray(files)) {
      videos = files.length;
      for (const file of files) {
        if (!file || typeof file !== "object") continue;
        const fileFrames = (file as { frames?: unknown }).frames;
        if (Array.isArray(fileFrames)) frames += fileFrames.length;
      }
    }
  }
  let bytes = 0;
  try {
    bytes = new TextEncoder().encode(JSON.stringify(draft)).byteLength;
  } catch {
    // 统计失败时仍然允许清理，显示按 0 字节处理。
  }
  return { videos, frames, bytes };
}

let dbPromise: Promise<IDBDatabase> | null = null;

function openDatabase(): Promise<IDBDatabase> {
  if (!dbPromise) {
    dbPromise = new Promise((resolve, reject) => {
      const request = indexedDB.open(DB_NAME, 1);
      request.onupgradeneeded = () => {
        if (!request.result.objectStoreNames.contains(STORE_NAME)) {
          request.result.createObjectStore(STORE_NAME);
        }
      };
      request.onsuccess = () => {
        const db = request.result;
        db.onversionchange = () => db.close();
        resolve(db);
      };
      request.onerror = () => reject(request.error ?? new Error("打开海报草稿存储失败"));
    });
  }
  return dbPromise;
}

export async function loadCoverDraft<T>(): Promise<T | null> {
  const db = await openDatabase();
  return await new Promise<T | null>((resolve, reject) => {
    const request = db.transaction(STORE_NAME, "readonly").objectStore(STORE_NAME).get(DRAFT_KEY);
    request.onsuccess = () => resolve((request.result as T | undefined) ?? null);
    request.onerror = () => reject(request.error ?? new Error("读取海报草稿失败"));
  });
}

export async function saveCoverDraft(value: unknown): Promise<void> {
  const db = await openDatabase();
  await new Promise<void>((resolve, reject) => {
    const transaction = db.transaction(STORE_NAME, "readwrite");
    transaction.objectStore(STORE_NAME).put(value, DRAFT_KEY);
    transaction.oncomplete = () => resolve();
    transaction.onerror = () => reject(transaction.error ?? new Error("保存海报草稿失败"));
    transaction.onabort = () => reject(transaction.error ?? new Error("保存海报草稿被中止"));
  });
}

export async function clearCoverDraft(): Promise<void> {
  const db = await openDatabase();
  await new Promise<void>((resolve, reject) => {
    const transaction = db.transaction(STORE_NAME, "readwrite");
    transaction.objectStore(STORE_NAME).delete(DRAFT_KEY);
    transaction.oncomplete = () => resolve();
    transaction.onerror = () => reject(transaction.error ?? new Error("清空海报草稿失败"));
    transaction.onabort = () => reject(transaction.error ?? new Error("清空海报草稿被中止"));
  });
}
