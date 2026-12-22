import type Hls from "hls.js";
import { useEffect, useRef, useState } from "react";
import { type Item, type Progress, api, artUrl, navigate, resumeFraction, streamUrl } from "./lib";
import { TVButton } from "./tv";
import { Dropdown } from "./dropdown";
import { Button, Icon, IconButton } from "./ui";

export type Quality = "auto" | "1080" | "720" | "480";
export type Probe = { converter: boolean; duration: number; video: string; audio: string; height: number; subtitles: boolean };

const tester = document.createElement("video");
const plays = (type: string) => tester.canPlayType(type) !== "";

const codecs: Record<string, string> = {
  hevc: 'video/mp4; codecs="hvc1.1.6.L120.90"',
  av1: 'video/mp4; codecs="av01.0.08M.08"',
  vp8: 'video/webm; codecs="vp8"',
  vp9: 'video/webm; codecs="vp9"',
  ac3: 'video/mp4; codecs="ac-3"',
  eac3: 'video/mp4; codecs="ec-3"',
  opus: 'video/webm; codecs="opus"',
  vorbis: 'video/webm; codecs="vorbis"',
  flac: 'video/mp4; codecs="flac"',
};
/** Whether this device can play a video as it is, sound included. */
function playsAsIs(item: Item, p: Probe) {
  if (!["MP4", "M4V", "MOV", "WEBM"].includes(item.format) && !plays(item.mime)) return false;
  const known = ["h264", "aac", "mp3", ""];
  return [p.video, p.audio].every((c) => known.includes(c) || (codecs[c] && plays(codecs[c])));
}

type Playback = {
  item: Item;
  /** Where to resume; leave out to start from the beginning. */
  progress?: Progress;
  quality?: Quality;
  converter: boolean;
  previous?: () => void;
  next?: () => void;
  onEnded: () => void;
  onProgress: (id: string, p: Progress) => void;
};

/**
 * Plays an item: as it is when the device can, converted by the host when it cannot.
 * Resumes, saves the position as it plays, and feeds the lock screen controls.
 */
