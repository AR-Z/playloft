import { useSyncExternalStore } from "react";

// The play queue lives outside React so it and the URL always change together.

export type Entry = { key: number; id: string; /** Put there by hand, so it survives turning shuffle off. */ added?: boolean };
export type Repeat = "off" | "all" | "one";
type Queue = {
  entries: Entry[];
  at: number;
  /** The folder's own order, to return to when shuffle goes off. */
  base: string[];
  shuffle: boolean;
  repeat: Repeat;
  playing: boolean;
  /** What the list is called, such as an album or a playlist. */
  source: string;
  /** Pause at this time, or when the current track ends. */
  sleep: number | "track" | null;
  /** Seconds that one song fades into the next. */
  crossfade: number;
};

const stored = (k: string) => {
  try {
    return localStorage.getItem(k);
  } catch {
    return null;
  }
};
const store = (k: string, v: string) => {
  try {
    localStorage.setItem(k, v);
  } catch {
    /* private browsing: the choice lasts until the page closes */
  }
};

let queue: Queue = {
  entries: [],
  at: 0,
  base: [],
  playing: false,
  source: "",
  sleep: null,
  crossfade: Math.min(12, Number(stored("playloft.crossfade")) || 0),
  shuffle: stored("playloft.shuffle") === "on",
  repeat: (["all", "one"].includes(stored("playloft.repeat") ?? "") ? stored("playloft.repeat") : "off") as Repeat,
};
const listeners = new Set<() => void>();
function set(changes: Partial<Queue>) {
  queue = { ...queue, ...changes };
  listeners.forEach((l) => l());
}

let lastKey = 0;
const entry = (id: string, added = false): Entry => ({ key: ++lastKey, id, added });

function shuffled<T>(list: T[]) {
  const out = [...list];
  for (let i = out.length - 1; i > 0; i--) {
    const j = Math.floor(Math.random() * (i + 1));
    [out[i], out[j]] = [out[j], out[i]];
  }
  return out;
}

export const getQueue = () => queue;
export const useQueue = () =>
  useSyncExternalStore(
    (l) => (listeners.add(l), () => listeners.delete(l)),
    () => queue,
  );

/** Starts a list at one track. Shuffled, the rest of the list still plays, in random order. */
export function startQueue(ids: string[], id: string, source = "") {
  set({ source });
  if (queue.shuffle) {
    set({ base: ids, at: 0, entries: [entry(id), ...shuffled(ids.filter((i) => i !== id)).map((i) => entry(i))] });
  } else {
    set({ base: ids, at: Math.max(0, ids.indexOf(id)), entries: ids.map((i) => entry(i)) });
  }
}

export const setSleep = (sleep: Queue["sleep"]) => set({ sleep });
export const setCrossfade = (crossfade: number) => (store("playloft.crossfade", String(crossfade)), set({ crossfade }));
export const setPlaying = (playing: boolean) => set({ playing });
export const jumpTo = (at: number) => set({ at });

/** Where the next track is, or -1 at the end. Files that left the library are skipped. */
export function nextIndex(known: (id: string) => boolean) {
  for (let i = queue.at + 1; i < queue.entries.length; i++) if (known(queue.entries[i].id)) return i;
  if (queue.repeat === "all") return queue.entries.findIndex((e) => known(e.id));
  return -1;
}
export function previousIndex(known: (id: string) => boolean) {
  for (let i = queue.at - 1; i >= 0; i--) if (known(queue.entries[i].id)) return i;
  return -1;
}

export function enqueue(id: string, where: "next" | "last") {
  const entries = [...queue.entries];
  entries.splice(where === "next" ? queue.at + 1 : entries.length, 0, entry(id, true));
  set({ entries });
}

export function removeEntry(key: number) {
  set({ entries: queue.entries.filter((e, i) => e.key !== key || i === queue.at) });
}

/** Moves an upcoming track; both positions count from the one after the current track. */
export function moveUpcoming(from: number, to: number) {
  const first = queue.at + 1;
  const last = queue.entries.length - first - 1;
  to = Math.max(0, Math.min(last, to));
  if (from === to) return;
  const entries = [...queue.entries];
  const [moved] = entries.splice(first + from, 1);
  entries.splice(first + to, 0, { ...moved, added: true });
  set({ entries });
}

export function setShuffle(on: boolean) {
  store("playloft.shuffle", on ? "on" : "off");
  const done = queue.entries.slice(0, queue.at + 1);
  const rest = queue.entries.slice(queue.at + 1);
  if (on) return set({ shuffle: true, entries: [...done, ...shuffled(rest)] });
  // A track added by hand is not in the folder's order: carry on from the last one that was.
  const last = done.findLast((e) => queue.base.includes(e.id))?.id ?? "";
  const added = rest.filter((e) => e.added);
  const following = queue.base.slice(queue.base.indexOf(last) + 1).filter((id) => !added.some((e) => e.id === id));
  set({ shuffle: false, entries: [...done, ...added, ...following.map((id) => entry(id))] });
}

export function cycleRepeat() {
  const repeat = ({ off: "all", all: "one", one: "off" } as const)[queue.repeat];
  store("playloft.repeat", repeat);
  set({ repeat });
}

export const savedVolume = () => {
  const v = Number(stored("playloft.volume") ?? 1);
  return v >= 0 && v <= 1 ? v : 1;
};
export const saveVolume = (v: number) => store("playloft.volume", String(v));
