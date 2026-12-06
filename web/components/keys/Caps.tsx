import { Fragment } from "react";
import type { Listed } from "./resolve";
import s from "./Keys.module.css";

/** How a key shows on its cap, and what a screen reader says for it where the cap's glyph says it badly. */
const NAMES = new Map<string, [string, string?]>([
  ["ArrowLeft", ["←", "Left arrow"]],
  ["ArrowRight", ["→", "Right arrow"]],
  ["ArrowUp", ["↑", "Up arrow"]],
  ["ArrowDown", ["↓", "Down arrow"]],
  ["Enter", ["↵", "Enter"]],
  ["Escape", ["esc", "Escape"]],
  [" ", ["space", "Space"]],
  ["Home", ["home"]],
  ["End", ["end"]],
  ["PageUp", ["pg up", "Page up"]],
  ["PageDown", ["pg dn", "Page down"]],
  ["Meta", ["⌘", "Command"]],
  ["Control", ["ctrl", "Control"]],
  ["Shift", ["⇧", "Shift"]],
  ["?", ["?", "Question mark"]],
  ["/", ["/", "Slash"]],
  ["[", ["[", "Left bracket"]],
  ["]", ["]", "Right bracket"]],
  ["-", ["−", "Minus"]],
  ["+", ["+", "Plus"]],
]);

function Cap({ k }: { k: string }) {
  const [shown, said] = NAMES.get(k) ?? [k.length === 1 ? k : k.toLowerCase()];
  return (
    <kbd className={s.cap}>
      {said ? (
        <>
          <span aria-hidden="true">{shown}</span>
          <span className="sr-only">{said}</span>
        </>
      ) : (
        shown
      )}
    </kbd>
  );
}

/** One way of pressing it: a key, keys held together ("Meta+K"), or keys in turn ("g t"); " " alone is the space bar. */
function Chord({ keys }: { keys: string }) {
  const steps = keys === " " ? [keys] : keys.split(" ").filter(Boolean);
  const turn = (step: string) => (step.length > 1 && step.includes("+") ? step.split("+") : [step]);
  return (
    <span className={s.chord}>
      {steps.map((step, i) => (
        <Fragment key={i}>
          {i > 0 && <span className={s.then}>then</span>}
          {turn(step).map((k, j) => (
            <Cap key={j} k={k} />
          ))}
        </Fragment>
      ))}
    </span>
  );
}

/** A shortcut's keys as caps: each way of pressing it, "or" between two, a set of more (the arrows) side by side. */
export function Caps({ keys }: { keys: string[] }) {
  return (
    <span className={s.caps}>
      {keys.map((k, i) => (
        <Fragment key={k}>
          {i > 0 && keys.length === 2 && <span className={s.or}>or</span>}
          <Chord keys={k} />
        </Fragment>
      ))}
    </span>
  );
}

export type Sections = { kind: "site" | "go" | "page" | "part"; title: string; note?: string; list: Listed[] }[];

/** The shortcuts by where they work: the site's, the pages they go to, this page's, then those of a part of it. */
export function sectionsOf(list: Listed[], goNote?: string): Sections {
  const page = list.filter((x) => x.group === "page" && !x.where);
  const wheres = [...new Set(list.filter((x) => x.group === "page" && x.where).map((x) => x.where!))];
  const all: Sections = [
    // The key to this help first.
    { kind: "site", title: "Anywhere", list: list.filter((x) => x.group === "site").sort((a, b) => Number(b.keys.includes("?")) - Number(a.keys.includes("?"))) },
    { kind: "go", title: "Go to", note: goNote, list: list.filter((x) => x.group === "go") },
    { kind: "page", title: "On this page", list: page },
    ...wheres.map((w) => ({ kind: "part" as const, title: w, list: list.filter((x) => x.where === w) })),
  ];
  return all.filter((g) => g.list.length > 0);
}

/** One section's shortcuts, as a list of what each does beside its keys. `lit` names those just pressed. */
export function ShortcutList({ list, lit }: { list: Listed[]; lit?: Set<string> }) {
  return (
    <dl className={s.list}>
      {list.map((x) => (
        <div key={x.id} className={s.row} data-lit={lit?.has(x.id) || undefined}>
          <dt>
            <Caps keys={x.keys} />
          </dt>
          <dd>
            <bdi>{x.does}</bdi>
          </dd>
        </div>
      ))}
    </dl>
  );
}
