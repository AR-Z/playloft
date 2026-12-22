import { type CSSProperties, type FormEvent, type KeyboardEvent, type PointerEvent, useEffect, useRef, useState } from "react";
import { type Profile, api, message, profileColors } from "./lib";
import { Avatar } from "./people";
import { Button, Dialog, DialogBody, DialogFooter, DialogTitle, Field, FieldInput, FieldLabel, Icon } from "./ui";

const stage = 220; // as in profile.css
const largest = 4;

type Picked = { image: HTMLImageElement; x: number; y: number; zoom: number };

const scaleOf = (p: Picked) => (stage / Math.min(p.image.naturalWidth, p.image.naturalHeight)) * p.zoom;

/** Keeps the circle filled: the picture can never be dragged past its own edge. */
function within(p: Picked): Picked {
  const zoom = Math.min(largest, Math.max(1, p.zoom));
  const k = scaleOf({ ...p, zoom });
  const room = (side: number) => Math.max(0, (side * k - stage) / 2);
  const hold = (v: number, most: number) => Math.min(most, Math.max(-most, v));
  return { ...p, zoom, x: hold(p.x, room(p.image.naturalWidth)), y: hold(p.y, room(p.image.naturalHeight)) };
}

/** Draws the chosen square. Going through a canvas also drops the place and time a phone writes into photos. */
function cropped(p: Picked) {
  const canvas = document.createElement("canvas");
  canvas.width = canvas.height = 512;
  const g = canvas.getContext("2d")!;
  const k = scaleOf(p);
  const side = stage / k;
  g.fillStyle = "#fff";
  g.fillRect(0, 0, 512, 512);
  g.imageSmoothingQuality = "high";
  g.drawImage(p.image, p.image.naturalWidth / 2 - p.x / k - side / 2, p.image.naturalHeight / 2 - p.y / k - side / 2, side, side, 0, 0, 512, 512);
  return canvas.toDataURL("image/jpeg", 0.88).split(",")[1];
}

export function EditProfileDialog({ profile, onClose, onSaved }: { profile: Profile; onClose: () => void; onSaved: () => void }) {
  const [name, setName] = useState(profile.name);
  const [color, setColor] = useState(profile.color);
  const [picked, setPicked] = useState<Picked>();
  const [removed, setRemoved] = useState(false);
  const [error, setError] = useState<string>();
  const [saving, setSaving] = useState(false);
  const file = useRef<HTMLInputElement>(null);
  const address = picked?.image.src;
  useEffect(() => () => {
    if (address) URL.revokeObjectURL(address);
  }, [address]);

  const choose = async (f?: File) => {
    if (!f) return;
    const image = new Image();
    image.src = URL.createObjectURL(f);
    try {
      await image.decode();
      if (!image.naturalWidth) throw new Error();
      setPicked({ image, x: 0, y: 0, zoom: 1 });
      setRemoved(false);
      setError(undefined);
    } catch {
      URL.revokeObjectURL(image.src);
      setError("This device can’t open that picture. Try a JPEG or PNG.");
    }
  };
  const save = async (e: FormEvent) => {
    e.preventDefault();
    setSaving(true);
    setError(undefined);
    try {
      await api("PUT", `/profiles/${profile.id}`, { name, color, ...(picked ? { photo: cropped(picked) } : removed && { photo: "" }) });
      onSaved();
      onClose();
    } catch (err) {
      setError(message(err));
      setSaving(false);
    }
  };
  const shown: Profile = { ...profile, name: name.trim() || profile.name, color, photo: removed ? undefined : profile.photo };
  const hasPhoto = !!picked || !!shown.photo;
  return (
    <Dialog open onOpenChange={onClose} aria-labelledby="profile-title">
      <DialogTitle id="profile-title">Edit Profile</DialogTitle>
      <DialogBody>
        <form id="edit-profile" data-slot="edit-profile" onSubmit={save}>
          {picked ? <Crop picked={picked} onChange={(move) => setPicked((p) => p && within(move(p)))} /> : <Avatar profile={shown} size={120} />}
          <div data-slot="choices">
            <Button onClick={() => file.current?.click()}><Icon name="photo" /> {hasPhoto ? "Change Photo" : "Choose Photo"}</Button>
            {hasPhoto && <Button variant="quiet" onClick={() => (setPicked(undefined), setRemoved(true))}>Remove Photo</Button>}
          </div>
          <input ref={file} type="file" accept="image/*" hidden onChange={(e) => (void choose(e.target.files?.[0]), (e.target.value = ""))} />
          <Field>
            <FieldLabel>Name</FieldLabel>
            <FieldInput name="name" value={name} onChange={(e) => setName(e.target.value)} autoComplete="off" maxLength={30} required />
          </Field>
          {!hasPhoto && (
            <fieldset data-slot="colors">
              <legend>Color</legend>
              {profileColors.map(([value, label]) => (
                <label key={value} style={{ "--who": value } as CSSProperties}>
                  <input type="radio" name="color" aria-label={label} checked={color === value} onChange={() => setColor(value)} />
                </label>
              ))}
            </fieldset>
          )}
          {error && <p role="alert">{error}</p>}
        </form>
      </DialogBody>
      <DialogFooter>
        <Button onClick={onClose}>Cancel</Button>
        <Button type="submit" form="edit-profile" variant="primary" loading={saving}>Save Profile</Button>
      </DialogFooter>
    </Dialog>
  );
}

