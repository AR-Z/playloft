import { type ComponentProps, type FormEvent, memo, useEffect, useRef, useState } from "react";
import { GroupActions, MoreButton } from "./audio";
import { type Work, episodeName, finished, upNext, usePerson, useShelf } from "./catalog";
import { type Item, api, formatSize, formatTime, message, navigate, playTo, resumeFraction, saveOffline, streamUrl } from "./lib";
import { enqueue, startQueue, useQueue } from "./queue";
import { Button, Dialog, DialogBody, DialogFooter, DialogTitle, Field, FieldInput, FieldLabel, FieldNote, Icon, type IconName, IconButton, Link } from "./ui";

/** A heading, a row of things, and the plank they stand on. */
export function ShelfRow({ title, to, children, ...props }: ComponentProps<"section"> & { title: string; to?: Record<string, string | null> }) {
  return (
    <section data-slot="shelf" {...props}>
      <h2>
        {to ? <Link to={to}>{title} <Icon name="back" /></Link> : title}
      </h2>
      <ul tabIndex={-1}>{children}</ul>
    </section>
  );
}

function Watched({ fraction }: { fraction: number }) {
  return (
    <span data-slot="watched" aria-hidden="true">
      <span style={{ transform: `scaleX(${fraction})` }} />
    </span>
  );
}

const blank: Record<Work["kind"], IconName> = { movie: "movie", show: "show", album: "note", artist: "person" };

/** A movie or show poster, an album cover, or an artist's portrait. */
export function WorkCard({ work, ...props }: ComponentProps<"li"> & { work: Work }) {
  const { library } = useShelf();
  const line = {
    movie: work.year,
    show: `${new Intl.NumberFormat().format(work.items.length)} ${work.items.length === 1 ? "episode" : "episodes"}`,
    album: work.artist,
    artist: "",
  }[work.kind];
  const fraction = work.kind === "movie" ? resumeFraction(library.person.progress[work.items[0].id]) : 0;
  const art = work.picture ?? (work.kind === "movie" ? work.items[0].art : undefined);
  return (
    <li data-slot="work-card" data-kind={work.kind} {...props}>
      <Link to={{ open: work.key, q: null }}>
        <span data-slot="cover" data-state={art ? "image" : "blank"}>
          {art ? <img src={art} alt="" width="300" height={work.kind === "movie" || work.kind === "show" ? 450 : 300} loading="lazy" /> : <Icon name={blank[work.kind]} />}
          {fraction > 0 && <Watched fraction={fraction} />}
        </span>
        <strong>{work.title}</strong>
        {line && <small>{line}</small>}
      </Link>
    </li>
  );
}

/** A frame from a video, for home videos and for going on with something. */
export function VideoCard({ item, ...props }: ComponentProps<"li"> & { item: Item }) {
  const { library } = useShelf();
  const progress = library.person.progress[item.id];
  const fraction = resumeFraction(progress);
  return (
    <li data-slot="video-card" {...props}>
      <Link to={playTo(item)}>
        <span data-slot="video-poster" data-state={item.art ? "image" : "blank"}>
          {item.art ? <img src={item.art} alt="" width="480" height="270" loading="lazy" /> : <Icon name="camera" />}
          {fraction > 0 && <Watched fraction={fraction} />}
        </span>
        <strong>{item.show ?? item.title}</strong>
        <small>
          {item.show && `${episodeName(item)}, `}
          {fraction > 0
            ? `${formatTime(progress.duration - progress.position)} left`
            : item.show
              ? "up next"
              : `${progress?.duration ? `${formatTime(progress.duration)}, ` : ""}${formatSize(item.size)}`}
        </small>
      </Link>
    </li>
  );
}

export function EpisodeRow({ item, overview }: { item: Item; overview?: string }) {
  const progress = useShelf().library.person.progress[item.id];
  const fraction = resumeFraction(progress);
  return (
    <li data-slot="episode">
      <Link to={{ play: item.id }}>
        <span data-slot="video-poster" data-state={item.art ? "image" : "blank"}>
          {item.art ? <img src={item.art} alt="" width="320" height="180" loading="lazy" /> : <Icon name="show" />}
          {fraction > 0 && <Watched fraction={fraction} />}
        </span>
        <span>
          <strong>
            {item.episode}. {item.title}
          </strong>
          <small>
            {finished(progress) ? "Watched" : fraction > 0 ? `${formatTime(progress.duration - progress.position)} left` : formatSize(item.size)}
          </small>
          {overview && <span className="overview">{overview}</span>}
        </span>
      </Link>
      <MoreButton label={`More for ${item.title}`}>
        <SaveLink item={item} title={`${item.show} ${episodeName(item)}`} />
      </MoreButton>
    </li>
  );
}

