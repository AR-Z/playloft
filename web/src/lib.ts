import { useCallback, useEffect, useRef, useState, useSyncExternalStore } from "react";

export type Item = {
  id: string;
  kind: "video" | "audio";
  title: string;
  file: string;
  artist?: string;
  album?: string;
  group: string;
  format: string;
  mime: string;
  size: number;
  modified: string;
  hasArt: boolean;
  subtitles: boolean;
  type: "movie" | "episode" | "clip" | "track";
  /** Key of the movie, show or album this belongs to. */
  work?: string;
  year?: number;
  show?: string;
  season?: number;
  episode?: number;
  albumArtist?: string;
  artistKey?: string;
  disc?: number;
  track?: number;
  genre?: string;
  /** Picture to show for this file; filled in when the library loads. */
  art?: string;
  /** Set for videos from plugins, which are not files on the host. */
  remote?: Remote;
  /** Address of a stream that is already in HLS form. */
  hls?: string;
  tracks?: RemoteTrack[];
};
export type RemoteTrack = { id: string; lang: string; label?: string };
export type Remote = { type: string; id: string; video: string; title: string; show?: string; season?: number; episode?: number; poster?: string };
export type Detail = {
  title?: string;
  year?: number;
  line?: string;
  overview?: string;
  genres?: string[];
  image?: string;
  source?: string;
  link?: string;
  episodes?: Record<string, { title: string; overview?: string; date?: string }>;
};
export type Profile = { id: string; name: string; color: string; /** Changes along with the picture. */ photo?: string };
/** The same colors as profileColors on the host. */
export const profileColors = [
  ["#e4572e", "Orange"], ["#0f7a61", "Green"], ["#c98a1b", "Gold"], ["#7a4b8f", "Purple"],
  ["#2f6fa8", "Blue"], ["#b23a5e", "Berry"], ["#4d7a2a", "Moss"], ["#5a5fc0", "Violet"],
] as const;
export type Playlist = { id: string; name: string; items: string[] };
export type Person = { progress: Record<string, Progress>; favorites: string[]; playlists: Playlist[] };
export type Progress = { position: number; duration: number; at: string; remote?: Remote };
export type Library = {
  items: Item[];
  missing: string[] | null;
  scanning: boolean;
  scannedAt: string;
  folderCount: number;
  details: Record<string, Detail>;
  person: Person;
  /** Whether the host can convert files that a device cannot play. */
  converter: boolean;
  canUpload: boolean;
};
export type Session = { hostName: string; hasPassword: boolean; signedIn: boolean; role?: "owner" | "viewer"; profiles?: Profile[]; profile?: string };
export type Device = { id: string; name: string; role: string; lastSeen: string; current: boolean };
export type Settings = {
  name: string;
  folders: string[];
  publicUrl: string;
  hasPassword: boolean;
  devices: Device[];
  addresses: string[];
  profiles: Profile[];
  converter: boolean;
  desktop: boolean;
  options: { allowUploads: boolean; lookup: boolean; autostart: boolean };
};

export class ApiError extends Error {
  constructor(
    message: string,
    readonly status: number,
  ) {
    super(message);
  }
}

export async function api<T = void>(method: string, path: string, body?: unknown): Promise<T> {
  const res = await ask(method, path, body);
  return res.status === 204 ? (undefined as T) : res.json();
}

async function ask(method: string, path: string, body?: unknown, tag?: string): Promise<Response> {
  let res: Response;
  try {
    res = await fetch(`/api${path}`, {
      method,
      headers: { ...(body !== undefined && { "Content-Type": "application/json" }), ...(tag && { "If-None-Match": tag }) },
      body: body === undefined ? undefined : JSON.stringify(body),
    });
  } catch {
    throw new ApiError("Can’t reach the host. Check that Playloft is open on that computer and you’re on the same network.", 0);
  }
  if (!res.ok && res.status !== 304) {
    const j = await res.json().catch(() => ({}));
    throw new ApiError(j.error ?? `The host answered with error ${res.status}. Try again.`, res.status);
  }
  return res;
}

/** Keeps the parts of an answer that did not change, so nothing that shows them has to draw again. */
function keepSame<T>(old: T | undefined, now: T): T {
  if (!old || !now || typeof old !== "object" || typeof now !== "object" || Array.isArray(now)) return now;
  const out = { ...now };
  for (const k in out) if (typeof out[k] === "object" && JSON.stringify(old[k]) === JSON.stringify(out[k])) out[k] = old[k];
  return out;
}

export const message = (e: unknown) => (e instanceof Error ? e.message : String(e));

/** Where to go to play something. */
export const playTo = (i: Item): Record<string, string | null> =>
  i.remote ? { open: `x:${i.remote.type}:${i.remote.id}`, watch: i.remote.video, season: null, q: null } : { play: i.id };

export const streamUrl = (id: string) => `/api/stream/${id}`;
export const artUrl = (it: Item) => `/api/art/${it.id}?v=${Date.parse(it.modified)}`;
export const pictureUrl = (key: string, d?: Detail) => (d?.image ? `/api/picture?key=${encodeURIComponent(key)}&v=${d.image}` : undefined);

// ---- URL state: every view, filter and open item can be linked to. ----

const listeners = new Set<() => void>();
const notify = () => listeners.forEach((l) => l());
window.addEventListener("popstate", notify);