/** Drag to move, pinch, scroll or use the slider to zoom, arrow keys for small steps. */
function Crop({ picked, onChange }: { picked: Picked; onChange: (move: (p: Picked) => Picked) => void }) {
  const fingers = useRef(new Map<number, { x: number; y: number }>());
  const k = scaleOf(picked);
  const zoomTo = (to: (now: number) => number) =>
    onChange((p) => {
      const zoom = Math.min(largest, Math.max(1, to(p.zoom)));
      const by = zoom / p.zoom;
      return { ...p, zoom, x: p.x * by, y: p.y * by };
    });
  const moveBy = (x: number, y: number) => onChange((p) => ({ ...p, x: p.x + x, y: p.y + y }));
  const onPointerMove = (e: PointerEvent) => {
    const all = fingers.current;
    const old = all.get(e.pointerId);
    if (!old) return;
    const now = { x: e.clientX, y: e.clientY };
    const other = [...all].find(([id]) => id !== e.pointerId)?.[1];
    all.set(e.pointerId, now);
    if (other) {
      const apart = (p: typeof now) => Math.max(1, Math.hypot(p.x - other.x, p.y - other.y));
      zoomTo((z) => (z * apart(now)) / apart(old));
    } else moveBy(now.x - old.x, now.y - old.y);
  };
  const lift = (e: PointerEvent) => fingers.current.delete(e.pointerId);
  const onKeyDown = (e: KeyboardEvent) => {
    const step = { ArrowLeft: [-10, 0], ArrowRight: [10, 0], ArrowUp: [0, -10], ArrowDown: [0, 10] }[e.key];
    if (!step) return;
    e.preventDefault();
    moveBy(step[0], step[1]);
  };
  return (
    <>
      <div
        data-slot="crop"
        role="group"
        tabIndex={0}
        aria-label="Position of the photo. Drag it, or use the arrow keys."
        onKeyDown={onKeyDown}
        onPointerDown={(e) => {
          e.currentTarget.setPointerCapture(e.pointerId);
          fingers.current.set(e.pointerId, { x: e.clientX, y: e.clientY });
        }}
        onPointerMove={onPointerMove}
        onPointerUp={lift}
        onPointerCancel={lift}
        onWheel={(e) => zoomTo((z) => z * (e.deltaY < 0 ? 1.08 : 1 / 1.08))}
      >
        <img
          src={picked.image.src}
          alt=""
          draggable={false}
          width={picked.image.naturalWidth}
          height={picked.image.naturalHeight}
          style={{ transform: `translate(-50%, -50%) translate(${picked.x}px, ${picked.y}px) scale(${k})` }}
        />
      </div>
      <label data-slot="zoom">
        Zoom
        <input
        type="range"
        data-slot="slider"
        min="1"
        max={largest}
        step="0.01"
        value={picked.zoom}
        style={{ "--filled": `${((picked.zoom - 1) / (largest - 1)) * 100}%` } as CSSProperties}
        onChange={(e) => zoomTo(() => Number(e.target.value))}
        />
      </label>
    </>
  );
}
