import { memo, useMemo, useState } from "react";
import { GroupActions, MoreButton } from "./audio";
import { EpisodeRow, FavoriteButton, MatchDialog, SaveLink, ShelfRow, TrackList, VideoCard, WorkCard } from "./cards";
import { type Work, byFolder, byTitle, episodeName, finished, upNext, usePerson, useShelf } from "./catalog";
import { type Item, formatTime, navigate, playTo, resumeFraction, useQuery } from "./lib";
import { PluginSearch, RemotePage, useSearchCatalogs } from "./discover";
import { remoteItem } from "./plugins";
import { Dropdown } from "./dropdown";
import { Button, Icon, Link } from "./ui";

const newest = (a: { added: number }, b: { added: number }) => b.added - a.added;
const count = (n: number, one: string, many = `${one}s`) => `${new Intl.NumberFormat().format(n)} ${n === 1 ? one : many}`;

// ---- Home ----

/** What to go on with, latest first: half-watched videos, and the next episode of each show. */
function useContinue() {
  const { library, catalog } = useShelf();
  return useMemo(() => {
    const { progress } = library.person;
    const at = (id: string) => Date.parse(progress[id]?.at ?? "") || 0;
    const list: { item: Item; at: number }[] = [];
    for (const i of catalog.items.values())
      if (i.kind === "video" && i.type !== "episode" && resumeFraction(progress[i.id])) list.push({ item: i, at: at(i.id) });
    for (const s of catalog.shows) {
      const last = Math.max(...s.items.map((i) => at(i.id)));
      const next = upNext(s, progress);
      if (last && !finished(progress[next.id])) list.push({ item: next, at: last });
    }
    for (const [key, p] of Object.entries(progress)) if (p.remote && resumeFraction(p)) list.push({ item: remoteItem(key, p.remote), at: at(key) });
    return list.sort((a, b) => b.at - a.at).map((c) => c.item);
  }, [library.person, catalog]);
}

export function Home({ name }: { name?: string }) {
  const { catalog, library } = useShelf();
  const going = useContinue();
  const hour = new Date().getHours();
  const hello = hour < 5 ? "Still up" : hour < 12 ? "Good morning" : hour < 18 ? "Good afternoon" : "Good evening";
  const { movies, shows, albums, clips } = catalog;
  if (!catalog.items.size && !going.length) return <Empty />;

  const fresh = [...movies].sort(newest).find((m) => m.items[0].art);
  const star = going[0] ?? fresh?.items[0] ?? clips.find((c) => c.art);
  const starWork = star?.work ? catalog.works.get(star.work) : undefined;
  const progress = star && library.person.progress[star.id];
  const latestClips = [...clips].sort((a, b) => Date.parse(b.modified) - Date.parse(a.modified)).slice(0, 12);
  return (
    <>
      <section data-slot="hero">
        <div>
          <h1>{hello}{name ? `, ${name}` : ""}</h1>
          {star && (
            <>
              <p>
                {going[0] ? "Pick up where you left off:" : "Something for tonight:"} <strong>{starWork?.title ?? star.title}</strong>
                {star.show && `, ${episodeName(star)}`}
                {progress && resumeFraction(progress) > 0 && `, ${formatTime(progress.duration - progress.position)} left`}
              </p>
              <Link to={playTo(star)} className="button" data-variant="primary">
                <Icon name="play" /> {going[0] ? "Keep Watching" : "Watch Now"}
              </Link>
            </>
          )}
        </div>
        {/* The window in the loft. */}
        {star?.art && (
          <Link to={playTo(star)} data-slot="window" tabIndex={-1} aria-hidden="true">
            <img src={star.art} alt="" width="640" height="480" />
          </Link>
        )}
      </section>
      {going.length > 1 && (
        <ShelfRow title="Keep Watching" data-size="wide">
          {going.slice(0, 12).map((i) => <VideoCard key={i.id} item={i} />)}
        </ShelfRow>
      )}
      <WorkShelf title="Movies" type="movies" works={movies} />
      <WorkShelf title="Shows" type="shows" works={shows} />
      <WorkShelf title="Music" type="music" works={albums} />
      {latestClips.length > 0 && (
        <ShelfRow title="Home Videos" to={{ type: "videos" }} data-size="wide">
          {latestClips.map((i) => <VideoCard key={i.id} item={i} />)}
        </ShelfRow>
      )}
    </>
  );
}

