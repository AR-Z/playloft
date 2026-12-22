import { createContext, useContext } from "react";
import { type Detail, type Item, type Library, type Person, type Playlist, type Progress, api, artUrl, pictureUrl } from "./lib";
import type { Addon, Playing } from "./plugins";

// Turns the host's flat list of files into movies, shows, albums and artists.

const natural = new Intl.Collator(undefined, { numeric: true, sensitivity: "base" });
const bare = (s: string) => s.replace(/^(the|a|an)\s+/i, "");
export const byTitle = (a: { title: string }, b: { title: string }) => natural.compare(bare(a.title), bare(b.title));

export type Work = {
  key: string;
  kind: "movie" | "show" | "album" | "artist";
  title: string;
  year?: number;
  artist?: string;
  artistKey?: string;
  detail?: Detail;
  picture?: string;
  /** In playing order. */
  items: Item[];
  added: number;
};
export type Group = { name: string; items: Item[] };
export type Catalog = {
  items: Map<string, Item>;
  works: Map<string, Work>;
  movies: Work[];
  shows: Work[];
  albums: Work[];
  artists: Work[];
  clips: Item[];
  tracks: Item[];
};

export const episodeName = (i: Item) => (i.season ? `S${i.season} E${i.episode}` : `Episode ${i.episode}`);

export function buildCatalog(library: Library | undefined): Catalog {
  const { items: raw = [], details = {} } = library ?? {};
  const works = new Map<string, Work>();
  const items = new Map<string, Item>();
  const clips: Item[] = [];
  const tracks: Item[] = [];
  const add = (key: string, i: Item, start: () => Omit<Work, "key" | "items" | "added" | "detail" | "picture">) => {
    let w = works.get(key);
    if (!w) {
      const detail = details[key];
      const s = start();
      w = { ...s, title: detail?.title || s.title, year: detail?.year || s.year, key, detail, picture: pictureUrl(key, detail), items: [], added: 0 };
      works.set(key, w);
    }
    w.items.push(i);
    w.added = Math.max(w.added, Date.parse(i.modified));
  };
  for (const from of raw) {
    const i = { ...from, art: from.hasArt ? artUrl(from) : undefined };
    items.set(i.id, i);
    if (i.type === "clip") clips.push(i);
    else if (i.type === "movie") add(i.work!, i, () => ({ kind: "movie", title: i.title, year: i.year }));
    else if (i.type === "episode") {
      i.title = details[i.work!]?.episodes?.[`${i.season ?? 0}-${i.episode}`]?.title || i.title;
      add(i.work!, i, () => ({ kind: "show", title: i.show!, year: i.year }));
    } else {
      tracks.push(i);
      // A track without an album goes with the others from its folder.
      const key = i.work || `folder:${i.group}`;
      i.art ??= pictureUrl(key, details[key]);
      add(key, i, () => ({ kind: "album", title: i.album || i.group, artist: i.work ? i.albumArtist : undefined, artistKey: i.artistKey, year: i.year }));
      if (i.artistKey) add(i.artistKey, i, () => ({ kind: "artist", title: i.albumArtist! }));
    }
  }
  for (const w of works.values()) {
    w.items.sort(
      (a, b) =>
        (w.kind === "artist" ? (a.year ?? 0) - (b.year ?? 0) || natural.compare(a.album ?? "", b.album ?? "") : 0) ||
        (a.season ?? 0) - (b.season ?? 0) ||
        (a.episode ?? 0) - (b.episode ?? 0) ||
        (a.disc ?? 0) - (b.disc ?? 0) ||
        (a.track ?? 0) - (b.track ?? 0) ||
        natural.compare(a.file, b.file),
    );
    if (w.kind !== "movie") w.picture ??= w.items.find((i) => i.art)?.art;
  }
  const of = (kind: Work["kind"]) => [...works.values()].filter((w) => w.kind === kind).sort(byTitle);
  return { items, works, movies: of("movie"), shows: of("show"), albums: of("album"), artists: of("artist"), clips, tracks };
}

export function byFolder(items: Item[]): Group[] {
  const groups = new Map<string, Item[]>();
  for (const i of [...items].sort((a, b) => natural.compare(a.group, b.group) || natural.compare(a.file, b.file)))
    groups.set(i.group, [...(groups.get(i.group) ?? []), i]);
  return [...groups].map(([name, list]) => ({ name, items: list }));
}

/** What plays around a video: the show's episodes, or the folder's clips. A movie stands alone. */
export function around(c: Catalog, i: Item): Item[] {
  if (i.type === "movie") return [i];
  if (i.type === "episode") return c.works.get(i.work!)?.items ?? [i];
  return byFolder(c.clips).find((g) => g.name === i.group)?.items ?? [i];
}

export const finished = (p?: Progress) => !!p?.duration && p.position / p.duration > 0.95;

/** The episode to go on with: the one after the last that was watched. */
export function upNext(show: Work, progress: Record<string, Progress>) {
  const seen = show.items.filter((i) => progress[i.id]).sort((a, b) => Date.parse(progress[b.id].at) - Date.parse(progress[a.id].at))[0];
  if (!seen) return show.items[0];
  if (!finished(progress[seen.id])) return seen;
  return show.items[show.items.indexOf(seen) + 1] ?? show.items[0];
}

// ---- What every page can reach ----

export type Shelf = {
  library: Library;
  catalog: Catalog;
  isOwner: boolean;
  playing?: string;
  addons: Addon[];
  reloadAddons: () => Promise<void>;
  /** Plays a plugin's stream; nothing stops it. */
  playRemote: (p: Playing | undefined) => void;
  reload: () => void;
  changePerson: (fn: (p: Person) => Person) => void;
};
export const ShelfContext = createContext<Shelf | null>(null);
export const useShelf = () => useContext(ShelfContext)!;

/** Favorites and playlists change here at once; the host is told right after. */
export function usePerson() {
  const { library, changePerson, reload } = useShelf();
  const { person } = library;
  const undoOnError = (p: Promise<unknown>) => p.catch(() => reload());
  return {
    person,
    toggleFavorite(id: string) {
      const on = !person.favorites.includes(id);
      changePerson((p) => ({ ...p, favorites: on ? [...p.favorites, id] : p.favorites.filter((f) => f !== id) }));
      void undoOnError(api("PUT", `/favorites/${id}`, { on }));
    },
    async createPlaylist(name: string, items: string[]) {
      const made = await api<Playlist>("POST", "/playlists", { name, items });
      changePerson((p) => ({ ...p, playlists: [...p.playlists, made] }));
      return made;
    },
    savePlaylist(l: Playlist) {
      changePerson((p) => ({ ...p, playlists: p.playlists.map((o) => (o.id === l.id ? l : o)) }));
      return undoOnError(api("PUT", `/playlists/${l.id}`, l));
    },
    async removePlaylist(id: string) {
      await api("DELETE", `/playlists/${id}`);
      changePerson((p) => ({ ...p, playlists: p.playlists.filter((l) => l.id !== id) }));
    },
  };
}
