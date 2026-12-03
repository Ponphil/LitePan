export interface ExternalPlayer {
  id: string;
  name: string;
  /** 播放器图标资源；没有时回退到通用播放图标。 */
  iconSrc?: string;
  /** 把 http(s) 播放地址转换为播放器协议地址。 */
  buildURL: (playURL: string) => string;
}

/**
 * 外部播放器清单。新增播放器时只需在这里加一项：
 * 例如 VLC: buildURL: (url) => `vlc://${url}`。
 * 剧集在分集列表里逐集调用，电影在详情头部调用。
 */
export const externalPlayers: readonly ExternalPlayer[] = [
  {
    id: "potplayer",
    name: "PotPlayer",
    iconSrc: "/logos/potplayer.png",
    buildURL: (playURL) => `potplayer://${playURL}`,
  },
  {
    id: "iina",
    name: "IINA",
    iconSrc: "/logos/iina.png",
    buildURL: (playURL) => `iina://weblink?url=${encodeURIComponent(playURL)}`,
  },
  {
    id: "figplayer",
    name: "Fig Player",
    iconSrc: "/logos/figplayer.png",
    buildURL: (playURL) => `figplayer://weblink?url=${encodeURIComponent(playURL)}`,
  },
  {
    id: "infuse",
    name: "Infuse",
    iconSrc: "/logos/infuse.png",
    buildURL: (playURL) => `infuse://x-callback-url/play?url=${encodeURIComponent(playURL)}`,
  },
  {
    id: "vidhub",
    name: "VidHub",
    iconSrc: "/logos/vidhub.png",
    buildURL: (playURL) => `open-vidhub://x-callback-url/play?url=${encodeURIComponent(playURL)}`,
  },
];

/** 把后端返回的相对播放地址补成当前站点的绝对 http(s) 地址。 */
export function resolvePlayURL(raw?: string): string {
  const value = (raw ?? "").trim();
  if (!value) return "";
  try {
    const url = new URL(value, window.location.origin);
    if (url.protocol !== "http:" && url.protocol !== "https:") return "";
    return url.toString();
  } catch {
    return "";
  }
}

/** 打开外部播放器；返回 false 表示没有可用的播放地址。 */
export function openInExternalPlayer(player: ExternalPlayer, raw?: string): boolean {
  const playURL = resolvePlayURL(raw);
  if (!playURL) return false;
  const link = document.createElement("a");
  link.href = player.buildURL(playURL);
  link.rel = "noopener";
  link.style.display = "none";
  document.body.appendChild(link);
  link.click();
  link.remove();
  return true;
}