function WorkShelf({ title, type, works }: { title: string; type: string; works: Work[] }) {
  if (!works.length) return null;
  return (
    <ShelfRow title={title} to={{ type }}>
      {[...works].sort(newest).slice(0, 14).map((w) => <WorkCard key={w.key} work={w} />)}
    </ShelfRow>
  );
}

// ---- Movies, shows, music and home videos ----

const orders = {
  title: byTitle,
  newest,
  year: (a: Work, b: Work) => (b.year ?? 0) - (a.year ?? 0) || byTitle(a, b),
};

export function WorksPage({ title, works, hint }: { title: string; works: Work[]; hint: React.ReactNode }) {
  const sort = (useQuery().get("sort") ?? "title") as keyof typeof orders;
  if (!works.length) return <><h1>{title}</h1><div data-slot="empty"><p>{hint}</p></div></>;
  return (
    <>
      <PageHead title={title}>
        <Dropdown
          label="Sort by"
          value={sort}
          choices={[{ value: "title", label: "Title" }, { value: "newest", label: "Newest Added" }, { value: "year", label: "Year" }]}
          onChange={(v) => navigate({ sort: v === "title" ? null : v }, true)}
        />
      </PageHead>
      <Grid works={[...works].sort(orders[sort] ?? byTitle)} />
    </>
  );
}

const PageHead = ({ title, children }: { title: string; children?: React.ReactNode }) => (
  <div data-slot="page-head">
    <h1>{title}</h1>
    {children}
  </div>
);
const Grid = ({ works }: { works: Work[] }) => (
  <ul data-slot="grid" data-kind={works[0]?.kind}>{works.map((w) => <WorkCard key={w.key} work={w} />)}</ul>
);

const musicViews = [
  { view: null, label: "Albums" },
  { view: "artists", label: "Artists" },
  { view: "playlists", label: "Playlists" },
  { view: "songs", label: "Songs" },
];

export function MusicPage() {
  const { catalog } = useShelf();
  const { person } = usePerson();
  const view = useQuery().get("music");
  const songs = useMemo(() => [...catalog.tracks].sort(byTitle), [catalog]);
  return (
    <>
      <PageHead title="Music">
        <nav aria-label="Music" data-slot="tabs">
          {musicViews.map((v) => (
            <Link key={v.label} to={{ music: v.view }} aria-current={view === v.view ? "page" : undefined}>{v.label}</Link>
          ))}
        </nav>
      </PageHead>
      {view === "playlists" ? (
        <ul data-slot="grid" data-kind="album">
          <li data-slot="work-card" data-kind="album">
            <Link to={{ open: "favorites" }}>
              <span data-slot="cover" data-state="favorites"><Icon name="heart" /></span>
              <strong>Favorites</strong>
              <small>{count(person.favorites.length, "item")}</small>
            </Link>
          </li>
          {person.playlists.map((l) => (
            <li data-slot="work-card" data-kind="album" key={l.id}>
              <Link to={{ open: `playlist:${l.id}` }}>
                <Collage ids={l.items} />
                <strong>{l.name}</strong>
                <small>{count(l.items.length, "song")}</small>
              </Link>
            </li>
          ))}
          <li data-slot="work-card" data-kind="album">
            <Link to={{ addto: "new" }}>
              <span data-slot="cover" data-state="new"><Icon name="plus" /></span>
              <strong>New Playlist</strong>
            </Link>
          </li>
        </ul>
      ) : !songs.length ? (
        <div data-slot="empty"><p>No music yet. Copy songs or albums into a hosted folder, and Playloft finds the covers and details.</p></div>
      ) : view === "songs" ? (
        <>
          <GroupActions tracks={songs} name="All Songs" />
          <TrackList tracks={songs} source="All Songs" />
        </>
      ) : (
        <Grid works={view === "artists" ? catalog.artists : catalog.albums} />
      )}
    </>
  );
}

function Collage({ ids }: { ids: string[] }) {
  const { catalog } = useShelf();
  const art = [...new Set(ids.map((id) => catalog.items.get(id)).filter((i) => i?.art).map((i) => i!.work ?? i!.id))]
    .slice(0, 4)
    .map((k) => catalog.works.get(k)?.picture ?? catalog.items.get(k)?.art)
    .filter(Boolean);
  return (
    <span data-slot="cover" data-state={art.length ? "collage" : "blank"} data-count={art.length}>
      {art.length ? art.map((src) => <img key={src} src={src} alt="" width="150" height="150" loading="lazy" />) : <Icon name="note" />}
    </span>
  );
}

