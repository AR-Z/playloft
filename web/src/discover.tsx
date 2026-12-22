import { type FormEvent, useEffect, useMemo, useRef, useState } from "react";
import { ShelfRow } from "./cards";
import { finished, useShelf } from "./catalog";
import { type Progress, type RemoteTrack, api, formatSize, formatTime, message, navigate, resumeFraction, useQuery } from "./lib";
import { Dropdown } from "./dropdown";
import { VideoStage } from "./player";
import {
  type Addon, type AddonCatalog, type Meta, type Playing, type Preview, type Stream, type Video,
  answers, ask, browsable, extraOf, firstGenre, metaKey, openStream, previews, searchable, typeName, upcoming, useAnswer, videosOf,
} from "./plugins";
import { Button, Dialog, DialogBody, DialogFooter, DialogTitle, Field, FieldInput, FieldLabel, FieldNote, Icon, Link } from "./ui";

const kinds: Record<string, string> = { square: "album", landscape: "landscape" };
const kindOf = (list: Preview[]) => kinds[list[0]?.shape] ?? "movie";

function RemoteCard({ meta }: { meta: Preview }) {
  previews.set(metaKey(meta), meta);
  return (
    <li data-slot="work-card" data-kind={kinds[meta.shape] ?? "movie"}>
      <Link to={{ open: metaKey(meta), q: null, watch: null }}>
        <Poster src={meta.poster} />
        <strong>{meta.name}</strong>
        {meta.year && <small>{meta.year}</small>}
      </Link>
    </li>
  );
}

function Poster({ src }: { src: string }) {
  const [broken, setBroken] = useState(false);
  const show = src && !broken;
  return (
    <span data-slot="cover" data-state={show ? "image" : "blank"}>
      {show ? <img src={src} alt="" width="300" height="450" loading="lazy" onError={() => setBroken(true)} /> : <Icon name="movie" />}
    </span>
  );
}

// ---- Browsing ----

const catalogName = (a: Addon, c: AddonCatalog) => `${c.name || a.name} ${typeName(c.type)}`;
const catalogKey = (a: Addon, c: AddonCatalog) => `${a.id}/${c.type}/${c.id}`;

export function DiscoverPage() {
  const { addons, isOwner } = useShelf();
  const query = useQuery();
  const chosen = query.get("catalog");
  const kind = query.get("kind");
  const all = addons.flatMap((addon) => addon.catalogs.map((catalog) => ({ addon, catalog })));
  const one = all.find((c) => catalogKey(c.addon, c.catalog) === chosen);
  if (one) return <CatalogPage key={chosen} {...one} />;
  const list = all.filter((c) => browsable(c.catalog));
  const types = [...new Set(list.map((c) => c.catalog.type))];
  return (
    <>
      <div data-slot="page-head">
        <h1>Discover</h1>
        {types.length > 1 && (
          <nav aria-label="Kinds" data-slot="tabs">
            <Link to={{ kind: null }} aria-current={kind ? undefined : "page"}>All</Link>
            {types.map((t) => <Link key={t} to={{ kind: t }} aria-current={kind === t ? "page" : undefined}>{typeName(t)}</Link>)}
          </nav>
        )}
      </div>
      {!list.length && (
        <div data-slot="empty">
          <p>Your plugins have no catalogs to browse. {isOwner ? "Cinemeta, in Settings, adds popular movies and shows." : "The host’s owner can add one in Settings."}</p>
          {isOwner && <Button onClick={() => navigate({ view: "settings" })}>Open Settings</Button>}
        </div>
      )}
      {list.filter((c) => !kind || c.catalog.type === kind).map((c) => <CatalogShelf key={catalogKey(c.addon, c.catalog)} {...c} />)}
    </>
  );
}

