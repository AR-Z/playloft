import { type CSSProperties, type KeyboardEvent, useId, useRef, useState } from "react";
import { Icon } from "./ui";

/** Where a menu goes: beside its button, on the side with more room, within the window. */
export function placeMenu(button: DOMRect): CSSProperties {
  const gap = 8;
  const below = innerHeight - button.bottom - gap * 2;
  const above = button.top - gap * 2;
  const up = below < 280 && above > below;
  const right = button.left + button.width / 2 > innerWidth / 2;
  return {
    ...(up ? { bottom: innerHeight - button.top + gap, top: "auto" } : { top: button.bottom + gap, bottom: "auto" }),
    ...(right ? { right: Math.max(gap, innerWidth - button.right), left: "auto" } : { left: Math.max(gap, button.left), right: "auto" }),
    maxHeight: Math.min(420, up ? above : below),
    transformOrigin: `${right ? "right" : "left"} ${up ? "bottom" : "top"}`,
  };
}

export type Choice = { value: string; label: string; note?: string };
export type DropdownProps = {
  label: string;
  /** Keeps the label for screen readers only, where the choice speaks for itself. */
  quiet?: boolean;
  value: string;
  choices: Choice[];
  disabled?: boolean;
  onChange: (value: string) => void;
};

/** A choice from a list, in a menu that looks the same on every device. */
export function Dropdown({ label, quiet, value, choices, disabled, onChange }: DropdownProps) {
  const id = useId();
  const button = useRef<HTMLButtonElement>(null);
  const list = useRef<HTMLDivElement>(null);
  const [open, setOpen] = useState(false);
  const [at, setAt] = useState<CSSProperties>();
  const typed = useRef({ text: "", when: 0 });
  const now = choices.find((c) => c.value === value) ?? choices[0];

  const options = () => [...(list.current?.querySelectorAll<HTMLElement>('[role="option"]') ?? [])];
  const pick = (v: string) => {
    list.current?.hidePopover();
    button.current?.focus();
    if (v !== value) onChange(v);
  };
  const onKeyDown = (e: KeyboardEvent) => {
    const all = options();
    const i = all.indexOf(document.activeElement as HTMLElement);
    const to = { ArrowDown: Math.min(i + 1, all.length - 1), ArrowUp: Math.max(i - 1, 0), Home: 0, End: all.length - 1 }[e.key];
    if (to !== undefined) {
      e.preventDefault();
      all[to]?.focus();
    } else if (e.key === "Enter" || e.key === " ") {
      e.preventDefault();
      if (choices[i]) pick(choices[i].value);
    } else if (e.key === "Tab") {
      list.current?.hidePopover();
    } else if (e.key.length === 1 && !e.ctrlKey && !e.metaKey && !e.altKey) {
      // Typing jumps to a name, as in the system's own lists.
      const t = typed.current;
      t.text = (e.timeStamp - t.when < 700 ? t.text : "") + e.key.toLowerCase();
      t.when = e.timeStamp;
      all[choices.findIndex((c) => c.label.toLowerCase().startsWith(t.text))]?.focus();
    }
  };
  return (
    <>
      <button
        ref={button}
        type="button"
        data-slot="dropdown"
        disabled={disabled}
        popoverTarget={id}
        aria-haspopup="listbox"
        aria-expanded={open}
        aria-label={`${label}: ${now?.label}`}
        onKeyDown={(e) => {
          if (e.key !== "ArrowDown" && e.key !== "ArrowUp") return;
          e.preventDefault();
          button.current?.click();
        }}
      >
        {!quiet && <small>{label}</small>}
        <span>{now?.label}</span>
        <Icon name="choose" />
      </button>
      <div
        ref={list}
        id={id}
        popover="auto"
        role="listbox"
        aria-label={label}
        data-slot="menu"
        data-kind="choices"
        style={at}
        onKeyDown={onKeyDown}
        onBeforeToggle={(e) => {
          if (e.newState === "open" && button.current) setAt(placeMenu(button.current.getBoundingClientRect()));
        }}
        onToggle={(e) => {
          setOpen(e.newState === "open");
          if (e.newState !== "open") {
            // Closing with the button would otherwise leave the focus nowhere.
            if (document.activeElement === document.body) button.current?.focus({ preventScroll: true });
            return;
          }
          const chosen = options().find((o) => o.ariaSelected === "true") ?? options()[0];
          chosen?.focus({ preventScroll: true });
          // Only the menu may scroll, never the page behind it.
          if (chosen && list.current) list.current.scrollTop = chosen.offsetTop - list.current.clientHeight / 2 + chosen.offsetHeight / 2;
        }}
      >
        {choices.map((c) => (
          <div key={c.value} role="option" tabIndex={-1} aria-selected={c.value === now?.value} onClick={() => pick(c.value)}>
            <Icon name="check" />
            <span>{c.label}{c.note && <small>{c.note}</small>}</span>
          </div>
        ))}
      </div>
    </>
  );
}
