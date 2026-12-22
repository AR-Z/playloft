import { useEffect, useState } from "react";
import { type Item, type Remote, type RemoteTrack, api, message } from "./lib";

// What Stremio add-ons offer, as the host passes it on.

type Extra = { name: string; isRequired?: boolean; options?: string[] | null };
export type AddonCatalog = {
  type: string;
  id: string;
  name?: string;
  extra?: Extra[];
  // Older add-ons say it this way.
  extraSupported?: string[];
  extraRequired?: string[];
  genres?: string[];
};
type Resource = string | { name: string; types?: string[]; idPrefixes?: string[] | null };
export type Addon = {
  id: string;
  name: string;
  version: string;
  description: string;
  logo: string;
  types: string[];
  idPrefixes: string[];
  resources: Resource[];
  catalogs: AddonCatalog[];
  adult: boolean;
  configure?: string;
};
export type Preview = { id: string; type: string; name: string; poster: string; shape: string; year: string; overview: string };
export type Video = {
  id: string;
  title: string;
  season: number;
  episode: number;
  released: string;
  overview: string;
  thumbnail: string;
  streams?: Stream[];
};
export type Meta = Preview & {
  background: string;
  runtime: string;
  genres: string[];
  cast: string[];
  director: string[];
  rating: string;
  video: string;
  videos: Video[];
};
export type Stream = {
  kind: "play" | "youtube" | "web" | "torrent";
  id?: string;
  url?: string;
  name: string;
  title: string;
  group: string;
  size?: number;
  subtitles?: RemoteTrack[];
};

/** Whether an add-on answers this kind of question about this title. */
export function answers(a: Addon, resource: string, type: string, id: string) {
  return a.resources.some((r) => {
    const own = typeof r === "string" ? { name: r } : r;
    if (own.name !== resource) return false;
    const prefixes = own.idPrefixes ?? a.idPrefixes;
    return (own.types ?? a.types).includes(type) && (!prefixes.length || prefixes.some((p) => id.startsWith(p)));
  });
}

export function extraOf(c: AddonCatalog, name: string): Extra | undefined {
  const e = c.extra?.find((x) => x.name === name);
  if (e) return name === "genre" && !e.options ? { ...e, options: c.genres } : e;
  if (c.extraSupported?.includes(name)) return { name, isRequired: c.extraRequired?.includes(name), options: name === "genre" ? c.genres : undefined };
}

const required = (c: AddonCatalog) => [...(c.extra ?? []).filter((e) => e.isRequired).map((e) => e.name), ...(c.extraRequired ?? [])];
/** Catalogs that can be shown without typing something first. */
export const browsable = (c: AddonCatalog) => required(c).every((n) => n === "genre" && extraOf(c, "genre")?.options?.length);
export const searchable = (c: AddonCatalog) => !!extraOf(c, "search") && required(c).every((n) => n === "search");
/** The choice to begin with, for catalogs that insist on one. */
export const firstGenre = (c: AddonCatalog) => (required(c).includes("genre") ? (extraOf(c, "genre")?.options?.[0] ?? "") : "");

export const ask = <T,>(addon: string, resource: string, type: string, id: string, extra: Record<string, string> = {}) =>
  api<T>("GET", `/addons/ask/${addon}/${resource}?${new URLSearchParams({ type, id, ...extra })}`);

/** Loads something, and forgets the answer when the question has changed by then. */
export function useAnswer<T>(key: string | null, load: () => Promise<T>) {
  const [state, setState] = useState<{ key: string; data?: T; error?: string }>();
  useEffect(() => {
    if (key === null) return;
    let gone = false;
    load().then(
      (data) => !gone && setState({ key, data }),
      (e) => !gone && setState({ key, error: message(e) }),
    );
    return () => {
      gone = true;
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [key]);
  const now = state?.key === key ? state : undefined;
  return { data: now?.data, error: now?.error, loading: key !== null && !now };
}

const typeNames: Record<string, string> = { movie: "Movies", series: "Shows", channel: "Channels", tv: "Live TV", anime: "Anime", other: "Other" };
export const typeName = (t: string) => typeNames[t] ?? t.charAt(0).toUpperCase() + t.slice(1);

/** The previews seen last, so a page has a name and a picture before its details arrive. */
export const previews = new Map<string, Preview>();
export const metaKey = (m: { type: string; id: string }) => `x:${m.type}:${m.id}`;

export type Playing = { addon: string; group: string; meta: Meta; video: Video; item: Item };

/** A movie has no list of videos: it is the video. */
export const videosOf = (m: Meta): Video[] =>
  m.videos.length
    ? [...m.videos].sort((a, b) => (a.season || 1e6) - (b.season || 1e6) || a.episode - b.episode || Date.parse(b.released) - Date.parse(a.released) || 0)
    : [{ id: m.video || m.id, title: m.name, season: 0, episode: 0, released: "", overview: "", thumbnail: "" }];

export function remoteItem(id: string, r: Remote): Item {
  return {
    id, kind: "video", title: r.title, file: "", group: "", format: "", mime: "", size: 0, modified: "", hasArt: false, subtitles: false,
    type: r.show ? "episode" : "movie", show: r.show, season: r.season, episode: r.episode, art: r.poster || undefined, remote: r,
  };
}

const describe = (meta: Meta, v: Video): Remote => ({
  type: meta.type,
  id: meta.id,
  video: v.id,
  title: v.title || meta.name,
  ...(meta.videos.length && { show: meta.name, season: v.season, episode: v.episode }),
  poster: v.thumbnail || meta.poster,
});
export const upcoming = (meta: Meta, v: Video) => remoteItem(v.id, describe(meta, v));

export async function openStream(addon: string, stream: Stream, meta: Meta, video: Video): Promise<Playing> {
  const s = await api<{ hls: boolean; format: string; mime: string }>("GET", `/addons/source/${stream.id}`);
  const item: Item = {
    ...upcoming(meta, video),
    id: stream.id!,
    format: s.format,
    mime: s.mime,
    hls: s.hls ? `/api/addons/hls/${stream.id}/0` : undefined,
    tracks: stream.subtitles,
  };
  return { addon, group: stream.group, meta, video, item };
}
