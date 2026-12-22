import { type FormEvent, useEffect, useState } from "react";
import { type Profile, type Session, type Settings, api, changeHost, formatAgo, message, navigate, openSaved, useLoad, useQuery } from "./lib";
import { PluginSettings } from "./discover";
import { Avatar } from "./people";
import { EditProfileDialog } from "./profile";
import { Button, Dialog, DialogBody, DialogFooter, DialogTitle, Field, FieldInput, FieldLabel, FieldNote, Icon, Link, Switch } from "./ui";

/** Runs a request and tracks its loading and error states. */
function useAction<A extends unknown[]>(fn: (...a: A) => Promise<unknown>) {
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState<string>();
  const run = async (...a: A) => {
    setLoading(true);
    setError(undefined);
    try {
      await fn(...a);
    } catch (e) {
      setError(message(e));
    } finally {
      setLoading(false);
    }
  };
  return { run, loading, error };
}

export function SettingsView({ session, isOwner, onChange }: { session: Session; isOwner: boolean; onChange: () => void }) {
  return (
    <div data-slot="settings">
      <h1>Settings</h1>
      <p>Connected to <span translate="no">{session.hostName}</span>.</p>
      {openSaved && <section><Button onClick={openSaved}><Icon name="download" /> Saved on This iPhone</Button></section>}
      <MyProfile session={session} onChange={onChange} />
      {isOwner ? <OwnerSettings profiles={session.profiles ?? []} onChange={onChange} /> : <p>This device can play media. To change what’s hosted, use the Playloft window on the host, or sign out and sign in with its password.</p>}
      <Peers />
      <SignOut />
    </div>
  );
}

function MyProfile({ session, onChange }: { session: Session; onChange: () => void }) {
  const [editing, setEditing] = useState(false);
  const me = session.profiles?.find((p) => p.id === session.profile);
  if (!me) return null;
  return (
    <section>
      <h2>Your Profile</h2>
      <div data-slot="me">
        <Avatar profile={me} size={72} />
        <strong>{me.name}</strong>
        <Button onClick={() => setEditing(true)}><Icon name="pencil" /> Edit Profile</Button>
      </div>
      {editing && <EditProfileDialog profile={me} onClose={() => setEditing(false)} onSaved={onChange} />}
    </section>
  );
}