export function usePlayback(options: Playback) {
  const { item, progress, converter, quality = "auto" } = options;
  const ref = useRef<HTMLMediaElement>(null);
  const [failed, setFailed] = useState(false);
  const [probe, setProbe] = useState<Probe>();
  const [showing, setShowing] = useState<"original" | "converted">("original");
  const startAt = useRef(0);
  const latest = useRef(options);
  latest.current = options;

  // Where to resume is decided once per item, not each time progress is saved.
  const lastId = useRef("");
  if (lastId.current !== item.id) {
    lastId.current = item.id;
    startAt.current = resumeFraction(progress) ? progress!.position : 0;
  }

  useEffect(() => {
    const el = ref.current;
    if (!el) return;
    setFailed(false);
    let gone = false;
    let lastSave = 0;
    let ready = false;
    let hls: Hls | undefined;
    let height = quality === "auto" ? 1080 : Number(quality);
    let converted = false;
    const session = Math.random().toString(36).slice(2, 12) || "a";

    const save = () => {
      if (!ready || !Number.isFinite(el.duration)) return;
      lastSave = Date.now();
      const p = { position: el.currentTime, duration: el.duration, at: new Date().toISOString() };
      const key = item.remote ? `x:${item.remote.type}:${item.remote.video}` : item.id;
      const entry = item.remote ? { ...p, remote: item.remote } : p;
      latest.current.onProgress(key, entry);
      fetch(`/api/progress/${encodeURIComponent(key)}`, {
        method: "PUT",
        keepalive: true, // still arrives when the page is closing
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify(entry),
      }).catch(() => {});
    };
    const begin = () => void el.play().catch(() => {}); // a browser may insist on a tap first; the controls stay ready

    const convert = async () => {
      converted = true;
      ready = false;
      setShowing("converted");
      if (item.kind === "audio") {
        el.src = `${streamUrl(item.id)}?as=mp3`;
        return begin();
      }
      await attach(`/api/hls/${item.id}/${height}/${session}${height}/index.m3u8`);
    };

    const attach = async (url: string) => {
      // Apple devices play this natively, which AirPlay needs.
      if ("webkitShowPlaybackTargetPicker" in el) {
        el.src = url;
        return begin();
      }
      const { default: Player } = await import("hls.js");
      if (gone) return;
      if (!Player.isSupported()) return setFailed(true);
      hls?.destroy();
      hls = new Player({ startPosition: startAt.current || -1, maxBufferLength: 30, enableWorker: false, fragLoadingTimeOut: 60_000 });
      hls.on(Player.Events.ERROR, (_, d) => {
        if (d.fatal && !gone) setFailed(true);
      });
      hls.loadSource(url);
      hls.attachMedia(el);
      begin();
    };

    // On a slow connection, "Auto" steps down after playback has run dry twice.
    let stalls = 0;
    let stallTimer = 0;
    const stepDown = () => {
      if (quality !== "auto" || item.hls || !converter || item.kind === "audio" || height <= 480 || el.paused) return;
      if (++stalls < 2) return;
      stalls = 0;
      height = converted ? (height === 1080 ? 720 : 480) : 720;
      startAt.current = el.currentTime;
      void convert();
    };

    const on: Record<string, () => void> = {
      loadedmetadata: () => {
        if (startAt.current && Math.abs(el.currentTime - startAt.current) > 1) el.currentTime = startAt.current;
        ready = true;
        // Sound without a picture means that the picture's format is not supported.
        if (item.kind === "video" && !converted && converter && !(el as HTMLVideoElement).videoWidth) void convert();
      },
      timeupdate: () => Date.now() - lastSave > 10_000 && !el.paused && save(),
      pause: save,
      waiting: () => {
        clearTimeout(stallTimer);
        if (ready && !el.seeking) stallTimer = window.setTimeout(stepDown, 4000);
      },
      playing: () => clearTimeout(stallTimer),
      ended: () => {
        save();
        latest.current.onEnded();
      },
      error: () => {
        if (gone || hls) return;
        if (!converted && converter) void convert();
        else setFailed(true);
      },
    };
    for (const [k, f] of Object.entries(on)) el.addEventListener(k, f);
    window.addEventListener("pagehide", save);

    const direct = () => {
      setShowing("original");
      el.src = streamUrl(item.id);
      begin();
    };
    if (item.hls) {
      converted = true; // nothing else to fall back to
      setShowing("original");
      void attach(item.hls);
    } else if (!converter) direct();
    else if (item.kind === "audio") plays(item.mime) ? direct() : void convert();
    else
      api<Probe>("GET", `/probe/${item.id}`).then(
        (p) => {
          if (gone) return;
          setProbe(p);
          quality === "auto" && playsAsIs(item, p) ? direct() : void convert();
        },
        () => !gone && direct(),
      );

    return () => {
      gone = true;
      clearTimeout(stallTimer);
      save();
      // A new quality goes on from here; another item has its own place.
      if (ready && lastId.current === item.id) startAt.current = el.currentTime;
      for (const [k, f] of Object.entries(on)) el.removeEventListener(k, f);
      window.removeEventListener("pagehide", save);
      el.pause();
      hls?.destroy();
    };
  }, [item.id, quality, converter]);

  const hasPrevious = !!options.previous;
  const hasNext = !!options.next;
  useEffect(() => {
    if (!("mediaSession" in navigator)) return;
    const ms = navigator.mediaSession;
    ms.metadata = new MediaMetadata({
      title: item.title,
      artist: item.artist ?? item.show ?? "",
      album: item.album ?? "",
      artwork: [{ src: item.art ?? "/icon-512.png" }],
    });
    ms.setActionHandler("previoustrack", hasPrevious ? () => latest.current.previous?.() : null);
    ms.setActionHandler("nexttrack", hasNext ? () => latest.current.next?.() : null);
    ms.setActionHandler("seekto", (d) => {
      if (ref.current && d.seekTime !== undefined) ref.current.currentTime = d.seekTime;
    });
    return () => {
      ms.metadata = null;
    };
  }, [item, hasPrevious, hasNext]);

  return { ref, failed, probe, showing };
}