/** Asks for a catalog only once it comes near the screen. */
function CatalogShelf({ addon, catalog, q }: { addon: Addon; catalog: AddonCatalog; q?: string }) {
  const [near, setNear] = useState(false);
  const spot = useRef<HTMLDivElement>(null);
  useEffect(() => {
    const o = new IntersectionObserver((e) => e.some((x) => x.isIntersecting) && setNear(true), { rootMargin: "400px" });
    if (spot.current) o.observe(spot.current);
    return () => o.disconnect();
  }, []);
  const genre = firstGenre(catalog);
  const extra: Record<string, string> = q ? { search: q } : genre ? { genre } : {};
  const { data, error, loading } = useAnswer(near ? `${catalogKey(addon, catalog)} ${q ?? ""}` : null, () => ask<Preview[]>(addon.id, "catalog", catalog.type, catalog.id, extra));
  if (q && !loading && near && !data?.length) return null;
  const title = q ? `${typeName(catalog.type)} from ${addon.name}` : catalogName(addon, catalog);
  return (
    <div ref={spot}>
      <ShelfRow title={title} to={q ? undefined : { catalog: catalogKey(addon, catalog) }} data-size={kindOf(data ?? []) === "landscape" ? "wide" : undefined}>
        {data?.slice(0, 20).map((m) => <RemoteCard key={m.id} meta={m} />)}
        {!data?.length && <li data-slot="shelf-note">{error ?? (loading || !near ? "Loading…" : "Nothing here right now.")}</li>}
      </ShelfRow>
    </div>
  );
}