export function hrefWith(changes: Record<string, string | null>) {
  const p = new URLSearchParams(location.search);
  for (const [k, v] of Object.entries(changes)) v ? p.set(k, v) : p.delete(k);
  const s = p.toString();
  return s ? `/?${s}` : "/";
}

export function navigate(changes: Record<string, string | null>, replace = false) {
  history[replace ? "replaceState" : "pushState"](null, "", hrefWith(changes));
  notify();
  if ("open" in changes || "type" in changes || "view" in changes) scrollTo(0, 0);
}

export function useQuery() {
  const search = useSyncExternalStore(
    (l) => (listeners.add(l), () => listeners.delete(l)),
    () => location.search,
  );
  return new URLSearchParams(search);
}

// ---- Data ----

export function useLoad<T>(path: string, pollMs = 0) {
  const [data, setData] = useState<T>();
  const [error, setError] = useState<ApiError>();
  const last = useRef<{ path: string; tag: string; data: T }>(undefined);
  const reload = useCallback(async () => {
    try {
      const old = last.current?.path === path ? last.current : undefined;
      const res = await ask("GET", path, undefined, old?.tag);
      if (res.status !== 304) last.current = { path, tag: res.headers.get("ETag") ?? "", data: keepSame(old?.data, (await res.json()) as T) };
      setData(last.current!.data);
      setError(undefined);
    } catch (e) {
      setError(e as ApiError);
    }
  }, [path]);
  useEffect(() => {
    void reload();
    if (!pollMs) return;
    const t = setInterval(() => document.visibilityState === "visible" && void reload(), pollMs);
    const onShow = () => document.visibilityState === "visible" && void reload();
    document.addEventListener("visibilitychange", onShow);
    return () => {
      clearInterval(t);
      document.removeEventListener("visibilitychange", onShow);
    };
  }, [reload, pollMs]);
  return { data, error, reload, setData };
}

// ---- Formatting ----

const units = ["byte", "kilobyte", "megabyte", "gigabyte", "terabyte"] as const;
export function formatSize(bytes: number) {
  let i = 0;
  while (bytes >= 1000 && i < units.length - 1) {
    bytes /= 1000;
    i++;
  }
  return new Intl.NumberFormat(undefined, {
    style: "unit",
    unit: units[i],
    maximumFractionDigits: bytes < 10 && i > 1 ? 1 : 0,
  }).format(bytes);
}

export function formatTime(s: number) {
  if (!Number.isFinite(s) || s < 0) return "–:––";
  const h = Math.floor(s / 3600);
  const m = Math.floor((s % 3600) / 60);
  const sec = String(Math.floor(s % 60)).padStart(2, "0");
  return h ? `${h}:${String(m).padStart(2, "0")}:${sec}` : `${m}:${sec}`;
}

const rel = new Intl.RelativeTimeFormat(undefined, { numeric: "auto" });
export function formatAgo(iso: string) {
  const mins = Math.round((Date.parse(iso) - Date.now()) / 60000);
  if (Math.abs(mins) < 60) return rel.format(mins, "minute");
  if (Math.abs(mins) < 1440) return rel.format(Math.round(mins / 60), "hour");
  return rel.format(Math.round(mins / 1440), "day");
}

/** Part watched, from 0 to 1; 0 when barely started or finished. */
export function resumeFraction(p?: Progress) {
  if (!p?.duration || p.position < 10) return 0;
  const f = p.position / p.duration;
  return f > 0.95 ? 0 : f;
}

type NativeShell = { webkit?: { messageHandlers?: { playloft?: { postMessage: (m: unknown) => void } } } };
const shell = (window as NativeShell).webkit?.messageHandlers?.playloft;
/** Returns to the iPhone app's list of hosts; undefined in a browser. */
export const changeHost = shell && (() => shell.postMessage("changeHost"));

/** Opens the files saved in the iPhone app; undefined in a browser. */
export const openSaved = shell && (() => shell.postMessage("downloads"));

const iphonePlays = { video: ["MP4", "M4V", "MOV"], audio: ["MP3", "M4A", "M4B", "AAC", "FLAC", "WAV", "AIF", "AIFF"] };
/** Saves a file in the iPhone app for offline use, converted when an iPhone needs that. */
export const saveOffline =
  shell &&
  ((it: Item, title = it.title) => {
    const fits = iphonePlays[it.kind].includes(it.format);
    const as = it.kind === "video" ? "mp4" : "mp3";
    shell.postMessage({
      action: "download",
      id: it.id,
      title,
      subtitle: it.artist ?? it.show ?? "",
      kind: it.kind,
      ext: fits ? it.format.toLowerCase() : as,
      url: new URL(fits ? streamUrl(it.id) : `${streamUrl(it.id)}?as=${as}`, location.href).href,
      art: it.art ? new URL(it.art, location.href).href : "",
    });
  });

export function deviceName() {
  const ua = navigator.userAgent;
  const os = /iPhone/.test(ua)
    ? "iPhone"
    : /iPad/.test(ua) || (/Mac/.test(ua) && navigator.maxTouchPoints > 1)
      ? "iPad"
      : /Android/.test(ua)
        ? "Android"
        : /Windows/.test(ua)
          ? "Windows"
          : /Mac/.test(ua)
            ? "Mac"
            : "Linux";
  const app = /PlayloftApp/.test(ua) ? "Playloft app" : /Edg/.test(ua) ? "Edge" : /Firefox/.test(ua) ? "Firefox" : /Chrome/.test(ua) ? "Chrome" : "Safari";
  return `${os}, ${app}`;
}
