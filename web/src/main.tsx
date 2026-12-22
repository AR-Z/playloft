import "@fontsource-variable/nunito";
import { type CSSProperties, type FormEvent, StrictMode, useCallback, useDeferredValue, useEffect, useMemo, useState } from "react";
import { createRoot } from "react-dom/client";
import { type Library, type Person, type Progress, type Session, api, changeHost, deviceName, message, navigate, useLoad, useQuery } from "./lib";
import { AudioPlayer } from "./audio";
import { PlaylistDialog } from "./cards";
import { ShelfContext, around, buildCatalog } from "./catalog";
import { DiscoverPage, RemoteStage } from "./discover";
import type { Addon, Playing } from "./plugins";
import { Home, MusicPage, SearchPage, VideosPage, WorkPage, WorksPage } from "./pages";
import { Avatar, ProfilePicker, UploadDialog } from "./people";
import { RetryNotice, VideoStage, usePosters } from "./player";
import { PairDialog, SettingsView } from "./settings";
import { TVRemote } from "./tv";
import "./styles.css";
import "./audio.css";
import "./glass.css";
import "./profile.css";
import { Button, Field, FieldInput, FieldLabel, FieldNote, Icon, IconButton, Link, Mark } from "./ui";

// A pairing link carries its code after the #, so it never reaches a server log.
let linkCode = new URLSearchParams(location.hash.slice(1)).get("code") ?? "";
if (linkCode) history.replaceState(null, "", location.pathname + location.search);

function App() {
  const { data: session, error, reload } = useLoad<Session>("/session");
  const [linkError, setLinkError] = useState("");

  useEffect(() => {
    if (!session || !linkCode) return;
    const code = linkCode;
    linkCode = "";
    if (session.signedIn) return;
    api("POST", "/login", { code, device: deviceName() }).then(reload, (e) => setLinkError(message(e)));
  }, [session, reload]);

  useEffect(() => {
    if (session) document.title = `${session.hostName} – Playloft`;
  }, [session]);

  if (error) return <main className="alone"><RetryNotice text={error.message} onRetry={reload} /></main>;
  if (!session) return <main className="alone" aria-busy="true"><p>Connecting…</p></main>;
  if (!session.signedIn) return <SignIn session={session} linkError={linkError} onSignedIn={reload} />;
  return <Signed session={session} onChange={reload} />;
}

function SignIn({ session, linkError, onSignedIn }: { session: Session; linkError: string; onSignedIn: () => void }) {
  const [mode, setMode] = useState<"code" | "password">("code");
  const [error, setError] = useState<string>();
  const [loading, setLoading] = useState(false);
  const submit = async (e: FormEvent<HTMLFormElement>) => {
    e.preventDefault();
    const value = String(new FormData(e.currentTarget).get(mode));
    setLoading(true);
    setError(undefined);
    try {
      await api("POST", "/login", { [mode]: value, device: deviceName() });
      onSignedIn();
    } catch (err) {
      setError(message(err));
    } finally {
      setLoading(false);
    }
  };
  return (
    <main className="alone">
      <Mark width="56" height="56" />
      <h1>{session.hostName}</h1>
      <form onSubmit={submit}>
        {mode === "code" ? (
          <Field key="code" error={error ?? (linkError || undefined)}>
            <FieldLabel>Pairing Code</FieldLabel>
            <FieldInput name="code" placeholder="ABCD-2345…" autoComplete="one-time-code" autoCapitalize="characters" spellCheck={false} required />
            <FieldNote>On the host, open Playloft and choose Add a Device.</FieldNote>
          </Field>
        ) : (
          <Field key="password" error={error}>
            <FieldLabel>Host Password</FieldLabel>
            <FieldInput name="password" type="password" autoComplete="current-password" required />
            <FieldNote>Signing in this way also lets this device change settings.</FieldNote>
          </Field>
        )}
        <Button type="submit" variant="primary" loading={loading}>{mode === "code" ? "Pair This Device" : "Sign In"}</Button>
        {session.hasPassword && (
          <Button variant="quiet" onClick={() => (setError(undefined), setMode(mode === "code" ? "password" : "code"))}>
            {mode === "code" ? "Use the Host Password" : "Use a Pairing Code"}
          </Button>
        )}
        {changeHost && <Button variant="quiet" onClick={changeHost}>Change Host</Button>}
      </form>
    </main>
  );
}