function OwnerSettings({ profiles, onChange }: { profiles: Profile[]; onChange: () => void }) {
  const { data: s, error, reload } = useLoad<Settings>("/settings");
  const adding = useQuery().get("add") === "1";
  const [removing, setRemoving] = useState<{ kind: "folder" | "device" | "profile"; id: string; name: string }>();
  const [editing, setEditing] = useState<Profile>();
  const remove = useAction(async () => {
    if (!removing) return;
    if (removing.kind === "folder") await api("DELETE", `/folders?path=${encodeURIComponent(removing.id)}`);
    else await api("DELETE", `/${removing.kind}s/${removing.id}`);
    setRemoving(undefined);
    await reload();
    onChange();
  });
  if (error) return <p role="alert">{error.message}</p>;
  if (!s) return <p>Loading…</p>;
  return (
    <>
      <section>
        <h2>Hosted Folders</h2>
        {s.folders.length > 0 ? (
          <ul data-slot="rows">
            {s.folders.map((f) => (
              <li key={f}>
                <span className="path" translate="no">{f}</span>
                <Button variant="quiet" aria-label={`Stop Hosting ${f}`} onClick={() => setRemoving({ kind: "folder", id: f, name: f })}>
                  Stop Hosting
                </Button>
              </li>
            ))}
          </ul>
        ) : (
          <p>No folders yet.</p>
        )}
        <Button variant="primary" onClick={() => navigate({ add: "1" })}>
          <Icon name="folder" /> Add a Folder
        </Button>
      </section>

      <PluginSettings />

      <section>
        <h2>Devices</h2>
        <ul data-slot="rows">
          {s.devices.map((d) => (
            <li key={d.id}>
              <span>
                {d.name}
                <small>
                  {d.current ? "This device" : `Last used ${formatAgo(d.lastSeen)}`}
                  {d.role === "owner" ? ", can change settings" : ", can only play"}
                </small>
              </span>
              {!d.current && (
                <Button variant="quiet" aria-label={`Remove ${d.name}`} onClick={() => setRemoving({ kind: "device", id: d.id, name: d.name })}>
                  Remove
                </Button>
              )}
            </li>
          ))}
        </ul>
        <Button onClick={() => navigate({ pair: "1" })}>
          <Icon name="phone" /> Add a Device
        </Button>
      </section>

      <Options settings={s} onChanged={() => (reload(), onChange())} />

      <section>
        <h2>Profiles</h2>
        <ul data-slot="rows">
          {profiles.map((p) => (
            <li key={p.id}>
              <span className="who"><Avatar profile={p} /> {p.name}</span>
              <span className="row-actions">
                <Button variant="quiet" aria-label={`Edit ${p.name}`} onClick={() => setEditing(p)}>Edit</Button>
                {profiles.length > 1 && (
                  <Button variant="quiet" aria-label={`Delete ${p.name}`} onClick={() => setRemoving({ kind: "profile", id: p.id, name: p.name })}>Delete</Button>
                )}
              </span>
            </li>
          ))}
        </ul>
        <Button onClick={() => navigate({ who: "1" })}><Icon name="plus" /> Add or Switch Profile</Button>
        {editing && <EditProfileDialog profile={editing} onClose={() => setEditing(undefined)} onSaved={onChange} />}
      </section>

      <NameForm settings={s} onSaved={() => (reload(), onChange())} />
      <PasswordForm hasPassword={s.hasPassword} onSaved={reload} />

      {adding && (
        <FolderPicker
          onClose={() => navigate({ add: null }, true)}
          onAdded={async () => {
            navigate({ add: null }, true);
            await reload();
            onChange();
          }}
        />
      )}
      <Dialog open={!!removing} onOpenChange={() => setRemoving(undefined)} aria-labelledby="remove-title">
        <DialogTitle id="remove-title">{{ folder: "Stop Hosting This Folder?", device: "Remove This Device?", profile: "Delete This Profile?" }[removing?.kind ?? "device"]}</DialogTitle>
        <DialogBody>
          <p className="path">{removing?.name}</p>
          <p>
            {{
              folder: "It disappears from every device. The files themselves stay where they are.",
              device: "It loses access right away. You can pair it again later.",
              profile: "Its playlists, favorites and watch history are deleted for good. Movies and music stay.",
            }[removing?.kind ?? "device"]}
          </p>
          {remove.error && <p role="alert">{remove.error}</p>}
        </DialogBody>
        <DialogFooter>
          <Button onClick={() => setRemoving(undefined)}>Cancel</Button>
          <Button variant="danger" loading={remove.loading} onClick={() => remove.run()}>
            {{ folder: "Stop Hosting", device: "Remove Device", profile: "Delete Profile" }[removing?.kind ?? "device"]}
          </Button>
        </DialogFooter>
      </Dialog>
    </>
  );
}

function Options({ settings: s, onChanged }: { settings: Settings; onChanged: () => void }) {
  const save = useAction(async (change: Partial<Settings["options"]>) => {
    await api("PUT", "/options", change);
    onChanged();
  });
  return (
    <section>
      <h2>Options</h2>
      <Switch
        label="Look Up Details Online"
        note="Finds posters, descriptions and lyrics on Wikipedia, TVmaze, MusicBrainz and LRCLIB. Only titles and artist names are sent."
        checked={s.options.lookup}
        onChange={(e) => save.run({ lookup: e.target.checked })}
      />
      <Switch
        label="Let Paired Devices Add Files"
        note="Phones and laptops can copy videos and music into your hosted folders."
        checked={s.options.allowUploads}
        onChange={(e) => save.run({ allowUploads: e.target.checked })}
      />
      {s.desktop && (
        <Switch
          label="Start with This Computer"
          note="Hosting begins when you sign in to the computer, without opening a window."
          checked={s.options.autostart}
          onChange={(e) => save.run({ autostart: e.target.checked })}
        />
      )}
      {!s.converter && <p role="status">FFmpeg isn’t installed on this host, so formats like MKV and AVI only play where the device supports them. Install it and restart Playloft to have them converted.</p>}
      {save.error && <p role="alert">{save.error}</p>}
    </section>
  );
}

