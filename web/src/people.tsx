import { type CSSProperties, type FormEvent, useEffect, useRef, useState } from "react";
import { type Profile, api, message, useLoad } from "./lib";
import { Dropdown } from "./dropdown";
import { EditProfileDialog } from "./profile";
import { Button, Dialog, DialogBody, DialogFooter, DialogTitle, Field, FieldInput, FieldLabel, FieldNote, Icon, Mark } from "./ui";

export function Avatar({ profile, size = 36 }: { profile: Profile; size?: number }) {
  return (
    <span data-slot="avatar" aria-hidden="true" style={{ "--who": profile.color, width: size, height: size, fontSize: size * 0.45 } as CSSProperties}>
      {profile.photo ? <img src={`/api/profiles/${profile.id}/photo?v=${profile.photo}`} alt="" width={size} height={size} /> : [...profile.name][0]?.toUpperCase()}
    </span>
  );
}

/** "Who's here?": shown when a device has no profile yet, and to switch. */
export function ProfilePicker({ profiles, current, onPicked, onEdited, onCancel }: {
  profiles: Profile[];
  /** The profile this device uses now, which its person may edit. */
  current?: Profile;
  onPicked: () => void;
  onEdited: () => void;
  onCancel?: () => void;
}) {
  const [editing, setEditing] = useState(false);
  const [adding, setAdding] = useState(false);
  const [error, setError] = useState<string>();
  const pick = async (id: string) => {
    try {
      await api("PUT", "/profile", { id });
      onPicked();
    } catch (e) {
      setError(message(e));
    }
  };
  const create = async (e: FormEvent<HTMLFormElement>) => {
    e.preventDefault();
    const name = String(new FormData(e.currentTarget).get("name"));
    try {
      await pick((await api<Profile>("POST", "/profiles", { name })).id);
    } catch (err) {
      setError(message(err));
    }
  };
  return (
    <main data-slot="who">
      <Mark width="72" height="68" />
      <h1>Who’s Here?</h1>
      <ul>
        {profiles.map((p) => (
          <li key={p.id}>
            <button type="button" onClick={() => pick(p.id)}>
              <Avatar profile={p} size={96} />
              {p.name}
            </button>
          </li>
        ))}
        {!adding && (
          <li>
            <button type="button" onClick={() => setAdding(true)}>
              <span data-slot="avatar" data-state="new"><Icon name="plus" /></span>
              Add Someone
            </button>
          </li>
        )}
      </ul>
      {adding && (
        <form onSubmit={create}>
          <Field error={error}>
            <FieldLabel>Name</FieldLabel>
            <FieldInput name="name" autoFocus autoComplete="off" maxLength={30} required />
            <FieldNote>Everyone gets their own playlists, favorites and place in each film.</FieldNote>
          </Field>
          <Button type="submit" variant="primary">Add Profile</Button>
        </form>
      )}
      {!adding && error && <p role="alert">{error}</p>}
      <div data-slot="actions">
        {current && !adding && <Button onClick={() => setEditing(true)}><Icon name="pencil" /> Edit My Profile</Button>}
        {onCancel && <Button variant="quiet" onClick={onCancel}>Cancel</Button>}
      </div>
      {editing && current && <EditProfileDialog profile={current} onClose={() => setEditing(false)} onSaved={onEdited} />}
    </main>
  );
}

// ---- Adding files ----

type Upload = { file: File; sent: number; state: "waiting" | "sending" | "done" | "failed"; error?: string };

export function UploadDialog({ onClose, onDone }: { onClose: () => void; onDone: () => void }) {
  const { data: folders, error } = useLoad<string[]>("/upload");
  const [folder, setFolder] = useState(0);
  const [list, setList] = useState<Upload[]>([]);
  const current = useRef<XMLHttpRequest | null>(null);
  const change = (file: File, c: Partial<Upload>) => setList((l) => l.map((u) => (u.file === file ? { ...u, ...c } : u)));
  const add = (files: FileList | null) => {
    // Copied at once: the browser empties this list when the field is cleared.
    const more = [...(files ?? [])].map((file) => ({ file, sent: 0, state: "waiting" as const }));
    setList((l) => [...l, ...more]);
  };

  const sending = list.some((u) => u.state === "sending");
  const next = list.find((u) => u.state === "waiting");
  useEffect(() => {
    if (sending || !next) return;
    // XMLHttpRequest still is the way to see how much has been sent.
    const x = new XMLHttpRequest();
    const { file } = next;
    current.current = x;
    change(file, { state: "sending" });
    x.upload.onprogress = (e) => change(file, { sent: e.loaded });
    x.onload = () => {
      if (x.status === 204) return change(file, { state: "done", sent: file.size }), onDone();
      let error = `The host answered with error ${x.status}.`;
      try {
        error = JSON.parse(x.responseText).error;
      } catch { /* keep the general message */ }
      change(file, { state: "failed", error });
    };
    x.onerror = () => change(file, { state: "failed", error: "The connection to the host was lost." });
    x.open("POST", `/api/upload?folder=${folder}&name=${encodeURIComponent(file.name)}`);
    x.send(file);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [sending, next?.file]);
  useEffect(() => () => current.current?.abort(), []);

  return (
    <Dialog open onOpenChange={onClose} aria-labelledby="upload-title">
      <DialogTitle id="upload-title">Add Files to the Host</DialogTitle>
      <DialogBody>
        {error && <p role="alert">{error.message}</p>}
        {folders?.length === 0 && <p role="alert">The host has no folder to put files in yet. Add one in Settings.</p>}
        {!!folders?.length && (
          <>
            {folders.length > 1 && (
              <div>
                <Dropdown label="Put them in" value={String(folder)} disabled={sending} choices={folders.map((f, i) => ({ value: String(i), label: f }))} onChange={(v) => setFolder(Number(v))} />
              </div>
            )}
            <label data-slot="drop" onDragOver={(e) => e.preventDefault()} onDrop={(e) => (e.preventDefault(), add(e.dataTransfer.files))}>
              <Icon name="upload" />
              <span>Choose videos or music<span className="mouse-only">, or drop them here</span></span>
              <input type="file" multiple accept="video/*,audio/*,.mkv,.flac,.srt,.vtt,.lrc" onChange={(e) => (add(e.target.files), (e.target.value = ""))} />
            </label>
            <ul data-slot="uploads" aria-live="polite">
              {list.map((u, i) => (
                <li key={i}>
                  <span>{u.file.name}</span>
                  <small>{{ waiting: "Waiting", sending: `${Math.round((u.sent / (u.file.size || 1)) * 100)}%`, done: "Added", failed: u.error }[u.state]}</small>
                  {u.state === "sending" && <progress max={u.file.size || 1} value={u.sent} aria-label={u.file.name} />}
                </li>
              ))}
            </ul>
          </>
        )}
      </DialogBody>
      <DialogFooter>
        <Button variant={sending ? "secondary" : "primary"} onClick={onClose}>{sending ? "Stop Sending" : "Done"}</Button>
      </DialogFooter>
    </Dialog>
  );
}
