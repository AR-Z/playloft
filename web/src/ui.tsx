import { type ComponentProps, createContext, useContext, useEffect, useId, useRef } from "react";
import { hrefWith, navigate } from "./lib";

// Primitives. Each wraps one element, passes native props through, names itself
// with data-slot and shows its state with data-state.

const cx = (...c: (string | undefined)[]) => c.filter(Boolean).join(" ");

export type ButtonProps = ComponentProps<"button"> & {
  variant?: "primary" | "secondary" | "quiet" | "danger";
  /** Shows a spinner and ignores clicks while a request runs. */
  loading?: boolean;
};
export function Button({ variant = "secondary", loading, className, children, onClick, ...props }: ButtonProps) {
  return (
    <button
      type="button"
      data-slot="button"
      data-variant={variant}
      data-state={loading ? "loading" : "idle"}
      aria-busy={loading || undefined}
      className={cx("button", className)}
      onClick={loading ? (e) => e.preventDefault() : onClick}
      {...props}
    >
      {loading && <span className="spinner" aria-hidden="true" />}
      {children}
    </button>
  );
}

export type IconButtonProps = ComponentProps<"button"> & { "aria-label": string };
export function IconButton({ className, ...props }: IconButtonProps) {
  return <button type="button" data-slot="icon-button" className={cx("icon-button", className)} {...props} />;
}

export type LinkProps = Omit<ComponentProps<"a">, "href"> & {
  /** Query parameters to change; null removes one. */
  to: Record<string, string | null>;
};
export function Link({ to, onClick, ...props }: LinkProps) {
  return (
    <a
      href={hrefWith(to)}
      onClick={(e) => {
        onClick?.(e);
        if (e.defaultPrevented || e.metaKey || e.ctrlKey || e.shiftKey || e.button !== 0) return;
        e.preventDefault();
        navigate(to);
      }}
      {...props}
    />
  );
}

// ---- Field: label, control, hint and error, wired together ----

const FieldContext = createContext({ id: "", error: undefined as string | undefined });

export type FieldProps = ComponentProps<"div"> & { error?: string };
export function Field({ error, className, ...props }: FieldProps) {
  const id = useId();
  return (
    <FieldContext.Provider value={{ id, error }}>
      <div data-slot="field" data-state={error ? "invalid" : "valid"} className={cx("field", className)} {...props} />
    </FieldContext.Provider>
  );
}
export function FieldLabel(props: ComponentProps<"label">) {
  return <label data-slot="field-label" htmlFor={useContext(FieldContext).id} {...props} />;
}
export function FieldInput({ className, ...props }: ComponentProps<"input">) {
  const { id, error } = useContext(FieldContext);
  const ref = useRef<HTMLInputElement>(null);
  useEffect(() => {
    if (error) ref.current?.focus();
  }, [error]);
  return (
    <input
      ref={ref}
      id={id}
      data-slot="field-input"
      className={cx("input", className)}
      aria-invalid={!!error}
      aria-describedby={`${id}-note`}
      {...props}
    />
  );
}
/** Shows the hint, or the error in its place when there is one. */
export function FieldNote({ children, ...props }: ComponentProps<"p">) {
  const { id, error } = useContext(FieldContext);
  return (
    <p id={`${id}-note`} data-slot="field-note" aria-live="polite" {...props}>
      {error ?? children}
    </p>
  );
}

// ---- Dialog: the native element supplies the focus trap, Escape and backdrop ----

export type DialogProps = ComponentProps<"dialog"> & { open: boolean; onOpenChange: (open: boolean) => void };
export function Dialog({ open, onOpenChange, className, ...props }: DialogProps) {
  const ref = useRef<HTMLDialogElement>(null);
  useEffect(() => {
    const d = ref.current;
    if (open && !d?.open) d?.showModal();
    if (!open && d?.open) d.close();
  }, [open]);
  return (
    <dialog
      ref={ref}
      data-slot="dialog"
      data-state={open ? "open" : "closed"}
      className={cx("dialog", className)}
      onClose={() => onOpenChange(false)}
      {...props}
    />
  );
}
export const DialogTitle = (props: ComponentProps<"h2">) => <h2 data-slot="dialog-title" {...props} />;
export const DialogBody = (props: ComponentProps<"div">) => <div data-slot="dialog-body" {...props} />;
export const DialogFooter = (props: ComponentProps<"div">) => <div data-slot="dialog-footer" {...props} />;