function NameForm({ settings, onSaved }: { settings: Settings; onSaved: () => void }) {
  const [saved, setSaved] = useState(false);
  const save = useAction(async (e: FormEvent<HTMLFormElement>) => {
    const f = new FormData(e.currentTarget);
    setSaved(false);
    await api("PUT", "/settings", { name: f.get("name"), publicUrl: f.get("publicUrl") });
    setSaved(true);
    onSaved();
  });
  return (
    <section>
      <h2>This Host</h2>
      <form onSubmit={(e) => (e.preventDefault(), save.run(e))}>
        <Field>
          <FieldLabel>Name</FieldLabel>
          <FieldInput name="name" defaultValue={settings.name} autoComplete="off" maxLength={60} />
          <FieldNote>What your other devices call this host. The network name updates at the next start.</FieldNote>
        </Field>
        <Field error={save.error}>
          <FieldLabel>Public Address (Optional)</FieldLabel>
          <FieldInput name="publicUrl" type="url" inputMode="url" defaultValue={settings.publicUrl} placeholder="https://media.example.com…" autoComplete="off" spellCheck={false} />
          <FieldNote>For a VPS behind HTTPS. Pairing links use it instead of a local address.</FieldNote>
        </Field>
        <Button type="submit" loading={save.loading}>Save Host Details</Button>
        <span aria-live="polite">{saved && "Saved"}</span>
      </form>
    </section>
  );
}

function PasswordForm({ hasPassword, onSaved }: { hasPassword: boolean; onSaved: () => void }) {
  const [saved, setSaved] = useState(false);
  const save = useAction(async (form: HTMLFormElement) => {
    setSaved(false);
    await api("PUT", "/password", { password: new FormData(form).get("password") });
    form.reset();
    setSaved(true);
    onSaved();
  });
  return (
    <section>
      <h2>Host Password</h2>
      <form onSubmit={(e) => (e.preventDefault(), save.run(e.currentTarget))}>
        <Field error={save.error}>
          <FieldLabel>{hasPassword ? "New Password" : "Password"}</FieldLabel>
          <FieldInput name="password" type="password" autoComplete="new-password" required />
          <FieldNote>
            Anyone who signs in with it can change settings and see this host’s folders. To let a device only play, pair it with a code instead.
          </FieldNote>
        </Field>
        <Button type="submit" loading={save.loading}>{hasPassword ? "Change Password" : "Set Password"}</Button>
        <span aria-live="polite">{saved && "Saved"}</span>
      </form>
    </section>
  );
}

type Listing = { path: string; parent: string; dirs: { name: string; path: string }[] };

function FolderPicker({ onClose, onAdded }: { onClose: () => void; onAdded: () => void }) {
  const [path, setPath] = useState("");
  const { data, error } = useLoad<Listing>(`/browse?path=${encodeURIComponent(path)}`);
  const add = useAction(async (p: string) => {
    await api("POST", "/folders", { path: p });
    onAdded();
  });
  return (
    <Dialog open onOpenChange={onClose} aria-labelledby="picker-title">
      <DialogTitle id="picker-title">Add a Folder</DialogTitle>
      <DialogBody>
        <form id="picker" onSubmit={(e) => (e.preventDefault(), add.run(String(new FormData(e.currentTarget).get("path"))))}>
          <Field error={add.error ?? error?.message}>
            <FieldLabel>Folder on the Host</FieldLabel>
            <FieldInput key={path} name="path" defaultValue={path} placeholder="Choose below, or type a full path…" autoComplete="off" spellCheck={false} required />
            <FieldNote>Everything inside is included, folders and all.</FieldNote>
          </Field>
        </form>
        <ul data-slot="folder-list" aria-label="Folders">
          {path && (
            <li>
              <button type="button" onClick={() => setPath(data?.parent ?? "")}>
                <Icon name="back" /> Up One Level
              </button>
            </li>
          )}
          {data?.dirs.map((d) => (
            <li key={d.path}>
              <button type="button" onClick={() => setPath(d.path)}>
                <Icon name="folder" /> <span>{d.name}</span>
              </button>
            </li>
          ))}
          {data && !data.dirs.length && <li><p>No folders inside this one.</p></li>}
        </ul>
      </DialogBody>
      <DialogFooter>
        <Button onClick={onClose}>Cancel</Button>
        <Button type="submit" form="picker" variant="primary" loading={add.loading}>Host This Folder</Button>
      </DialogFooter>
    </Dialog>
  );
}

