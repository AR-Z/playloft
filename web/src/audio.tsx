import { type ComponentProps, type CSSProperties, type PointerEvent, type RefObject, useEffect, useRef, useState } from "react";
import { SaveLink } from "./cards";
import { usePerson } from "./catalog";
import { type Item, type Progress, formatTime, navigate, useLoad, useQuery } from "./lib";
import { CannotPlay, usePlayback } from "./player";
import {
  cycleRepeat,
  getQueue,
  jumpTo,
  moveUpcoming,
  nextIndex,
  previousIndex,
  removeEntry,
  saveVolume,
  savedVolume,
  setCrossfade,
  setPlaying,
  setShuffle,
  setSleep,
  startQueue,
  useQueue,
} from "./queue";
import { TVButton } from "./tv";
import { placeMenu } from "./dropdown";
import { Button, Dialog, DialogBody, DialogFooter, DialogTitle, Icon, IconButton } from "./ui";

type AudioPlayerProps = {
  item: Item;
  items: Map<string, Item>;
  /** The album's tracks in order: what plays when a link opens a track. */
  album: string[];
  source: string;
  converter: boolean;
  progress?: Progress;
  onProgress: (id: string, p: Progress) => void;
  onClose: () => void;
};

// iPhones leave volume to the hardware buttons and ignore changes made by a page.
const canSetVolume = (() => {
  const a = new Audio();
  a.volume = 0.5;
  return a.volume === 0.5;
})();

const LONG = 20 * 60; // audiobooks and long mixes resume; songs start from the top