/** Downloads in a browser; saves for offline use in the iPhone app. */
export function SaveLink({ item, title }: { item: Item; title?: string }) {
  return saveOffline ? (
    <button type="button" onClick={() => saveOffline!(item, title)}>
      <Icon name="download" /> Save on This iPhone
    </button>
  ) : (
    <a href={`${streamUrl(item.id)}?download`} download>
      <Icon name="download" /> Download
    </a>
  );
}

export function FavoriteButton({ item }: { item: Item }) {
  const { person, toggleFavorite } = usePerson();
  const on = person.favorites.includes(item.id);
  return (
    <IconButton className="favorite" aria-label={`Favorite ${item.title}`} aria-pressed={on} onClick={() => toggleFavorite(item.id)}>
      <Icon name="heart" />
    </IconButton>
  );
}

// ---- Tracks ----

type TrackListProps = {
  tracks: Item[];
  /** The list's name, shown as "From …" in the player. */
  source: string;
  numbered?: boolean;
  /** More choices for one track's menu. */
  extra?: (item: Item, at: number) => React.ReactNode;
};
export function TrackList({ tracks, source, numbered, extra }: TrackListProps) {
  const { library, catalog, playing } = useShelf();
  const sound = useQueue();
  const active = catalog.items.get(playing ?? "")?.kind === "audio";
  const { person, toggleFavorite } = usePerson();
  const ids = tracks.map((t) => t.id);
  const add = (id: string, where: "next" | "last") => (active ? enqueue(id, where) : (startQueue([id], id, source), navigate({ play: id })));
  // The rows reach the newest of these through one lasting object.
  const does = { start: (id: string) => startQueue(ids, id, source), add, toggleFavorite };
  const latest = useRef(does);
  useEffect(() => {
    latest.current = does;
  });
  const favorites = new Set(person.favorites);
  return (
    <ul data-slot="track-list">
      {tracks.map((i, at) => (
        <TrackRow
          key={`${i.id}-${at}`}
          item={i}
          at={at}
          numbered={numbered}
          state={i.id !== playing ? "idle" : sound.playing ? "playing" : "paused"}
          duration={library.person.progress[i.id]?.duration}
          favorite={favorites.has(i.id)}
          does={latest}
          extra={extra}
        />
      ))}
    </ul>
  );
}

type TrackRowProps = Pick<TrackListProps, "numbered" | "extra"> & {
  item: Item;
  at: number;
  state: "idle" | "playing" | "paused";
  duration?: number;
  favorite: boolean;
  does: React.RefObject<{ start: (id: string) => void; add: (id: string, where: "next" | "last") => void; toggleFavorite: (id: string) => void }>;
};
const TrackRow = memo(function TrackRow({ item: i, at, numbered, state, duration, favorite, does, extra }: TrackRowProps) {
  const now = state !== "idle";
  return (
    <li data-slot="track-row" data-state={now ? "playing" : "idle"}>
      <Link to={{ play: i.id }} aria-current={now || undefined} onClick={(e) => !e.ctrlKey && !e.metaKey && !e.shiftKey && !now && does.current.start(i.id)}>
        <span data-slot="track-art">
          {numbered && !now ? <b>{i.track || at + 1}</b> : i.art ? <img src={i.art} alt="" width="44" height="44" loading="lazy" /> : <Icon name="note" />}
          {now && (
            <span data-slot="bars" data-state={state} aria-hidden="true">
              <i /> <i /> <i />
            </span>
          )}
        </span>
        <span data-slot="track-title">
          {i.title}
          {i.artist && <small>{i.artist}</small>}
        </span>
        <span data-slot="track-album">{!numbered && i.album}</span>
        <span data-slot="track-meta">{duration ? formatTime(duration) : ""}</span>
      </Link>
      <MoreButton label={`More for ${i.title}`}>
        <button type="button" onClick={() => does.current.add(i.id, "next")}><Icon name="playNext" /> Play Next</button>
        <button type="button" onClick={() => does.current.add(i.id, "last")}><Icon name="playLast" /> Play Last</button>
        <button type="button" onClick={() => navigate({ addto: i.id })}><Icon name="plus" /> Add to Playlist…</button>
        <button type="button" onClick={() => does.current.toggleFavorite(i.id)}>
          <Icon name="heart" /> {favorite ? "Remove Favorite" : "Add to Favorites"}
        </button>
        {i.work && <button type="button" onClick={() => navigate({ open: i.work!, q: null })}><Icon name="note" /> Go to Album</button>}
        {extra?.(i, at)}
        <SaveLink item={i} />
      </MoreButton>
    </li>
  );
});