type Pairing = { code: string; expires: string; links: { address: string; qr: string }[] };

export function PairDialog({ onClose }: { onClose: () => void }) {
  const [pairing, setPairing] = useState<Pairing>();
  const [pick, setPick] = useState(0);
  const create = useAction(async () => setPairing(await api<Pairing>("POST", "/pair")));
  useEffect(() => {
    void create.run();
    // One code each time the dialog opens.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);
  const link = pairing?.links[pick];
  return (
    <Dialog open onOpenChange={onClose} aria-labelledby="pair-title" className="pair">
      <DialogTitle id="pair-title">Add a Device</DialogTitle>
      <DialogBody>
        {create.error && <p role="alert">{create.error}</p>}
        {!pairing && !create.error && <p>Creating a code…</p>}
        {pairing && !link && <p role="alert">This host isn’t on a network. Connect it, then create a new code.</p>}
        {pairing && link && (
          <>
            <img src={link.qr} alt={`QR code that opens ${link.address} and signs in`} width="232" height="232" />
            <div>
              <p>Point your phone’s camera at the code. Your phone needs to be on the same network, unless this host has a public address.</p>
              <p>Or open this address and enter the code:</p>
              <p className="path" translate="no">{link.address}</p>
              <p data-slot="pair-code" translate="no">{pairing.code}</p>
              <p>
                <small>
                  Works once, until {new Intl.DateTimeFormat(undefined, { timeStyle: "short" }).format(new Date(pairing.expires))}.
                </small>
              </p>
              {pairing.links.length > 1 && (
                <Button variant="quiet" onClick={() => setPick((pick + 1) % pairing.links.length)}>
                  Try Another Address
                </Button>
              )}
            </div>
          </>
        )}
      </DialogBody>
      <DialogFooter>
        <Button loading={create.loading} onClick={() => create.run()}>New Code</Button>
        <Button variant="primary" onClick={onClose}>Done</Button>
      </DialogFooter>
    </Dialog>
  );
}

function Peers() {
  const { data, error } = useLoad<{ name: string; url: string }[]>("/peers");
  return (
    <section>
      <h2>Other Hosts on This Network</h2>
      {error ? <p role="alert">{error.message}</p> : !data ? <p>Looking…</p> : !data.length ? (
        <p>None found. A host shows up here while Playloft is open on that computer. You can also type its address in your browser.</p>
      ) : (
        <ul data-slot="rows">
          {data.map((p) => (
            <li key={p.url}>
              <span>{p.name}<small translate="no">{p.url}</small></span>
              <a className="button" data-variant="secondary" href={p.url}>Open Library</a>
            </li>
          ))}
        </ul>
      )}
    </section>
  );
}

function SignOut() {
  const out = useAction(async () => {
    await api("POST", "/logout");
    location.href = "/";
  });
  return (
    <section data-slot="settings-end">
      <Link to={{ view: null }} className="button" data-variant="secondary">Back to Library</Link>
      {changeHost && <Button onClick={changeHost}>Change Host</Button>}
      <Button variant="quiet" loading={out.loading} onClick={() => out.run()}>Sign Out of This Host</Button>
      {out.error && <p role="alert">{out.error}</p>}
    </section>
  );
}