export function VideosPage() {
  const { catalog } = useShelf();
  const groups = useMemo(() => byFolder(catalog.clips), [catalog]);
  return (
    <>
      <h1>Home Videos</h1>
      {!groups.length && <div data-slot="empty"><p>Videos that aren’t movies or show episodes appear here, by folder.</p></div>}
      {groups.map((g) => (
        <section data-slot="group" key={g.name}>
          <h2>{g.name} <small>{g.items.length}</small></h2>
          <ul data-slot="grid" data-kind="video">{g.items.map((i) => <VideoCard key={i.id} item={i} />)}</ul>
        </section>
      ))}
    </>
  );
}

export const SearchPage = memo(function SearchPage({ q }: { q: string }) {
  const { catalog } = useShelf();
  const online = useSearchCatalogs().length > 0;
  const words = q.toLowerCase().split(/\s+/).filter(Boolean);
  const hit = (...text: (string | undefined)[]) => {
    const t = text.join(" ").toLowerCase();
    return words.every((w) => t.includes(w));
  };
  const works = (list: Work[]) => list.filter((w) => hit(w.title, w.artist, w.items[0].title, String(w.year ?? "")));
  const rows = [
    ["Movies", works(catalog.movies)],
    ["Shows", works(catalog.shows)],
    ["Albums", works(catalog.albums)],
    ["Artists", works(catalog.artists)],
  ] as const;
  const videos = [...catalog.items.values()].filter((i) => (i.type === "clip" || i.type === "episode") && hit(i.title, i.group));
  const tracks = catalog.tracks.filter((i) => hit(i.title, i.artist, i.album)).slice(0, 100);
  if (!online && !videos.length && !tracks.length && rows.every(([, l]) => !l.length))
    return (
      <div data-slot="empty">
        <h1>Nothing Matches</h1>
        <p>Try a shorter search. Titles, artists, albums and folders all count.</p>
        <Button onClick={() => navigate({ q: null })}>Clear Search</Button>
      </div>
    );
  return (
    <>
      <h1 className="visually-hidden">Search Results</h1>
      {rows.map(([title, list]) => list.length > 0 && (
        <ShelfRow key={title} title={title}>{list.map((w) => <WorkCard key={w.key} work={w} />)}</ShelfRow>
      ))}
      {videos.length > 0 && <ShelfRow title="Videos" data-size="wide">{videos.map((i) => <VideoCard key={i.id} item={i} />)}</ShelfRow>}
      {tracks.length > 0 && <section data-slot="group"><h2>Songs</h2><TrackList tracks={tracks} source="Search" /></section>}
      <PluginSearch q={q} />
    </>
  );
});

// ---- One movie, show, album, artist or playlist ----

export function WorkPage({ id }: { id: string }) {
  const { catalog } = useShelf();
  const work = catalog.works.get(id);
  if (id.startsWith("x:")) return <RemotePage open={id} />;
  if (id === "favorites") return <FavoritesPage />;
  if (id.startsWith("playlist:")) return <PlaylistPage id={id.slice(9)} />;
  if (!work)
    return (
      <div data-slot="empty">
        <h1>No Longer Here</h1>
        <p>Its files were moved or removed from the host.</p>
        <Button onClick={() => navigate({ open: null })}>Back to Home</Button>
      </div>
    );
  return work.kind === "movie" ? <MoviePage work={work} /> : work.kind === "show" ? <ShowPage work={work} /> : work.kind === "album" ? <AlbumPage work={work} /> : <ArtistPage work={work} />;
}

function WorkHead({ work, line, children }: { work: Work; line?: React.ReactNode; children?: React.ReactNode }) {
  const { isOwner } = useShelf();
  const [fixing, setFixing] = useState(false);
  const d = work.detail;
  const art = work.picture ?? work.items[0].art;
  return (
    <section data-slot="work-head" data-kind={work.kind}>
      <span data-slot="cover" data-state={art ? "image" : "blank"}>
        {art ? <img src={art} alt="" width="300" height={work.kind === "movie" || work.kind === "show" ? 450 : 300} /> : <Icon name={work.kind === "artist" ? "person" : work.kind === "album" ? "note" : "movie"} />}
      </span>
      <div>
        <h1>{work.title}</h1>
        <p data-slot="work-line">{line}</p>
        {!!d?.genres?.length && <p data-slot="work-line">{d.genres.join(", ")}</p>}
        <div data-slot="actions">
          {children}
          {isOwner && !work.key.startsWith("folder:") && (
            <MoreButton label={`More for ${work.title}`}>
              {work.kind === "movie" && <SaveLink item={work.items[0]} title={work.title} />}
              <button type="button" onClick={() => setFixing(true)}><Icon name="pencil" /> Fix Details…</button>
            </MoreButton>
          )}
        </div>
        {d?.overview && <p data-slot="overview">{d.overview}</p>}
        {d?.link && <p><small>Details from <a href={d.link} target="_blank" rel="noreferrer">{d.source}</a></small></p>}
      </div>
      {fixing && <MatchDialog work={work} onClose={() => setFixing(false)} />}
    </section>
  );
}