export function AudioPlayer({ item, items, album, source, converter, progress, onProgress, onClose }: AudioPlayerProps) {
  const queue = useQueue();
  const query = useQuery();
  const open = query.get("now") === "1";
  const panel = open ? query.get("panel") : null;
  const known = (id: string) => items.has(id);

  // Picking a track in the library starts a new queue; moving within the queue does not.
  useEffect(() => {
    const q = getQueue();
    if (q.entries[q.at]?.id !== item.id) startQueue(album, item.id, source);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [item.id]);

  const go = (at: number) => {
    const target = getQueue().entries[at];
    if (!target) return;
    jumpTo(at);
    if (target.id === item.id) restart();
    else navigate({ play: target.id }, true);
  };
  const restart = () => {
    if (!ref.current) return;
    ref.current.currentTime = 0;
    ref.current.play().catch(() => {});
  };
  const next = () => go(nextIndex(known));
  const skip = () => (stopFade(), next());
  const previous = () => {
    stopFade();
    const at = previousIndex(known);
    if (at < 0 || (ref.current?.currentTime ?? 0) > 3) restart();
    else go(at);
  };
  const hasNext = nextIndex(known) >= 0;

  const { ref, failed } = usePlayback({
    item,
    onProgress,
    converter,
    progress: (progress?.duration ?? 0) > LONG ? progress : undefined,
    previous,
    next: hasNext ? skip : undefined,
    onEnded: () => {
      const { sleep, repeat } = getQueue();
      if (sleep === "track") return setSleep(null);
      if (repeat === "one") restart();
      else next();
    },
  });

  const [paused, setPaused] = useState(true);
  const [time, setTime] = useState(0);
  const [duration, setDuration] = useState(NaN);
  const [volume, setVolume] = useState(savedVolume);
  useEffect(() => {
    if (ref.current && canSetVolume && !fade.current) ref.current.volume = volume;
  }, [volume, ref]);
  useEffect(() => () => (stopFade(), setPlaying(false)), []);

  // Crossfade: a second element plays out the end of this song while the next one comes in.
  const fade = useRef<{ tail: HTMLAudioElement; timer: number; from: string } | null>(null);
  const latestVolume = useRef(volume);
  latestVolume.current = volume;
  function stopFade() {
    if (!fade.current) return;
    fade.current.tail.pause();
    clearInterval(fade.current.timer);
    fade.current = null;
    if (ref.current) ref.current.volume = latestVolume.current;
  }
  const maybeFade = (el: HTMLAudioElement) => {
    const { crossfade, repeat, sleep } = getQueue();
    const left = el.duration - el.currentTime;
    if (!canSetVolume || !crossfade || fade.current || el.paused || !hasNext || repeat === "one" || sleep === "track") return;
    if (!(left <= crossfade) || left < 0.5 || el.duration < crossfade * 3) return;
    const tail = new Audio(el.currentSrc);
    tail.volume = el.volume;
    tail.currentTime = el.currentTime;
    const mine = { tail, timer: 0, from: item.id };
    fade.current = mine;
    tail.addEventListener("playing", () => {
      if (fade.current !== mine || ref.current?.paused) return stopFade();
      const began = performance.now();
      el.volume = 0;
      next();
      mine.timer = window.setInterval(() => {
        const k = Math.min(1, (performance.now() - began) / 1000 / crossfade);
        tail.volume = latestVolume.current * Math.cos((k * Math.PI) / 2);
        if (ref.current) ref.current.volume = latestVolume.current * Math.sin((k * Math.PI) / 2);
        if (k === 1) stopFade();
      }, 60);
    }, { once: true });
    tail.play().catch(stopFade);
  };

  // The sleep timer.
  const { sleep } = queue;
  useEffect(() => {
    if (typeof sleep !== "number") return;
    const t = setInterval(() => {
      if (Date.now() < sleep) return;
      setSleep(null);
      stopFade();
      ref.current?.pause();
    }, 1000);
    return () => clearInterval(t);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [sleep]);

  const toggle = () => {
    stopFade();
    const el = ref.current;
    if (el) el.paused ? el.play().catch(() => {}) : el.pause();
  };
  const seek = (t: number) => {
    stopFade();
    setTime(t);
    if (ref.current) ref.current.currentTime = t;
  };

  // The space bar plays and pauses, unless something else on the page wants it.
  const latestToggle = useRef(toggle);
  latestToggle.current = toggle;
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      const t = e.target as HTMLElement;
      if (e.key !== " " || e.repeat || t.closest("button, a, input, textarea, select")) return;
      e.preventDefault();
      latestToggle.current();
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, []);

  const parts = { item, paused, time, duration, volume, hasNext, toggle, seek, next: skip, previous, setVolume, converter };
  return (
    <>
      <audio
        ref={ref as RefObject<HTMLAudioElement>}
        onPlay={() => (setPaused(false), setPlaying(true))}
        onPause={() => (setPaused(true), setPlaying(false))}
        onTimeUpdate={(e) => (setTime(e.currentTarget.currentTime), maybeFade(e.currentTarget))}
        onDurationChange={(e) => setDuration(e.currentTarget.duration)}
      />
      <MiniPlayer {...parts} failed={failed} />
      <NowPlaying {...parts} failed={failed} open={open} panel={panel} audio={ref} onStop={onClose}>
        {panel === "lyrics" && <Lyrics key={item.id} id={item.id} time={time} onSeek={(t) => (seek(t), paused && toggle())} />}
        {panel === "queue" && <Upcoming items={items} source={queue.source || source} queue={queue} onPick={(at) => (stopFade(), go(at))} />}
      </NowPlaying>
    </>
  );
}

type Parts = {
  item: Item;
  paused: boolean;
  time: number;
  duration: number;
  volume: number;
  hasNext: boolean;
  converter: boolean;
  toggle: () => void;
  seek: (t: number) => void;
  next: () => void;
  previous: () => void;
  setVolume: (v: number) => void;
};

// ---- Shared pieces ----

export function Artwork({ item, size, ...props }: ComponentProps<"span"> & { item: Item; size: number }) {
  return (
    <span data-slot="artwork" data-state={item.art ? "image" : "blank"} {...props}>
      {item.art ? <img src={item.art} alt="" width={size} height={size} draggable={false} /> : <Icon name="note" />}
    </span>
  );
}

function Slider({ value, max, ...props }: Omit<ComponentProps<"input">, "value" | "max"> & { value: number; max: number }) {
  const filled = max > 0 ? Math.min(100, (value / max) * 100) : 0;
  return (
    <input type="range" data-slot="slider" min={0} max={max || 1} value={value} style={{ "--filled": `${filled}%` } as CSSProperties} {...props} />
  );
}

function Transport({ paused, hasNext, toggle, next, previous }: Pick<Parts, "paused" | "hasNext" | "toggle" | "next" | "previous">) {
  return (
    <div data-slot="transport">
      <IconButton aria-label="Previous Track" onClick={previous}>
        <Icon name="rewind" />
      </IconButton>
      <IconButton className="main" aria-label={paused ? "Play" : "Pause"} onClick={toggle}>
        <Icon name={paused ? "play" : "pause"} />
      </IconButton>
      <IconButton aria-label="Next Track" disabled={!hasNext} onClick={next}>
        <Icon name="forward" />
      </IconButton>
    </div>
  );
}

function Volume({ volume, setVolume }: Pick<Parts, "volume" | "setVolume">) {
  if (!canSetVolume) return null;
  return (
    <div data-slot="volume">
      <Icon name="quiet" />
      <Slider
        aria-label="Volume"
        aria-valuetext={`${Math.round(volume * 100)}%`}
        max={1}
        step={0.01}
        value={volume}
        onChange={(e) => (setVolume(Number(e.target.value)), saveVolume(Number(e.target.value)))}
      />
      <Icon name="loud" />
    </div>
  );
}

function ShuffleRepeat() {
  const { shuffle, repeat } = useQueue();
  return (
    <>
      <IconButton className="toggle" aria-label="Shuffle" aria-pressed={shuffle} onClick={() => setShuffle(!shuffle)}>
        <Icon name="shuffle" />
      </IconButton>
      <IconButton
        className="toggle"
        aria-label={{ off: "Repeat: Off", all: "Repeat: All", one: "Repeat: This Track" }[repeat]}
        aria-pressed={repeat !== "off"}
        onClick={cycleRepeat}
      >
        <Icon name="repeat" />
        {repeat === "one" && <span className="badge" aria-hidden="true">1</span>}
      </IconButton>
    </>
  );
}

const togglePanel = (panel: string | null, to: string) => navigate({ now: "1", panel: panel === to ? null : to }, true);

// ---- Mini player ----

function MiniPlayer({ failed, ...p }: Parts & { failed: boolean }) {
  return (
    <section data-slot="mini-player" aria-label="Player">
      <div className="wide-only">
        <ShuffleRepeat />
      </div>
      <Transport {...p} />
      <button type="button" data-slot="mini-now" onClick={() => navigate({ now: "1" })}>
        <Artwork item={p.item} size={44} />
        <span>
          <strong>{p.item.title}</strong>
          <small>{failed ? `Can’t play this ${p.item.format} file` : p.item.artist || p.item.album || "Playing"}</small>
        </span>
        <span className="visually-hidden">Open Now Playing</span>
        <span data-slot="mini-progress" aria-hidden="true">
          <span style={{ transform: `scaleX(${p.duration ? p.time / p.duration : 0})` }} />
        </span>
      </button>
      <div className="wide-only">
        <IconButton aria-label="Lyrics" onClick={() => navigate({ now: "1", panel: "lyrics" })}>
          <Icon name="lyrics" />
        </IconButton>
        <IconButton aria-label="Playing Next" onClick={() => navigate({ now: "1", panel: "queue" })}>
          <Icon name="queue" />
        </IconButton>
        <Volume {...p} />
      </div>
    </section>
  );
}

// ---- Now Playing ----

type NowPlayingProps = Parts & {
  failed: boolean;
  open: boolean;
  panel: string | null;
  audio: RefObject<HTMLMediaElement | null>;
  onStop: () => void;
  children: React.ReactNode;
};

type AirPlay = HTMLMediaElement & { webkitShowPlaybackTargetPicker?: () => void };

function NowPlaying({ open, panel, failed, audio, onStop, children, ...p }: NowPlayingProps) {
  const { item } = p;
  const { person, toggleFavorite } = usePerson();
  const { sleep, crossfade } = useQueue();
  const [options, setOptions] = useState(false);
  const favorite = person.favorites.includes(item.id);
  const dialog = useRef<HTMLDialogElement>(null);
  const close = () => navigate({ now: null, panel: null });
  useEffect(() => {
    const d = dialog.current;
    if (open && !d?.open) d?.showModal();
    if (!open && d?.open) d.close();
  }, [open]);

  // Pull the artwork down to put the player away.
  const pull = useRef<number | null>(null);
  const [pulled, setPulled] = useState(0);
  const drag = {
    onPointerDown: (e: PointerEvent<HTMLElement>) => {
      if (e.pointerType === "mouse") return;
      pull.current = e.clientY;
      e.currentTarget.setPointerCapture(e.pointerId);
    },
    onPointerMove: (e: PointerEvent) => pull.current !== null && setPulled(Math.max(0, e.clientY - pull.current)),
    onPointerUp: () => {
      if (pull.current === null) return;
      pull.current = null;
      setPulled(0);
      if (pulled > 110) close();
    },
    onPointerCancel: () => ((pull.current = null), setPulled(0)),
  };
  const airplay = audio.current && "webkitShowPlaybackTargetPicker" in audio.current;

  return (
    <dialog
      ref={dialog}
      data-slot="now-playing"
      data-panel={panel ?? "none"}
      data-playing={!p.paused}
      data-pulling={pulled > 0 || undefined}
      aria-label="Now Playing"
      style={pulled ? { transform: `translateY(${pulled}px)` } : undefined}
      onClose={(e) => e.target === dialog.current && open && close()}
    >
      <div data-slot="now-backdrop" aria-hidden="true" key={item.id}>
        {item.art && [0, 1, 2].map((i) => <img key={i} src={item.art} alt="" width="300" height="300" />)}
      </div>
      <button type="button" data-slot="grabber" aria-label="Close Now Playing" onClick={close} {...drag}>
        <span aria-hidden="true" />
      </button>

      <div data-slot="now-layout">
        <Artwork item={item} size={600} {...drag} />
        <div data-slot="now-title">
          <div>
            <h2>{item.title}</h2>
            <p>{item.artist || item.album}</p>
          </div>
          <IconButton className="more favorite" aria-label="Favorite" aria-pressed={favorite} onClick={() => toggleFavorite(item.id)}>
            <Icon name="heart" />
          </IconButton>
          <MoreButton label={`More for ${item.title}`}>
            <button type="button" onClick={() => navigate({ addto: item.id, now: null, panel: null })}>
              <Icon name="plus" /> Add to Playlist…
            </button>
            {item.work && (
              <button type="button" onClick={() => navigate({ open: item.work!, q: null, view: null, now: null, panel: null })}>
                <Icon name="note" /> Go to Album
              </button>
            )}
            <SaveLink item={item} />
            <button type="button" onClick={onStop}>
              <Icon name="close" /> Stop Playing
            </button>
          </MoreButton>
        </div>
        {panel && <div data-slot="now-panel">{children}</div>}
        <div data-slot="now-controls">
          {failed ? (
            <CannotPlay item={item} converter={p.converter} />
          ) : (
            <div data-slot="scrubber">
              <Slider
                aria-label="Position"
                aria-valuetext={`${formatTime(p.time)} of ${formatTime(p.duration)}`}
                max={Number.isFinite(p.duration) ? p.duration : 0}
                step={1}
                value={p.time}
                onChange={(e) => p.seek(Number(e.target.value))}
              />
              <span>{formatTime(p.time)}</span>
              <span>−{formatTime(p.duration - p.time)}</span>
            </div>
          )}
          <Transport {...p} />
          <Volume {...p} />
          <div data-slot="now-foot">
            <IconButton className="toggle" aria-label="Lyrics" aria-pressed={panel === "lyrics"} onClick={() => togglePanel(panel, "lyrics")}>
              <Icon name="lyrics" />
            </IconButton>
            <IconButton className="toggle" aria-label={sleep ? "Sleep Timer: On" : "Sleep Timer and Crossfade"} aria-pressed={!!sleep} onClick={() => setOptions(true)}>
              <Icon name="clock" />
            </IconButton>
            {airplay && (
              <IconButton aria-label="AirPlay" onClick={() => (audio.current as AirPlay).webkitShowPlaybackTargetPicker?.()}>
                <Icon name="airplay" />
              </IconButton>
            )}
            {!airplay && <TVButton item={item} position={() => audio.current?.currentTime ?? 0} onSent={onStop} />}
            <IconButton className="toggle" aria-label="Playing Next" aria-pressed={panel === "queue"} onClick={() => togglePanel(panel, "queue")}>
              <Icon name="queue" />
            </IconButton>
          </div>
        </div>
      </div>
      {options && <ListeningOptions sleep={sleep} crossfade={crossfade} onClose={() => setOptions(false)} />}
    </dialog>
  );
}

function ListeningOptions({ sleep, crossfade, onClose }: { sleep: number | "track" | null; crossfade: number; onClose: () => void }) {
  const at = typeof sleep === "number" && new Intl.DateTimeFormat(undefined, { timeStyle: "short" }).format(sleep);
  return (
    <Dialog open onOpenChange={onClose} aria-labelledby="listening-title">
      <DialogTitle id="listening-title">Listening Options</DialogTitle>
      <DialogBody>
        <h3>Sleep Timer</h3>
        <p aria-live="polite">{at ? `Pauses at ${at}.` : sleep ? "Pauses when this song ends." : "Pause the music by itself."}</p>
        <div data-slot="choices">
          {[15, 30, 45, 60].map((m) => (
            <Button key={m} onClick={() => setSleep(Date.now() + m * 60_000)}>{m} Minutes</Button>
          ))}
          <Button aria-pressed={sleep === "track"} onClick={() => setSleep("track")}>End of Song</Button>
          {sleep && <Button variant="quiet" onClick={() => setSleep(null)}>Turn Off</Button>}
        </div>
        {canSetVolume && (
          <>
            <h3>Crossfade</h3>
            <p>Let one song fade into the next.</p>
            <div data-slot="choices">
              {[0, 3, 6, 12].map((s) => (
                <Button key={s} aria-pressed={crossfade === s} onClick={() => setCrossfade(s)}>{s ? `${s} Seconds` : "Off"}</Button>
              ))}
            </div>
          </>
        )}
      </DialogBody>
      <DialogFooter><Button variant="primary" onClick={onClose}>Done</Button></DialogFooter>
    </Dialog>
  );
}

// ---- Lyrics ----

type LyricsData = { lines: { time: number; text: string }[]; synced: boolean };

function Lyrics({ id, time, onSeek }: { id: string; time: number; onSeek: (t: number) => void }) {
  const { data, error, reload } = useLoad<LyricsData>(`/lyrics/${id}`);
  const list = useRef<HTMLOListElement>(null);
  const browsing = useRef(0); // when the listener last scrolled by hand
  const active = data?.synced ? data.lines.findLastIndex((l) => l.time <= time + 0.25) : -1;

  useEffect(() => {
    const box = list.current;
    const line = box?.children[active] as HTMLElement | undefined;
    if (!box || !line || Date.now() - browsing.current < 4000) return;
    const calm = matchMedia("(prefers-reduced-motion: reduce)").matches;
    box.scrollTo({ top: line.offsetTop - box.clientHeight * 0.28, behavior: calm ? "instant" : "smooth" });
  }, [active, data]);

  if (error)
    return (
      <div data-slot="panel-note" role="alert">
        <p>{error.message}</p>
        <Button onClick={reload}>Try Again</Button>
      </div>
    );
  if (!data) return <p data-slot="panel-note">Loading Lyrics…</p>;
  if (!data.lines.length)
    return (
      <div data-slot="panel-note">
        <h3>No Lyrics</h3>
        <p>To add them, put an .lrc file with the same name next to the track on the host.</p>
      </div>
    );
  const note = () => (browsing.current = Date.now());
  return (
    <ol ref={list} data-slot="lyrics" data-state={data.synced ? "synced" : "plain"} aria-label="Lyrics" tabIndex={0} onWheel={note} onTouchMove={note} onKeyDown={note}>
      {data.lines.map((l, i) => (
        <li key={i} data-state={i === active ? "active" : i < active ? "past" : "coming"}>
          {data.synced ? (
            <button type="button" aria-current={i === active || undefined} aria-label={l.text || "Instrumental"} onClick={() => ((browsing.current = 0), onSeek(l.time))}>
              {l.text || "• • •"}
            </button>
          ) : (
            l.text || <br />
          )}
        </li>
      ))}
    </ol>
  );
}

// ---- Playing next ----

type UpcomingProps = { items: Map<string, Item>; source: string; queue: ReturnType<typeof useQueue>; onPick: (at: number) => void };

function Upcoming({ items, source, queue, onPick }: UpcomingProps) {
  const [drag, setDrag] = useState<{ from: number; to: number; dy: number; height: number; startY: number }>();
  const upcoming = queue.entries.slice(queue.at + 1, queue.at + 201);
  const shift = (i: number) => {
    if (!drag) return undefined;
    if (i === drag.from) return `translateY(${drag.dy}px)`;
    if (i > drag.from && i <= drag.to) return `translateY(${-drag.height}px)`;
    if (i < drag.from && i >= drag.to) return `translateY(${drag.height}px)`;
    return undefined;
  };
  return (
    <div data-slot="upcoming">
      <header>
        <div>
          <h3>Playing Next</h3>
          <p>From {source}</p>
        </div>
        <ShuffleRepeat />
      </header>
      {upcoming.length === 0 && (
        <p data-slot="panel-note">{queue.repeat === "all" ? "Starts again from the top after this track." : "Nothing after this. Choose Play Next on any track to add it here."}</p>
      )}
      <ol data-state={drag ? "dragging" : "idle"}>
        {upcoming.map((e, i) => {
          const it = items.get(e.id);
          if (!it) return null;
          return (
            <li key={e.key} data-state={drag?.from === i ? "held" : "resting"} style={{ transform: shift(i) }}>
              <button type="button" className="pick" onClick={() => onPick(queue.at + 1 + i)}>
                <Artwork item={it} size={44} />
                <span>
                  <strong>{it.title}</strong>
                  <small>{it.artist || it.album}</small>
                </span>
              </button>
              <IconButton aria-label={`Remove ${it.title}`} onClick={() => removeEntry(e.key)}>
                <Icon name="close" />
              </IconButton>
              <IconButton
                className="handle"
                aria-label={`Move ${it.title}, number ${i + 1} of ${upcoming.length}. Use the up and down arrow keys.`}
                onKeyDown={(ev) => {
                  const by = { ArrowUp: -1, ArrowDown: 1 }[ev.key];
                  if (!by) return;
                  ev.preventDefault();
                  const handle = ev.currentTarget;
                  moveUpcoming(i, i + by);
                  requestAnimationFrame(() => handle.focus()); // moving the row can drop focus
                }}
                onPointerDown={(ev) => {
                  ev.currentTarget.setPointerCapture(ev.pointerId);
                  setDrag({ from: i, to: i, dy: 0, startY: ev.clientY, height: ev.currentTarget.closest("li")!.offsetHeight });
                }}
                onPointerMove={(ev) => {
                  if (!drag || drag.from !== i) return;
                  const dy = ev.clientY - drag.startY;
                  const to = Math.max(0, Math.min(upcoming.length - 1, i + Math.round(dy / drag.height)));
                  setDrag({ ...drag, dy, to });
                }}
                onPointerUp={() => {
                  if (drag) moveUpcoming(drag.from, drag.to);
                  setDrag(undefined);
                }}
                onPointerCancel={() => setDrag(undefined)}
              >
                <Icon name="handle" />
              </IconButton>
            </li>
          );
        })}
      </ol>
    </div>
  );
}

// ---- Menus and library actions ----

export function MoreButton({ label, children }: { label: string; children: React.ReactNode }) {
  const [at, setAt] = useState<CSSProperties>();
  const menu = useRef<HTMLDivElement>(null);
  const closed = useRef(-1e3);
  useEffect(() => {
    if (at) menu.current?.showPopover();
  }, [at]);
  return (
    <>
      <IconButton
        className="more"
        aria-label={label}
        aria-expanded={!!at}
        onClick={(e) => {
          // The press that closed the menu must not open it again.
          if (performance.now() - closed.current > 250) setAt(placeMenu(e.currentTarget.getBoundingClientRect()));
        }}
      >
        <Icon name="more" />
      </IconButton>
      {at && (
        <div
          ref={menu}
          popover="auto"
          data-slot="menu"
          style={at}
          onBeforeToggle={(e) => e.newState === "closed" && (closed.current = performance.now())}
          onToggle={(e) => e.newState === "closed" && setAt(undefined)}
          onClick={() => menu.current?.hidePopover()}
        >
          {children}
        </div>
      )}
    </>
  );
}

const playId = (id: string) => navigate({ play: id });

/** Plays a whole folder, as listed or shuffled. */
export function GroupActions({ tracks, name }: { tracks: Item[]; name: string }) {
  const ids = tracks.map((t) => t.id);
  const begin = (shuffle: boolean) => {
    setShuffle(shuffle);
    const first = shuffle ? ids[Math.floor(Math.random() * ids.length)] : ids[0];
    startQueue(ids, first, name);
    playId(first);
  };
  return (
    <div data-slot="group-actions">
      <Button aria-label={`Play ${name}`} onClick={() => begin(false)}>
        <Icon name="play" /> Play
      </Button>
      <Button aria-label={`Shuffle ${name}`} onClick={() => begin(true)}>
        <Icon name="shuffle" /> Shuffle
      </Button>
    </div>
  );
}