export function CannotPlay({ item, converter }: { item: Item; converter: boolean }) {
  if (item.remote)
    return (
      <div data-slot="cannot-play" role="alert">
        <p>This stream can’t be played here{!converter && ". Installing FFmpeg on the host makes more formats work"}. Go back and choose another one.</p>
      </div>
    );
  return (
    <div data-slot="cannot-play" role="alert">
      <p>
        This device can’t play this {item.format} file
        {converter ? ", and the host couldn’t convert it" : ". Install FFmpeg on the host to have it converted"}. You can also download it and
        open it in a player such as <span translate="no">VLC</span>.
      </p>
      <a className="button" data-variant="primary" href={`${streamUrl(item.id)}?download`} download>
        <Icon name="download" /> Download File
      </a>
    </div>
  );
}

type VideoStageProps = {
  item: Item;
  progress?: Progress;
  previous?: Item;
  next?: Item;
  converter: boolean;
  onProgress: (id: string, p: Progress) => void;
  onClose: () => void;
  /** Plays the previous or next video, when it is not simply another library item. */
  onPick?: (item: Item) => void;
};

export function VideoStage({ item, progress, previous, next, converter, onProgress, onClose, onPick }: VideoStageProps) {
  const play = (it?: Item) => it && (onPick ? onPick(it) : navigate({ play: it.id }, true));
  const [quality, setQuality] = useState<Quality>("auto");
  const [asking, setAsking] = useState(false);
  const { ref, failed, probe, showing } = usePlayback({
    item,
    progress,
    quality,
    converter,
    onProgress,
    previous: previous && (() => play(previous)),
    next: next && (() => play(next)),
    onEnded: () => (next ? setAsking(true) : onClose()),
  });
  useEffect(() => setAsking(false), [item.id]);
  const dialog = useRef<HTMLDialogElement>(null);
  useEffect(() => {
    dialog.current?.showModal();
  }, []);
  const heading = item.show ? `${item.show}: ${item.title}` : item.title;
  return (
    <dialog ref={dialog} data-slot="video-stage" aria-label={heading} onClose={(e) => e.target === dialog.current && onClose()}>
      <header>
        <IconButton aria-label="Back to Library" onClick={onClose}>
          <Icon name="back" />
        </IconButton>
        <h2>{heading}</h2>
        {converter && !item.hls && (
          <Dropdown
            label="Picture quality"
            quiet
            value={quality}
            choices={[
              { value: "auto", label: "Auto", note: showing === "converted" && quality === "auto" ? "Converted for this device" : "Best this device can play" },
              { value: "1080", label: "1080p" },
              { value: "720", label: "720p" },
              { value: "480", label: "480p", note: "Saves data" },
            ]}
            onChange={(v) => setQuality(v as Quality)}
          />
        )}
        {!item.hls && <TVButton item={item} position={() => ref.current?.currentTime ?? 0} onSent={onClose} />}
        {previous && (
          <IconButton aria-label={`Previous: ${previous.title}`} onClick={() => play(previous)}>
            <Icon name="previous" />
          </IconButton>
        )}
        {next && (
          <IconButton aria-label={`Next: ${next.title}`} onClick={() => play(next)}>
            <Icon name="next" />
          </IconButton>
        )}
      </header>
      {failed && <CannotPlay item={item} converter={converter} />}
      {/* Native controls bring full screen, AirPlay, picture in picture and captions on every device. */}
      <video ref={ref as React.RefObject<HTMLVideoElement>} controls playsInline hidden={failed} key={item.id}>
        {(item.subtitles || probe?.subtitles) && <track kind="subtitles" src={`/api/subtitles/${item.id}`} label="Subtitles" default />}
        {item.tracks?.map((t) => <track key={t.id} kind="subtitles" src={`/api/addons/subtitles/${t.id}`} srcLang={t.lang} label={t.label ?? t.lang} />)}
      </video>
      {asking && next && <NextUp item={next} onPlay={() => play(next)} onCancel={() => (setAsking(false), onClose())} />}
    </dialog>
  );
}