function MoviePage({ work }: { work: Work }) {
  const { library, isOwner } = useShelf();
  const [item] = work.items;
  const p = library.person.progress[item.id];
  return (
    <>
      <WorkHead work={work} line={work.detail?.line || work.year}>
        <Link to={{ play: item.id }} className="button" data-variant="primary">
          <Icon name="play" /> {resumeFraction(p) ? `Resume, ${formatTime(p.duration - p.position)} Left` : "Play"}
        </Link>
        <FavoriteButton item={item} />
        {!isOwner && <MoreButton label={`More for ${work.title}`}><SaveLink item={item} title={work.title} /></MoreButton>}
      </WorkHead>
      {work.items.length > 1 && (
        <section data-slot="group">
          <h2>Versions</h2>
          <ul data-slot="grid" data-kind="video">{work.items.map((i) => <VideoCard key={i.id} item={{ ...i, title: i.file }} />)}</ul>
        </section>
      )}
    </>
  );
}

function ShowPage({ work }: { work: Work }) {
  const { library } = useShelf();
  const query = useQuery();
  const next = upNext(work, library.person.progress);
  const seasons = [...new Set(work.items.map((i) => i.season ?? 0))];
  const asked = Number(query.get("season") ?? next.season ?? 0);
  const season = seasons.includes(asked) ? asked : seasons[0];
  return (
    <>
      <WorkHead work={work} line={[work.detail?.line ?? work.year, count(work.items.length, "episode")].filter(Boolean).join(", ")}>
        <Link to={{ play: next.id }} className="button" data-variant="primary">
          <Icon name="play" /> {resumeFraction(library.person.progress[next.id]) ? "Resume" : "Play"} {episodeName(next)}
        </Link>
      </WorkHead>
      <section data-slot="group">
        <nav aria-label="Seasons" data-slot="tabs">
          {seasons.map((s) => (
            <Link key={s} to={{ season: String(s) }} aria-current={s === season ? "page" : undefined}>{s ? `Season ${s}` : "Specials"}</Link>
          ))}
        </nav>
        <ul data-slot="episodes">
          {work.items.filter((i) => (i.season ?? 0) === season).map((i) => (
            <EpisodeRow key={i.id} item={i} overview={work.detail?.episodes?.[`${i.season ?? 0}-${i.episode}`]?.overview} />
          ))}
        </ul>
      </section>
    </>
  );
}

function AlbumPage({ work }: { work: Work }) {
  const line = (
    <>
      {work.artistKey && work.artist ? <Link to={{ open: work.artistKey }}>{work.artist}</Link> : work.artist}
      {work.artist && ", "}
      {work.year ? `${work.year}, ` : ""}
      {count(work.items.length, "song")}
    </>
  );
  return (
    <>
      <WorkHead work={work} line={line}><GroupActions tracks={work.items} name={work.title} /></WorkHead>
      <TrackList tracks={work.items} source={work.title} numbered={!work.key.startsWith("folder:")} />
    </>
  );
}

function ArtistPage({ work }: { work: Work }) {
  const { catalog } = useShelf();
  const albums = catalog.albums.filter((a) => a.artistKey === work.key).sort(orders.year);
  return (
    <>
      <WorkHead work={work} line={[count(albums.length, "album"), count(work.items.length, "song")].join(", ")}><GroupActions tracks={work.items} name={work.title} /></WorkHead>
      <ShelfRow title="Albums">{albums.map((a) => <WorkCard key={a.key} work={a} />)}</ShelfRow>
      <section data-slot="group"><h2>Songs</h2><TrackList tracks={work.items} source={work.title} /></section>
    </>
  );
}

