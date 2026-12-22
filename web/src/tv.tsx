import { useCallback, useEffect, useState } from "react";
import { type Item, api, formatTime, message } from "./lib";
import { Button, Dialog, DialogBody, DialogFooter, DialogTitle, Icon, IconButton } from "./ui";

type TV = { id: string; name: string; kind: string };
type Showing = { tv: TV; id: string; title: string; status: { state: string; position: number; duration: number } };

const sent = new EventTarget(); // tells the remote that something just started

export function TVButton({ item, position, onSent }: { item: Item; position: () => number; onSent: () => void }) {
  const [open, setOpen] = useState(false);
  return (
    <>
      <IconButton aria-label="Play on a TV" onClick={() => setOpen(true)}>
        <Icon name="airplay" />
      </IconButton>
      {open && <TVDialog item={item} position={position} onClose={() => setOpen(false)} onSent={() => (setOpen(false), onSent())} />}
    </>
  );
}

function TVDialog({ item, position, onClose, onSent }: { item: Item; position: () => number; onClose: () => void; onSent: () => void }) {
  const [tvs, setTvs] = useState<TV[]>();
  const [error, setError] = useState("");
  const [starting, setStarting] = useState("");
  const look = useCallback(() => {
    setTvs(undefined);
    setError("");
    api<TV[]>("GET", "/tvs").then(setTvs, (e) => (setError(message(e)), setTvs([])));
  }, []);
  useEffect(look, [look]);
  const send = async (tv: TV) => {
    setStarting(tv.id);
    setError("");
    try {
      await api("POST", "/tv/play", { tv: tv.id, id: item.id, position: position() });
      sent.dispatchEvent(new Event("start"));
      onSent();
    } catch (e) {
      setError(message(e));
      setStarting("");
    }
  };
  return (
    <Dialog open onOpenChange={onClose} aria-labelledby="tv-title">
      <DialogTitle id="tv-title">Play on a TV</DialogTitle>
      <DialogBody aria-live="polite">
        {error && <p role="alert">{error}</p>}
        {!tvs && <p>Looking for TVs…</p>}
        {tvs?.length === 0 && !error && (
          <p>No TVs found. Turn on your Chromecast or smart TV and connect it to the same network as the host.</p>
        )}
        {!!tvs?.length && (
          <ul data-slot="picks">
            {tvs.map((tv) => (
              <li key={tv.id}>
                <button type="button" onClick={() => !starting && send(tv)}>
                  <Icon name="show" />
                  <span>
                    {tv.name} <small>{starting === tv.id ? "Starting…" : tv.kind}</small>
                  </span>
                </button>
              </li>
            ))}
          </ul>
        )}
      </DialogBody>
      <DialogFooter>
        <Button onClick={look} loading={!tvs}>Look Again</Button>
        <Button onClick={onClose}>Cancel</Button>
      </DialogFooter>
    </Dialog>
  );
}

/** Controls for whatever a TV is playing, on every page. */
export function TVRemote() {
  const [list, setList] = useState<Showing[]>([]);
  const [error, setError] = useState("");
  const load = useCallback(() => api<Showing[]>("GET", "/tv").then(setList, () => {}), []);
  const active = list.length > 0;
  useEffect(() => {
    void load();
    sent.addEventListener("start", load);
    return () => sent.removeEventListener("start", load);
  }, [load]);
  useEffect(() => {
    if (!active) return;
    const t = setInterval(() => document.visibilityState === "visible" && void load(), 2000);
    return () => clearInterval(t);
  }, [active, load]);
  if (!active) return null;
  const control = (s: Showing, action: string, position = 0) =>
    api("POST", "/tv/control", { tv: s.tv.id, action, position }).then(
      () => (setError(""), load()),
      (e) => setError(message(e)),
    );
  return (
    <section data-slot="tv-remote" aria-label="Playing on a TV">
      {list.map((s) => {
        const { state, position, duration } = s.status;
        return (
          <div key={s.tv.id}>
            <Icon name="airplay" />
            <p>
              <strong>{s.title}</strong>
              <small aria-live="polite">{error || `${{ paused: "Paused", loading: "Loading", stopped: "Finished" }[state] ?? "Playing"} on ${s.tv.name}`}</small>
            </p>
            {duration > 0 && (
              <label>
                <span className="visually-hidden">Position</span>
                <input
                  type="range"
                  min={0}
                  max={duration}
                  value={position}
                  aria-valuetext={`${formatTime(position)} of ${formatTime(duration)}`}
                  onChange={(e) => {
                    const to = Number(e.target.value);
                    setList((l) => l.map((o) => (o.tv.id === s.tv.id ? { ...o, status: { ...o.status, position: to } } : o)));
                  }}
                  onPointerUp={(e) => control(s, "seek", Number(e.currentTarget.value))}
                  onKeyUp={(e) => control(s, "seek", Number(e.currentTarget.value))}
                />
              </label>
            )}
            <IconButton aria-label={state === "paused" ? "Play" : "Pause"} onClick={() => control(s, state === "paused" ? "resume" : "pause")}>
              <Icon name={state === "paused" ? "play" : "pause"} />
            </IconButton>
            <IconButton aria-label={`Stop playing on ${s.tv.name}`} onClick={() => control(s, "stop")}>
              <Icon name="close" />
            </IconButton>
          </div>
        );
      })}
    </section>
  );
}