function NextUp({ item, onPlay, onCancel }: { item: Item; onPlay: () => void; onCancel: () => void }) {
  const [left, setLeft] = useState(8);
  const latest = useRef(onPlay);
  latest.current = onPlay;
  useEffect(() => {
    if (left <= 0) return latest.current();
    const t = setTimeout(() => setLeft(left - 1), 1000);
    return () => clearTimeout(t);
  }, [left]);
  return (
    <div data-slot="next-up">
      {item.art && <img src={item.art} alt="" width="240" height="135" />}
      <div>
        <p>Up next in {left}</p>
        <h3>{item.title}</h3>
        <div>
          <Button variant="primary" autoFocus onClick={onPlay}>
            <Icon name="play" /> Play Now
          </Button>
          <Button onClick={onCancel}>Stop Here</Button>
        </div>
      </div>
    </div>
  );
}

// ---- Posters: when the host has no ffmpeg, a browser grabs one frame per video for it ----

async function captureFrame(item: Item, signal: AbortSignal) {
  const v = document.createElement("video");
  v.muted = true;
  v.preload = "metadata";
  const event = (name: string) =>
    new Promise<void>((ok, no) => {
      const timer = setTimeout(() => no(new Error("timeout")), 15_000);
      const end = (f: () => void) => () => (clearTimeout(timer), f());
      v.addEventListener(name, end(ok), { once: true });
      v.addEventListener("error", end(() => no(new Error("unplayable"))), { once: true });
      signal.addEventListener("abort", end(() => no(new Error("stopped"))), { once: true });
    });
  try {
    const loaded = event("loadedmetadata");
    v.src = streamUrl(item.id);
    await loaded;
    const seeked = event("seeked");
    v.currentTime = Math.min(v.duration * 0.15, 240) || 0;
    await seeked;
    if (!v.videoWidth) throw new Error("no picture");
    const c = document.createElement("canvas");
    c.width = 480;
    c.height = Math.min(1280, Math.round((480 * v.videoHeight) / v.videoWidth));
    // The picture arrives a moment after "seeked". A frame that stays dark is just a dark scene.
    const g = c.getContext("2d", { willReadFrequently: true })!;
    for (let i = 0; i < 20 && !signal.aborted; i++) {
      await new Promise((ok) => setTimeout(ok, 100));
      g.drawImage(v, 0, 0, c.width, c.height);
      if (g.getImageData(0, 0, c.width, c.height).data.some((n, at) => at % 4 !== 3 && n > 40)) break;
    }
    const blob = await new Promise<Blob | null>((ok) => c.toBlob(ok, "image/jpeg", 0.8));
    if (!blob) throw new Error("no image");
    const res = await fetch(artUrl(item).split("?")[0], { method: "PUT", body: blob, signal });
    if (!res.ok) throw new Error("not saved");
  } finally {
    v.removeAttribute("src");
    v.load();
  }
}

const tried = new Set<string>();

/** Works through videos without a poster, one at a time, while nothing is playing. */
export function usePosters(items: Item[], idle: boolean, onPoster: (id: string) => void) {
  const latest = useRef(onPoster);
  latest.current = onPoster;
  const todo = items.filter((i) => i.kind === "video" && !i.hasArt && !tried.has(i.id));
  const key = todo.map((i) => i.id).join();
  useEffect(() => {
    // Phones are often on battery and mobile data, so leave this to computers.
    if (!idle || !key || !matchMedia("(pointer: fine)").matches) return;
    const stop = new AbortController();
    void (async () => {
      for (const it of todo) {
        if (stop.signal.aborted) return;
        try {
          await captureFrame(it, stop.signal);
          tried.add(it.id);
          latest.current(it.id);
          return; // the list changes, which starts the next one
        } catch {
          if (!stop.signal.aborted) tried.add(it.id);
        }
      }
    })();
    return () => stop.abort();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [key, idle]);
}

export function RetryNotice({ text, onRetry }: { text: string; onRetry: () => void }) {
  return (
    <div data-slot="notice" role="alert">
      <p>{text}</p>
      <Button onClick={onRetry}>Try Again</Button>
    </div>
  );
}