function PlaylistPage({ id }: { id: string }) {
  const { catalog } = useShelf();
  const { person, savePlaylist, removePlaylist } = usePerson();
  const [asking, setAsking] = useState(false);
  const list = person.playlists.find((l) => l.id === id);
  if (!list) return <div data-slot="empty"><h1>Playlist Not Found</h1><p>It may belong to another profile.</p><Button onClick={() => navigate({ open: null, type: "music", music: "playlists" })}>All Playlists</Button></div>;
  const known = list.items.filter((i) => catalog.items.has(i));
  const tracks = known.map((i) => catalog.items.get(i)!);
  const move = (at: number, by: number) => {
    const items = [...known];
    const [it] = items.splice(at, 1);
    items.splice(at + by, 0, it);
    void savePlaylist({ ...list, items });
  };
  return (
    <>
      <section data-slot="work-head" data-kind="album">
        <Collage ids={list.items} />
        <div>
          <h1>
            <input
              key={list.id}
              className="title-input"
              aria-label="Playlist name"
              defaultValue={list.name}
              maxLength={80}
              onKeyDown={(e) => e.key === "Enter" && e.currentTarget.blur()}
              onBlur={(e) => {
                const name = e.currentTarget.value.trim();
                if (!name) e.currentTarget.value = list.name;
                else if (name !== list.name) void savePlaylist({ ...list, name });
              }}
            />
          </h1>
          <p data-slot="work-line">{count(tracks.length, "song")}</p>
          <div data-slot="actions">
            {tracks.length > 0 && <GroupActions tracks={tracks} name={list.name} />}
            <Button variant={asking ? "danger" : "quiet"} onBlur={() => setAsking(false)} onClick={() => (asking ? removePlaylist(list.id).then(() => navigate({ open: null, type: "music", music: "playlists" })) : setAsking(true))}>
              <Icon name="trash" /> {asking ? "Delete for Good?" : "Delete Playlist"}
            </Button>
          </div>
        </div>
      </section>
      {tracks.length ? (
        <TrackList
          tracks={tracks}
          source={list.name}
          extra={(_, at) => (
            <>
              {at > 0 && <button type="button" onClick={() => move(at, -1)}><Icon name="up" /> Move Up</button>}
              {at < tracks.length - 1 && <button type="button" onClick={() => move(at, 1)}><Icon name="down" /> Move Down</button>}
              <button type="button" onClick={() => savePlaylist({ ...list, items: known.filter((_, i) => i !== at) })}><Icon name="close" /> Remove from Playlist</button>
            </>
          )}
        />
      ) : (
        <p>Empty so far. On any song, open the ••• menu and choose Add to Playlist.</p>
      )}
    </>
  );
}

function FavoritesPage() {
  const { catalog } = useShelf();
  const items = usePerson().person.favorites.map((f) => catalog.items.get(f)).filter((i) => !!i).reverse();
  const tracks = items.filter((i) => i.kind === "audio");
  const videos = items.filter((i) => i.kind === "video");
  return (
    <>
      <PageHead title="Favorites">{tracks.length > 0 && <GroupActions tracks={tracks} name="Favorites" />}</PageHead>
      {!items.length && <div data-slot="empty"><p>Nothing here yet. Choose the heart on a movie or a song to keep it close.</p></div>}
      {videos.length > 0 && <ShelfRow title="Videos" data-size="wide">{videos.map((i) => <VideoCard key={i.id} item={i} />)}</ShelfRow>}
      {tracks.length > 0 && <TrackList tracks={tracks} source="Favorites" />}
    </>
  );
}

function Empty() {
  const { library, isOwner } = useShelf();
  if (library.scanning)
    return <div data-slot="empty" aria-live="polite"><h1>Reading Your Folders…</h1><p>Files appear here as soon as the host has listed them.</p></div>;
  if (library.folderCount)
    return <div data-slot="empty"><h1>The Shelves Are Empty</h1><p>Copy movies, shows, music or home videos into a hosted folder. They show up within 2 minutes.</p></div>;
  return (
    <div data-slot="empty">
      <h1>Welcome to Playloft</h1>
      <p>
        {isOwner
          ? "Pick a folder of videos or music on this host. Playloft puts everything on the right shelf and leaves your files where they are."
          : "The host isn’t sharing a folder yet. Add one from the Playloft window on that computer."}
      </p>
      {isOwner && <Button variant="primary" onClick={() => navigate({ view: "settings", add: "1" })}><Icon name="folder" /> Add a Folder</Button>}
    </div>
  );
}