const sections = [
  { type: null, label: "Home", icon: "home" },
  { type: "movies", label: "Movies", icon: "movie" },
  { type: "shows", label: "Shows", icon: "show" },
  { type: "music", label: "Music", icon: "note" },
  { type: "videos", label: "Home Videos", short: "Videos", icon: "camera" },
] as const;
const noAddons: Addon[] = [];
const discover = { type: "discover", label: "Discover", icon: "compass" } as const;

/** Parameters that belong to one page and end when another opens. */
const elsewhere = { open: null, season: null, sort: null, music: null, q: null, view: null, add: null, pair: null, who: null, catalog: null, genre: null, kind: null, watch: null };

function Signed({ session, onChange }: { session: Session; onChange: () => void }) {
  const query = useQuery();
  const { data: library, error, reload, setData } = useLoad<Library>("/library", 30_000);
  const { data: addons = noAddons, reload: reloadAddons } = useLoad<Addon[]>("/addons");
  const [remote, setRemote] = useState<Playing>();
  const watch = query.get("watch");
  // Going back in the browser ends a stream too.
  const stream = remote && remote.video.id === watch ? remote : undefined;
  useEffect(() => {
    if (!watch) setRemote(undefined);
  }, [watch]);
  const type = query.get("type");
  const q = query.get("q") ?? "";
  const open = query.get("open");
  const settings = query.get("view") === "settings";
  const isOwner = session.role === "owner";
  const profile = session.profiles?.find((p) => p.id === session.profile);

  useEffect(() => {
    if (error?.status === 401) onChange();
  }, [error, onChange]);

  // Keep looking while the host is still listing files, and while details are likely to arrive.
  const waiting = library && (library.scanning || Date.now() - Date.parse(library.scannedAt) < 60_000);
  useEffect(() => {
    if (!waiting) return;
    const t = setTimeout(reload, library.scanning ? 1500 : 5000);
    return () => clearTimeout(t);
  }, [library, waiting, reload]);

  // Rebuilding the catalog is worth it only when files or details changed, not on each saved position.
  const catalog = useMemo(() => buildCatalog(library), [library?.items, library?.details]);
  const item = catalog.items.get(query.get("play") ?? "");
  const videos = item?.kind === "video" ? around(catalog, item) : [];
  const at = videos.findIndex((i) => i.id === item?.id);
  const album = item?.kind === "audio" ? catalog.works.get(item.work || `folder:${item.group}`) : undefined;
  const audio = useMemo(() => new Map(catalog.tracks.map((i) => [i.id, i])), [catalog]);

  usePosters(library && !library.converter ? library.items : [], !item && !stream, (id) =>
    setData((l) => l && { ...l, items: l.items.map((i) => (i.id === id ? { ...i, hasArt: true } : i)) }),
  );

  const changePerson = useCallback((fn: (p: Person) => Person) => setData((l) => l && { ...l, person: fn(l.person) }), [setData]);
  const playing = stream?.item.id ?? item?.id;
  const shelf = useMemo(
    () => library && { library, catalog, isOwner, playing, reload, changePerson, addons, reloadAddons, playRemote: setRemote },
    [library, catalog, isOwner, playing, reload, changePerson, addons, reloadAddons],
  );
  // Typing stays ahead of the results, however large the library is.
  const searched = useDeferredValue(q);
  const onProgress = (id: string, p: Progress) => changePerson((o) => ({ ...o, progress: { ...o.progress, [id]: p } }));
  const player = item &&
    !stream &&
    library && {
      item,
      converter: library.converter,
      progress: library.person.progress[item.id],
      onProgress,
      onClose: () => navigate({ play: null, now: null, panel: null }),
    };

  if (query.get("who") === "1" || (session.profiles?.length && !session.profile))
    return (
      <ProfilePicker
        profiles={session.profiles ?? []}
        current={profile}
        onEdited={onChange}
        onPicked={() => (navigate({ who: null, view: null }, true), onChange(), void reload())}
        onCancel={session.profile ? () => navigate({ who: null }, true) : undefined}
      />
    );

  const addTo = query.get("addto");
  const page = () => {
    if (settings) return <SettingsView session={session} isOwner={isOwner} onChange={() => (onChange(), void reload())} />;
    if (q) return <SearchPage q={searched || q} />;
    if (open) return <WorkPage key={open} id={open} />;
    if (type === "movies") return <WorksPage title="Movies" works={catalog.movies} hint="No movies yet. Playloft recognizes files named like “Charade (1963).mp4”, and anything in a folder called Movies." />;
    if (type === "shows") return <WorksPage title="Shows" works={catalog.shows} hint="No shows yet. Playloft recognizes episodes by names like “The Lucy Show S01E02.mkv”." />;
    if (type === "music") return <MusicPage />;
    if (type === "videos") return <VideosPage />;
    if (type === "discover") return <DiscoverPage />;
    return <Home name={profile?.name === "Home" ? undefined : profile?.name} />;
  };

  const tabs = [...sections, ...(addons.length ? [discover] : [])];
  const tab = settings || q || open ? -1 : tabs.findIndex((s) => s.type === type);

  return (
    <div data-slot="app" data-player={item?.kind ?? "none"}>
      <a href="#main" className="skip">Skip to Library</a>
      <header data-slot="top">
        <Link to={{ ...elsewhere, type: null }} className="home" aria-label="Playloft, Home">
          <Mark /> <span translate="no">Playloft</span>
        </Link>
        <nav aria-label="Library" data-slot="sections" data-state={tab < 0 ? "elsewhere" : "here"} style={{ "--at": Math.max(tab, 0), "--count": tabs.length } as CSSProperties}>
          {tabs.map((s, i) => (
            <Link key={s.label} to={{ ...elsewhere, type: s.type }} aria-current={i === tab ? "page" : undefined}>
              <Icon name={s.icon} />
              <span className={"short" in s ? "long" : undefined}>{s.label}</span>
              {"short" in s && <span className="short">{s.short}</span>}
            </Link>
          ))}
        </nav>
        <label data-slot="search">
          <Icon name="search" />
          <input type="search" name="q" aria-label="Search the library" placeholder="Search…" autoComplete="off" value={q} onChange={(e) => navigate({ q: e.target.value || null, view: null }, true)} />
        </label>
        <span data-slot="top-actions">
          {library?.canUpload && library.folderCount > 0 && (
            <IconButton aria-label="Add Files to the Host" onClick={() => navigate({ upload: "1" })}><Icon name="upload" /></IconButton>
          )}
          {isOwner && <IconButton aria-label="Add a Device" onClick={() => navigate({ pair: "1" })}><Icon name="phone" /></IconButton>}
          <Link to={{ ...elsewhere, view: "settings" }} className="icon-button" aria-label="Settings" aria-current={settings ? "page" : undefined}><Icon name="settings" /></Link>
          {profile && (
            <button type="button" className="icon-button" aria-label={`${profile.name}, Switch Profile`} onClick={() => navigate({ who: "1" })}><Avatar profile={profile} /></button>
          )}
        </span>
      </header>
      {library && shelf ? (
        <ShelfContext value={shelf}>
          <TVRemote />
          <main id="main" tabIndex={-1}>
            {library.missing?.map((m) => (
              <p data-slot="notice" role="status" key={m}>Can’t read {m}. Connect its drive, or remove the folder in Settings.</p>
            ))}
            {error && error.status !== 401 && <RetryNotice text={error.message} onRetry={reload} />}
            {page()}
          </main>
          {player &&
            (player.item.kind === "video" ? (
              <VideoStage {...player} previous={videos[at - 1]} next={videos[at + 1]} />
            ) : (
              <AudioPlayer {...player} items={audio} album={album?.items.map((i) => i.id) ?? [player.item.id]} source={album?.title ?? ""} />
            ))}
          {stream && <RemoteStage playing={stream} onProgress={onProgress} onClose={() => (setRemote(undefined), navigate({ watch: null }, true))} />}
          {addTo && <PlaylistDialog id={addTo} onClose={() => navigate({ addto: null }, true)} />}
          {query.get("upload") === "1" && <UploadDialog onClose={() => navigate({ upload: null }, true)} onDone={reload} />}
        </ShelfContext>
      ) : (
        <main id="main" tabIndex={-1}>{error && error.status !== 401 ? <RetryNotice text={error.message} onRetry={reload} /> : <p>Loading…</p>}</main>
      )}
      {isOwner && query.get("pair") === "1" && <PairDialog onClose={() => navigate({ pair: null }, true)} />}
    </div>
  );
}

createRoot(document.getElementById("root")!).render(
  <StrictMode>
    <App />
  </StrictMode>,
);