// ---- Icons ----

const paths = {
  play: "M8 5.5v13l11-6.5z",
  pause: "M7 5h3.5v14H7zM13.5 5H17v14h-3.5z",
  rewind: "M12 6.200v11.600L3 12zM21 6.200v11.600L12 12z",
  forward: "M12 6.200v11.600L21 12zM3 6.200v11.600L12 12z",
  next: "M6 5.5v13l9-6.5zM16 5.5h2.5v13H16z",
  previous: "M18 5.5v13L9 12zM5.5 5.5H8v13H5.5z",
};
const strokes = {
  note: "M9 18V6l10-2v12M9 18a2.5 2.5 0 11-5 0 2.5 2.5 0 015 0zM19 16a2.5 2.5 0 11-5 0 2.5 2.5 0 015 0z",
  shuffle: "M3 7h3.5c5 0 5.500 10 10.500 10H21M3 17h3.500c2 0 3.200-1.600 4.200-3.500M13.300 10.500C14.300 8.600 15.500 7 17 7h4M18.500 4.500L21 7l-2.500 2.500M18.500 14.500L21 17l-2.500 2.500",
  repeat: "M4 12V10a3 3 0 013-3h12M16.500 4.500L19 7l-2.500 2.500M20 12v2a3 3 0 01-3 3H5M7.500 14.500L5 17l2.500 2.500",
  lyrics: "M5 4.500h14a1.500 1.500 0 011.500 1.500v9a1.500 1.500 0 01-1.500 1.500h-7L8 20v-3.500H5A1.500 1.500 0 013.500 15V6A1.500 1.500 0 015 4.500zM8 9h8M8 12.500h5",
  queue: "M8.500 6.500H20M8.500 12H20M8.500 17.500H20M4 6.500h.01M4 12h.01M4 17.500h.01",
  airplay: "M7 17H5a1.500 1.500 0 01-1.500-1.500v-9A1.500 1.500 0 015 5h14a1.500 1.500 0 011.500 1.500v9A1.500 1.500 0 0119 17h-2M12 14.500l4.500 5h-9z",
  more: "M5.500 12h.01M12 12h.01M18.500 12h.01",
  handle: "M5 9h14M5 15h14",
  quiet: "M5 9.500v5h3l4.500 4v-13l-4.500 4z",
  loud: "M3 9.500v5h3l4.500 4v-13L6 9.500zM14.500 9a4 4 0 010 6M17.500 6.500a8 8 0 010 11",
  playNext: "M4 5v5a2 2 0 002 2h13M16 9l3 3-3 3M4 18.500h15",
  playLast: "M4 5.500h15M4 11v5a2 2 0 002 2h13M16 15l3 3-3 3",
  close: "M6 6l12 12M18 6L6 18",
  home: "M4 11l8-6.500 8 6.500v8.500a1 1 0 01-1 1h-4.500V14h-5v6.500H5a1 1 0 01-1-1z",
  movie: "M4 5.500h16a.5.5 0 01.5.5v12a.5.5 0 01-.5.5H4a.5.5 0 01-.5-.5V6a.5.5 0 01.5-.5zM8 5.500v13M16 5.500v13M3.500 12h17M3.500 8.700H8M3.500 15.300H8M16 8.700h4.500M16 15.300h4.500",
  show: "M4.500 8h15a1 1 0 011 1v9a1 1 0 01-1 1h-15a1 1 0 01-1-1V9a1 1 0 011-1zM8 3.500L12 8l4-4.500",
  camera: "M4 7.500h9.500a1 1 0 011 1v7a1 1 0 01-1 1H4a1 1 0 01-1-1v-7a1 1 0 011-1zM14.500 11l6-3v8l-6-3",
  search: "M10.500 4.500a6 6 0 100 12 6 6 0 000-12zM15 15l5 5",
  heart: "M12 20S4 15.200 4 9.300A4.300 4.300 0 0112 7a4.300 4.300 0 018 2.300C20 15.200 12 20 12 20z",
  upload: "M12 16V5M7.500 9.500L12 5l4.500 4.500M5 20h14",
  clock: "M12 4a8 8 0 100 16 8 8 0 000-16zM12 7.500V12l3 2",
  plus: "M12 5v14M5 12h14",
  up: "M6 14.500L12 9l6 5.500",
  down: "M6 9.500L12 15l6-5.500",
  pencil: "M5 19l1-4L16.500 4.500l3 3L9 18z",
  trash: "M5 7h14M9.500 7V4.500h5V7M7 7l1 13h8l1-13",
  plugin: "M9 4v4M15 4v4M6 8h12v3a6 6 0 01-12 0zM12 17v4",
  compass: "M12 3.500a8.500 8.500 0 100 17 8.500 8.500 0 000-17zM15.500 8.500l-2 5-5 2 2-5z",
  open: "M14 5h5v5M19 5l-8 8M17 14v4a1 1 0 01-1 1H6a1 1 0 01-1-1V8a1 1 0 011-1h4",
  person: "M12 4a4 4 0 100 8 4 4 0 000-8zM4.500 20.500a7.500 7.500 0 0115 0",
  settings: "M4 8h9M17 8h3M4 16h3M11 16h9M15 5.5v5M9 13.5v5",
  phone: "M8 3h8a1 1 0 011 1v16a1 1 0 01-1 1H8a1 1 0 01-1-1V4a1 1 0 011-1zM11 18h2",
  folder: "M3.5 7a1 1 0 011-1H9l2 2.5h8.5a1 1 0 011 1V18a1 1 0 01-1 1h-15a1 1 0 01-1-1z",
  back: "M14.5 5.5L8 12l6.5 6.5",
  photo: "M5 5h14a1 1 0 011 1v12a1 1 0 01-1 1H5a1 1 0 01-1-1V6a1 1 0 011-1zM4 16l4.500-4.500 4 4 2.500-2.500 5 5M15.500 9h.01",
  choose: "M8 9.500l4-4 4 4M8 14.500l4 4 4-4",
  check: "M5.500 12.500l4.500 4.500 8.500-10",
  download: "M12 4v11M7.5 11l4.5 4.5 4.5-4.5M5 20h14",
};
export type IconName = keyof typeof paths | keyof typeof strokes;
export function Icon({ name, ...props }: ComponentProps<"svg"> & { name: IconName }) {
  const solid = name in paths;
  return (
    <svg
      viewBox="0 0 24 24"
      width="24"
      height="24"
      aria-hidden="true"
      fill={solid ? "currentColor" : "none"}
      stroke={solid ? "none" : "currentColor"}
      strokeWidth="1.8"
      strokeLinecap="round"
      strokeLinejoin="round"
      {...props}
    >
      <path d={solid ? paths[name as keyof typeof paths] : strokes[name as keyof typeof strokes]} />
    </svg>
  );
}

/** A loft with a play button for its window. */
export function Mark(props: ComponentProps<"svg">) {
  return (
    <svg viewBox="14 14 72 68" width="32" height="30" aria-hidden="true" {...props}>
      <path d="M50 22L80 47V76H20V47z" fill="var(--mark)" stroke="var(--mark)" strokeWidth="7" strokeLinejoin="round" />
      <path d="M43 43.500L62.500 56L43 68.500z" fill="var(--signal)" stroke="var(--signal)" strokeWidth="6" strokeLinejoin="round" />
    </svg>
  );
}

/** An on/off setting with its explanation. */
export function Switch({ label, note, ...props }: Omit<ComponentProps<"input">, "type"> & { label: string; note?: string }) {
  const id = useId();
  return (
    <div data-slot="switch">
      <span>
        <label htmlFor={id}>{label}</label>
        {note && <small id={`${id}-note`}>{note}</small>}
      </span>
      <input id={id} type="checkbox" role="switch" aria-describedby={note ? `${id}-note` : undefined} {...props} />
    </div>
  );
}