export function PlaylistDialog({ id, onClose }: { id: string; onClose: () => void }) {
  const { person, savePlaylist, createPlaylist } = usePerson();
  const item = useShelf().catalog.items.get(id);
  const [error, setError] = useState<string>();
  const [loading, setLoading] = useState(false);
  const create = async (e: FormEvent<HTMLFormElement>) => {
    e.preventDefault();
    const name = String(new FormData(e.currentTarget).get("name")).trim();
    setLoading(true);
    try {
      await createPlaylist(name, item ? [id] : []);
      onClose();
    } catch (err) {
      setError(message(err));
      setLoading(false);
    }
  };
  return (
    <Dialog open onOpenChange={onClose} aria-labelledby="addto-title">
      <DialogTitle id="addto-title">{item ? `Add “${item.title}” to a Playlist` : "New Playlist"}</DialogTitle>
      <DialogBody>
        {item && person.playlists.length > 0 && (
          <ul data-slot="picks">
            {person.playlists.map((l) => (
              <li key={l.id}>
                <button type="button" onClick={() => (savePlaylist({ ...l, items: [...l.items, id] }), onClose())}>
                  <Icon name="queue" />
                  <span>{l.name} <small>{l.items.length} {l.items.length === 1 ? "song" : "songs"}</small></span>
                </button>
              </li>
            ))}
          </ul>
        )}
        <form id="new-playlist" onSubmit={create}>
          <Field error={error}>
            <FieldLabel>New Playlist Name</FieldLabel>
            <FieldInput name="name" autoComplete="off" maxLength={80} placeholder="Rainy Sunday…" required />
            <FieldNote>Only your profile sees your playlists.</FieldNote>
          </Field>
        </form>
      </DialogBody>
      <DialogFooter>
        <Button onClick={onClose}>Cancel</Button>
        <Button type="submit" form="new-playlist" variant="primary" loading={loading}>Create Playlist</Button>
      </DialogFooter>
    </Dialog>
  );
}

// ---- Choosing details by hand ----

type Candidate = { ref: string; title: string; year?: number; line?: string };

export function MatchDialog({ work, onClose }: { work: Work; onClose: () => void }) {
  const { reload } = useShelf();
  const [found, setFound] = useState<Candidate[]>();
  const [error, setError] = useState<string>();
  const [busy, setBusy] = useState(false);
  const run = async (fn: () => Promise<void>) => {
    setBusy(true);
    setError(undefined);
    try {
      await fn();
    } catch (e) {
      setError(message(e));
    }
    setBusy(false);
  };
  const search = (q: string) => run(async () => setFound(await api("GET", `/details?kind=${work.kind}&q=${encodeURIComponent(q)}`)));
  const choose = (ref: string) =>
    run(async () => {
      await api("PUT", "/details", { key: work.key, ref });
      reload();
      onClose();
    });
  return (
    <Dialog open onOpenChange={onClose} aria-labelledby="match-title">
      <DialogTitle id="match-title">Fix Details</DialogTitle>
      <DialogBody>
        <form data-slot="search-form" onSubmit={(e) => (e.preventDefault(), search(String(new FormData(e.currentTarget).get("q"))))}>
          <Field error={error}>
            <FieldLabel>Search for the Right {{ movie: "Movie", show: "Show", album: "Album", artist: "Artist" }[work.kind]}</FieldLabel>
            <FieldInput name="q" defaultValue={[work.title, work.artist].filter(Boolean).join(" ")} autoComplete="off" required />
            <FieldNote>Your files are not renamed.</FieldNote>
          </Field>
          <Button type="submit" variant="primary" loading={busy}>Search</Button>
        </form>
        {found?.length === 0 && <p>Nothing found. Try the original title, or leave out the year.</p>}
        {!!found?.length && (
          <ul data-slot="picks">
            {found.map((c) => (
              <li key={c.ref}>
                <button type="button" onClick={() => !busy && choose(c.ref)}>
                  <Icon name={blank[work.kind]} />
                  <span>{c.title} <small>{c.year && c.line?.includes(String(c.year)) ? c.line : [c.year, c.line].filter(Boolean).join(", ")}</small></span>
                </button>
              </li>
            ))}
          </ul>
        )}
      </DialogBody>
      <DialogFooter>
        {work.detail && <Button variant="quiet" onClick={() => choose("")}>Remove These Details</Button>}
        <Button onClick={onClose}>Cancel</Button>
      </DialogFooter>
    </Dialog>
  );
}

export { GroupActions, upNext };