function CatalogPage({ addon, catalog }: { addon: Addon; catalog: AddonCatalog }) {
  const genres = extraOf(catalog, "genre")?.options ?? [];
  const genre = useQuery().get("genre") ?? firstGenre(catalog);
  const [pages, setPages] = useState<{ genre: string; items: Preview[]; done: boolean }>({ genre, items: [], done: false });
  const [error, setError] = useState<string>();
  const [loading, setLoading] = useState(false);
  const latest = useRef(genre);
  latest.current = genre;
  const more = async (from: Preview[]) => {
    setLoading(true);
    setError(undefined);
    try {
      const got = await ask<Preview[]>(addon.id, "catalog", catalog.type, catalog.id, { ...(genre && { genre }), ...(from.length && { skip: String(from.length) }) });
      if (latest.current !== genre) return;
      const fresh = got.filter((m) => !from.some((o) => o.id === m.id));
      setPages({ genre, items: [...from, ...fresh], done: !fresh.length || !extraOf(catalog, "skip") });
    } catch (e) {
      if (latest.current === genre) setError(message(e));
    }
    setLoading(false);
  };
  useEffect(() => {
    void more([]);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [genre]);
  const items = pages.genre === genre ? pages.items : [];
  return (
    <>
      <p><Link to={{ catalog: null, genre: null }}>Discover</Link></p>
      <div data-slot="page-head">
        <h1>{catalogName(addon, catalog)}</h1>
        {genres.length > 0 && (
          <Dropdown
            label="Genre"
            value={genre}
            choices={[...(firstGenre(catalog) ? [] : [{ value: "", label: "All" }]), ...genres.map((g) => ({ value: g, label: g }))]}
            onChange={(g) => navigate({ genre: g || null }, true)}
          />
        )}
      </div>
      <ul data-slot="grid" data-kind={kindOf(items) === "landscape" ? "video" : kindOf(items)}>{items.map((m) => <RemoteCard key={m.id} meta={m} />)}</ul>
      {error && <p role="alert">{error}</p>}
      <div data-slot="actions">
        {(!pages.done || error || loading) && <Button loading={loading} onClick={() => more(items)}>{loading ? "Loading…" : error ? "Try Again" : "Show More"}</Button>}
      </div>
    </>
  );
}

export const useSearchCatalogs = () => useShelf().addons.flatMap((addon) => addon.catalogs.filter(searchable).map((catalog) => ({ addon, catalog })));

/** Search results from plugins, asked for once typing pauses. */
export function PluginSearch({ q }: { q: string }) {
  const list = useSearchCatalogs();
  const [settled, setSettled] = useState("");
  useEffect(() => {
    const t = setTimeout(() => setSettled(q.trim()), 500);
    return () => clearTimeout(t);
  }, [q]);
  if (settled.length < 2) return null;
  return <>{list.map((c) => <CatalogShelf key={catalogKey(c.addon, c.catalog)} {...c} q={settled} />)}</>;
}

// ---- One title ----

function useMeta(type: string, id: string) {
  const { addons } = useShelf();
  const able = addons.filter((a) => answers(a, "meta", type, id));
  return useAnswer(`${type} ${id} ${able.map((a) => a.id)}`, async (): Promise<Meta> => {
    let problem: unknown;
    for (const a of able) {
      try {
        const m = await ask<Meta>(a.id, "meta", type, id);
        return { ...m, type, id };
      } catch (e) {
        problem = e;
      }
    }
    // Some add-ons only list titles and stream them.
    const p = previews.get(`x:${type}:${id}`);
    if (!p) throw problem ?? new Error("None of your plugins has details about this title.");
    return { ...p, type, id, background: "", runtime: "", genres: [], cast: [], director: [], rating: "", video: "", videos: [] };
  });
}

export function RemotePage({ open }: { open: string }) {
  const { library, playing } = useShelf();
  const [, type, ...rest] = open.split(":");
  const id = rest.join(":");
  const { data: meta, error } = useMeta(type, id);
  const query = useQuery();
  const watch = query.get("watch");
  const progress = (v: Video) => library.person.progress[`x:${type}:${v.id}`];
  if (error) return <div data-slot="empty"><h1>No Details</h1><p>{error}</p><Button onClick={() => navigate({ open: null })}>Back</Button></div>;
  if (!meta) return <p aria-live="polite">Loading {previews.get(open)?.name ?? "details"}…</p>;

  const videos = videosOf(meta);
  const numbered = videos.some((v) => v.season || v.episode);
  const seasons = numbered ? [...new Set(videos.map((v) => v.season))] : [];
  const last = videos.filter(progress).sort((a, b) => Date.parse(progress(b).at) - Date.parse(progress(a).at))[0];
  const next = !last ? (videos.find((v) => v.season) ?? videos[0]) : finished(progress(last)) ? (videos[videos.indexOf(last) + 1] ?? last) : last;
  const asked = Number(query.get("season") ?? next.season);
  const season = seasons.includes(asked) ? asked : seasons[0];
  const watching = videos.find((v) => v.id === watch);
  const left = resumeFraction(progress(next)) ? `, ${formatTime(progress(next).duration - progress(next).position)} Left` : "";
  return (
    <>
      <section data-slot="work-head" data-kind={kinds[meta.shape] ?? "movie"}>
        <Poster src={meta.poster} />
        <div>
          <h1>{meta.name}</h1>
          <p data-slot="work-line">{[meta.year, meta.runtime, meta.rating && `IMDb ${meta.rating}`].filter(Boolean).join(", ")}</p>
          {meta.genres.length > 0 && <p data-slot="work-line">{meta.genres.join(", ")}</p>}
          <div data-slot="actions">
            <Button variant="primary" onClick={() => navigate({ watch: next.id })}>
              <Icon name="play" /> {left ? "Resume" : "Play"}{numbered ? ` S${next.season} E${next.episode}` : ""}{left}
            </Button>
          </div>
          {meta.overview && <p data-slot="overview">{meta.overview}</p>}
          {meta.director.length > 0 && <p><small>Directed by {meta.director.join(", ")}</small></p>}
          {meta.cast.length > 0 && <p><small>With {meta.cast.slice(0, 6).join(", ")}</small></p>}
        </div>
      </section>
      {meta.videos.length > 0 && (
        <section data-slot="group">
          {seasons.length > 1 && (
            <nav aria-label="Seasons" data-slot="tabs">
              {seasons.map((s) => <Link key={s} to={{ season: String(s) }} aria-current={s === season ? "page" : undefined}>{s ? `Season ${s}` : "Specials"}</Link>)}
            </nav>
          )}
          <ul data-slot="episodes">
            {videos.filter((v) => !numbered || v.season === season).slice(0, 400).map((v) => <VideoRow key={v.id} video={v} numbered={numbered} progress={progress(v)} />)}
          </ul>
        </section>
      )}
      {watching && !playing && <StreamsDialog meta={meta} video={watching} onClose={() => navigate({ watch: null }, true)} />}
    </>
  );
}

const day = new Intl.DateTimeFormat(undefined, { dateStyle: "medium" });

function VideoRow({ video: v, numbered, progress }: { video: Video; numbered: boolean; progress?: Progress }) {
  const fraction = resumeFraction(progress);
  const date = Date.parse(v.released);
  return (
    <li data-slot="episode">
      <Link to={{ watch: v.id }}>
        <span data-slot="video-poster" data-state={v.thumbnail ? "image" : "blank"}>
          {v.thumbnail ? <img src={v.thumbnail} alt="" width="320" height="180" loading="lazy" onError={(e) => (e.currentTarget.hidden = true)} /> : <Icon name="show" />}
          {fraction > 0 && <span data-slot="watched" aria-hidden="true"><span style={{ transform: `scaleX(${fraction})` }} /></span>}
        </span>
        <span>
          <strong>{numbered && `${v.episode}. `}{v.title || `Episode ${v.episode}`}</strong>
          <small>{[finished(progress) && "Watched", date && (date > Date.now() ? `Airs ${day.format(date)}` : day.format(date))].filter(Boolean).join(", ")}</small>
          {v.overview && <span className="overview">{v.overview}</span>}
        </span>
      </Link>
    </li>
  );
}

// ---- Choosing a stream ----

function StreamsDialog({ meta, video, onClose }: { meta: Meta; video: Video; onClose: () => void }) {
  const { addons, isOwner, playRemote } = useShelf();
  const [opening, setOpening] = useState<string>();
  const [error, setError] = useState<string>();
  const able = addons.filter((a) => answers(a, "stream", meta.type, video.id));
  const start = async (addon: string, s: Stream) => {
    setOpening(s.id);
    setError(undefined);
    try {
      playRemote(await openStream(addon, s, meta, video));
    } catch (e) {
      setError(message(e));
      setOpening(undefined);
    }
  };
  return (
    <Dialog open onOpenChange={onClose} aria-labelledby="streams-title">
      <DialogTitle id="streams-title">{video.title || meta.name}</DialogTitle>
      <DialogBody>
        {error && <p role="alert">{error}</p>}
        {video.streams && <StreamList streams={video.streams} opening={opening} onPick={(s) => start("", s)} />}
        {able.map((a) => <PluginStreams key={a.id} addon={a} meta={meta} video={video} opening={opening} onPick={(s) => start(a.id, s)} />)}
        {!able.length && !video.streams && (
          <p>None of your plugins offers a way to watch this. {isOwner ? "Add a plugin with streams in Settings." : "The host’s owner can add one in Settings."}</p>
        )}
      </DialogBody>
      <DialogFooter><Button onClick={onClose}>Close</Button></DialogFooter>
    </Dialog>
  );
}

type Picking = { opening?: string; onPick: (s: Stream) => void };

function PluginStreams({ addon, meta, video, ...picking }: Picking & { addon: Addon; meta: Meta; video: Video }) {
  const { data, error } = useAnswer(`${addon.id} ${meta.type} ${video.id}`, () => ask<Stream[]>(addon.id, "stream", meta.type, video.id));
  return (
    <section>
      <h3>{addon.name}</h3>
      {error ? <p role="alert">{error}</p> : !data ? <p aria-live="polite">Looking for streams…</p> : data.length ? <StreamList streams={data} {...picking} /> : <p>No streams for this one.</p>}
    </section>
  );
}

function StreamList({ streams, opening, onPick }: Picking & { streams: Stream[] }) {
  const torrents = streams.filter((s) => s.kind === "torrent").length;
  return (
    <>
      <ul data-slot="picks">
        {streams.filter((s) => s.kind !== "torrent").map((s, i) => {
          const text = (
            <span>
              {s.name || (s.kind === "youtube" ? "YouTube" : "Stream")}
              <small className="lines">{[s.title, s.size && formatSize(s.size), opening && opening === s.id && "Opening…"].filter(Boolean).join("\n")}</small>
            </span>
          );
          return (
            <li key={i}>
              {s.kind === "play" ? (
                <button type="button" disabled={!!opening} onClick={() => onPick(s)}><Icon name="play" /> {text}</button>
              ) : (
                <a href={s.url} target="_blank" rel="noreferrer"><Icon name="open" /> {text}</a>
              )}
            </li>
          );
        })}
      </ul>
      {torrents > 0 && <p><small>{torrents === 1 ? "1 torrent is" : `${torrents} torrents are`} left out. Playloft plays direct links only.</small></p>}
    </>
  );
}

// ---- Playing ----

const languages = new Intl.DisplayNames(undefined, { type: "language", fallback: "code" });
function languageName(code: string) {
  try {
    return languages.of(code) ?? code;
  } catch {
    return code || "Subtitles";
  }
}

export function RemoteStage({ playing, onProgress, onClose }: { playing: Playing; onProgress: (id: string, p: Progress) => void; onClose: () => void }) {
  const { addons, library, playRemote } = useShelf();
  const { meta, video, item } = playing;
  const able = addons.filter((a) => answers(a, "subtitles", meta.type, video.id));
  const { data: found } = useAnswer(`${meta.type} ${video.id}`, async () =>
    (await Promise.all(able.map((a) => ask<RemoteTrack[]>(a.id, "subtitles", meta.type, video.id).catch(() => [])))).flat(),
  );
  const tracks = useMemo(() => {
    const mine = languageName(navigator.language.split("-")[0]);
    return [...(item.tracks ?? []), ...(found ?? [])]
      .map((t) => ({ ...t, label: languageName(t.lang) }))
      .sort((a, b) => Number(b.label === mine) - Number(a.label === mine) || a.label.localeCompare(b.label));
  }, [item, found]);

  const videos = videosOf(meta);
  const at = videos.findIndex((v) => v.id === video.id);
  const near = (v?: Video) => (v && !(Date.parse(v.released) > Date.now()) ? upcoming(meta, v) : undefined);

  /** Goes on with the same kind of stream when the plugin has one, and asks otherwise. */
  const pick = async (id: string) => {
    const v = videos.find((o) => o.id === id)!;
    try {
      const list = v.streams ?? (await ask<Stream[]>(playing.addon, "stream", meta.type, v.id));
      const same = playing.group ? list.find((s) => s.kind === "play" && s.group === playing.group) : undefined;
      if (same) {
        const p = await openStream(playing.addon, same, meta, v);
        navigate({ watch: v.id }, true);
        return playRemote(p);
      }
    } catch { /* let the person choose */ }
    playRemote(undefined);
    navigate({ watch: v.id }, true);
  };
  return (
    <VideoStage
      item={{ ...item, tracks }}
      progress={library.person.progress[`x:${meta.type}:${video.id}`]}
      previous={near(videos[at - 1])}
      next={near(videos[at + 1])}
      converter={library.converter}
      onPick={(i) => void pick(i.id)}
      onProgress={onProgress}
      onClose={onClose}
    />
  );
}

// ---- Settings ----

const starters = [
  { name: "Cinemeta", url: "https://v3-cinemeta.strem.io/manifest.json", note: "Stremio’s own catalog of movies and shows, with details" },
  { name: "OpenSubtitles", url: "https://opensubtitles-v3.strem.io/manifest.json", note: "Subtitles in many languages for plugin videos" },
];

export function PluginSettings() {
  const { addons, reloadAddons } = useShelf();
  const [adding, setAdding] = useState(false);
  const [removing, setRemoving] = useState<Addon>();
  const [busy, setBusy] = useState<string>();
  const [error, setError] = useState<string>();
  const run = async (what: string, fn: () => Promise<unknown>) => {
    setBusy(what);
    setError(undefined);
    try {
      await fn();
      await reloadAddons();
    } catch (e) {
      setError(message(e));
    }
    setBusy(undefined);
  };
  const add = (url: string) => run(url, () => api("POST", "/addons", { url }));
  const submit = (e: FormEvent<HTMLFormElement>) => {
    e.preventDefault();
    const url = String(new FormData(e.currentTarget).get("url"));
    void run(url, () => api("POST", "/addons", { url }).then(() => setAdding(false)));
  };
  const missing = starters.filter((s) => !addons.some((a) => a.name.startsWith(s.name)));
  return (
    <section>
      <h2>Plugins</h2>
      <p>Stremio add-ons work here. They bring catalogs, details, streams and subtitles to Discover.</p>
      <ul data-slot="rows">
        {addons.map((a) => (
          <li key={a.id}>
            <span className="who">
              {a.logo ? <img src={a.logo} alt="" width="40" height="40" onError={(e) => (e.currentTarget.hidden = true)} /> : <Icon name="plugin" />}
              <span>{a.name} <small>{a.description || `Version ${a.version}`}</small></span>
            </span>
            <span className="row-actions">
              {a.configure && <a className="button" data-variant="quiet" href={a.configure} target="_blank" rel="noreferrer" aria-label={`Configure ${a.name}`}>Configure</a>}
              <Button variant="quiet" aria-label={`Remove ${a.name}`} onClick={() => setRemoving(a)}>Remove</Button>
            </span>
          </li>
        ))}
        {missing.map((s) => (
          <li key={s.url}>
            <span className="who"><Icon name="plugin" /><span>{s.name} <small>{s.note}</small></span></span>
            <Button loading={busy === s.url} onClick={() => add(s.url)} aria-label={`Add ${s.name}`}>Add</Button>
          </li>
        ))}
      </ul>
      {error && !adding && <p role="alert">{error}</p>}
      <Button variant="primary" onClick={() => (setError(undefined), setAdding(true))}><Icon name="plus" /> Add a Plugin</Button>
      <Dialog open={adding} onOpenChange={setAdding} aria-labelledby="plugin-title">
        <DialogTitle id="plugin-title">Add a Plugin</DialogTitle>
        <DialogBody>
          <form id="add-plugin" onSubmit={submit}>
            <Field error={adding ? error : undefined}>
              <FieldLabel>Plugin Link</FieldLabel>
              <FieldInput name="url" type="text" inputMode="url" autoComplete="off" spellCheck={false} placeholder="https://example.com/manifest.json…" required />
              <FieldNote>Paste a Stremio add-on’s link. Links that begin with stremio:// work too.</FieldNote>
            </Field>
          </form>
          <p><small>Plugins are made by other people. One you add learns which titles you open and this host’s internet address. Add only those you trust, and watch only what you may.</small></p>
        </DialogBody>
        <DialogFooter>
          <Button onClick={() => setAdding(false)}>Cancel</Button>
          <Button type="submit" form="add-plugin" variant="primary" loading={!!busy}>Add Plugin</Button>
        </DialogFooter>
      </Dialog>
      <Dialog open={!!removing} onOpenChange={() => setRemoving(undefined)} aria-labelledby="remove-plugin-title">
        <DialogTitle id="remove-plugin-title">Remove {removing?.name}?</DialogTitle>
        <DialogBody><p>Its catalogs and streams disappear for everyone. You can add it again with its link.</p></DialogBody>
        <DialogFooter>
          <Button onClick={() => setRemoving(undefined)}>Cancel</Button>
          <Button variant="danger" loading={!!busy} onClick={() => run("remove", () => api("DELETE", `/addons/${removing!.id}`).then(() => setRemoving(undefined)))}>Remove Plugin</Button>
        </DialogFooter>
      </Dialog>
    </section>
  );
}
