"use client";

import { memo, startTransition, useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { tokenStyle } from "@/lib/codeColour";
import type { Ranges } from "@/lib/inline";
import type { FileLines, ReviewFile } from "@/lib/reviewTypes";
import { IntentLink } from "../IntentLink";
import { gaps, lineKey, rowKey, rowsOf, type Line, type Opened, type Row } from "./rows";
import s from "./Review.module.css";

/** Lines a file shows before it asks; a longer one shows this many and a button for the rest. */
export const CAP = 300;
/** A file this long or shorter shows whole. */
const WHOLE = 400;
/** Unchanged lines one press of an arrow shows. */
const STEP = 20;
/** Rows a file redraws a frame when its layout changes, the rest kept as room until their turn. */
const REDRAW = 50;
/** The height a line takes, for the room a file not yet drawn keeps. */
export const LINE_PX = 20;

/** Where focus goes once the lines an expander asked for are drawn, if the expander went with its gap. */
type Refocus = { g: number; how: "up" | "down" | "all"; first: { o: number; n: number } } | { more: number };

const STATUS: Record<ReviewFile["status"], { letter: string; word: string }> = {
  added: { letter: "A", word: "added" },
  deleted: { letter: "D", word: "deleted" },
  modified: { letter: "M", word: "modified" },
  renamed: { letter: "R", word: "moved" },
};

/** What happened to a file, in a word, for a screen reader: the marks beside it are drawn for the eye alone. */
export const statusWord = (f: ReviewFile) => (f.missing ? "not in the patch" : STATUS[f.status].word);

export function StatusMark({ f }: { f: ReviewFile }) {
  if (f.missing) return <span className={`${s.st} ${s.stMissing}`} title="Not in the patch the index sent" aria-hidden="true">·</span>;
  const x = STATUS[f.status];
  return (
    <span className={`${s.st} ${s[`st_${f.status}`]}`} title={x.word} aria-hidden="true">
      {x.letter}
    </span>
  );
}

/** Five blocks in the share of a file's lines added and removed, as code hosts draw it. */
export function Blocks({ added, removed }: { added: number; removed: number }) {
  const all = added + removed;
  const plus = all ? Math.round((added / all) * 5) : 0;
  const minus = all ? Math.min(5 - plus, Math.max(removed ? 1 : 0, Math.round((removed / all) * 5))) : 0;
  return (
    <span className={s.blocks} aria-hidden="true">
      {Array.from({ length: 5 }, (_, i) => (
        <i key={i} className={i < plus ? s.bAdd : i < plus + minus ? s.bDel : undefined} />
      ))}
    </span>
  );
}

/** A line's text in its colours, with the words that changed against its pair marked. */
function paint(text: string, tok: number[] | 0 | undefined, palette: string[], hl: Ranges | undefined, mark: string): ReactNode {
  if (!text) return null;
  if (!tok && !hl) return text;
  const runs = tok ? tok.slice() : [];
  const covered = runs.reduce((n, v, i) => (i % 2 ? n : n + v), 0);
  if (covered < text.length) runs.push(text.length - covered, -1);
  const out: ReactNode[] = [];
  let pos = 0;
  let h = 0;
  for (let i = 0; i < runs.length && pos < text.length; i += 2) {
    const end = Math.min(text.length, pos + runs[i]);
    const c = runs[i + 1];
    const style = c >= 0 ? tokenStyle(palette[c]) : undefined;
    while (pos < end) {
      while (hl && h < hl.length && hl[h][1] <= pos) h++;
      const on = !!hl && h < hl.length && hl[h][0] <= pos;
      const cut = !hl || h >= hl.length ? end : on ? Math.min(end, hl[h][1]) : Math.min(end, hl[h][0]);
      const piece = text.slice(pos, cut);
      out.push(
        style || on ? (
          <span key={pos} style={style} className={on ? mark : undefined}>
            {piece}
          </span>
        ) : (
          piece
        ),
      );
      pos = cut;
    }
  }
  return out;
}

type Props = {
  f: ReviewFile;
  palette: string[];
  split: boolean;
  wrap: boolean;
  /** Its lines run past the column and scroll sideways, so the box that scrolls takes focus. */
  scrolls: boolean;
  viewed: boolean;
  /** The reader's own fold: undefined follows `viewed`, which folds the file. */
  folded?: boolean;
  /** Drawn at once, as the server renders the first files. */
  eager: boolean;
  /** The change's lines for this file are still being read. */
  waiting: boolean;
  failed?: string;
  /** Whether unchanged lines can be read from the change's base. */
  expandable: boolean;
  /** The file at the change's head on the code pages. */
  browse?: string;
  onViewed: (f: ReviewFile, on: boolean) => void;
  onFold: (f: ReviewFile, folded: boolean) => void;
  onNeed: () => void;
  readLines: (f: ReviewFile, side: "old" | "new") => Promise<FileLines | string>;
};

/** One file of a change: its header, and its lines once it nears the screen. */
export const FileDiff = memo(function FileDiff({ f, palette, split, wrap, scrolls, viewed, folded, eager, waiting, failed, expandable, browse, onViewed, onFold, onNeed, readLines }: Props) {
  const ref = useRef<HTMLElement>(null);
  const tbody = useRef<HTMLTableSectionElement>(null);
  const refocus = useRef<Refocus>(undefined);
  const [near, setNear] = useState(eager);
  const [cap, setCap] = useState(f.size > WHOLE ? CAP : Infinity);
  const [opened, setOpened] = useState<Opened>(() => new Map());
  const [text, setText] = useState<(FileLines & { side: "old" | "new" }) | { error: string } | "loading">();
  const open = folded === undefined ? !viewed : !folded;

  useEffect(() => {
    if (near || !ref.current) return;
    const io = new IntersectionObserver((es) => {
      if (es.some((e) => e.isIntersecting)) {
        setNear(true);
        io.disconnect();
      }
    }, { rootMargin: "1200px 0px" });
    io.observe(ref.current);
    return () => io.disconnect();
  }, [near]);

  useEffect(() => {
    if (near && open && f.later && !f.hunks) onNeed();
  }, [near, open, f.later, f.hunks, onNeed]);

  const lines = text && typeof text === "object" && "lines" in text ? text : undefined;
  const built = useMemo(
    () => (near && open && f.hunks?.length ? rowsOf({ hunks: f.hunks, split, cap, opened, file: lines, expandable: expandable && f.status !== "added" && f.status !== "deleted" && !f.cut }) : undefined),
    [near, open, f.hunks, f.status, f.cut, split, cap, opened, lines, expandable],
  );

  // A new layout redraws a long file a few rows a frame, so no one frame lays out a whole table anew.
  const shape = `${split}${wrap}`;
  const [drawnAs, setDrawnAs] = useState(shape);
  const [upto, setUpto] = useState(Infinity);
  if (drawnAs !== shape) {
    setDrawnAs(shape);
    if (built && built.rows.length > REDRAW) setUpto(REDRAW);
  }
  useEffect(() => {
    if (upto === Infinity) return;
    const r = requestAnimationFrame(() => setUpto((u) => (built && u + REDRAW < built.rows.length ? u + REDRAW : Infinity)));
    return () => cancelAnimationFrame(r);
  }, [upto, built]);

  // An expander that goes as its lines open hands focus to the first line it opened, or to what's left of its gap.
  useEffect(() => {
    const want = refocus.current;
    const body = tbody.current;
    if (!want || !built || !body) return;
    const row = (i: number) => (i >= 0 && i < Math.min(upto, built.rows.length) ? body.rows[i] : undefined);
    const keyed = (key: string) => row(built.rows.findIndex((r) => rowKey(r) === key));
    const active = document.activeElement;
    const lost = !active || active === document.body;
    const take = (el?: HTMLElement | null) => {
      if (!el) return;
      if (el instanceof HTMLTableRowElement) el.tabIndex = -1;
      el.focus({ preventScroll: true });
    };
    if ("more" in want) {
      if (built.rows[want.more]?.t === "more") return;
      refocus.current = undefined;
      if (lost || keyed("more")?.contains(active)) take(row(want.more));
      return;
    }
    const gap = keyed(`g${want.g}`);
    if (!lost) {
      if (!gap?.contains(active)) refocus.current = undefined;
      return;
    }
    refocus.current = undefined;
    take(
      gap?.querySelector<HTMLElement>(`button[data-how="${want.how}"]`) ??
        gap?.querySelector<HTMLElement>('button[data-how="all"]') ??
        keyed(lineKey(split, want.first.o, want.first.n)) ??
        keyed("more")?.querySelector<HTMLElement>("button") ??
        ref.current?.querySelector<HTMLElement>("h3"),
    );
  });

  const showAll = () => {
    if (built) refocus.current = { more: built.rows.length - 1 };
    const total = built?.lines ?? 0;
    const grow = (n: number) => {
      startTransition(() => setCap(n));
      if (n < total) requestAnimationFrame(() => grow(n + 600));
    };
    grow(cap + 600);
  };

  const expand = async (g: number, how: "up" | "down" | "all") => {
    let file = lines;
    if (!file) {
      setText("loading");
      let got = await readLines(f, "old");
      let side: "old" | "new" = "old";
      if (typeof got === "string") {
        got = await readLines(f, "new");
        side = "new";
      }
      if (typeof got === "string") {
        setText({ error: got });
        return;
      }
      file = { ...got, side };
      setText(file);
    }
    const at = gaps(f.hunks ?? [], file.lines.length, file.side)[g];
    const count = at?.count ?? 0;
    const was = opened.get(g)?.top ?? 0;
    if (at) refocus.current = { g, how, first: { o: at.o + was, n: at.n + was } };
    setOpened((prev) => {
      const m = new Map(prev);
      const cur = m.get(g) ?? { top: 0, bottom: 0 };
      if (how === "all") m.set(g, { top: count, bottom: 0 });
      else if (how === "down") m.set(g, { ...cur, top: cur.top + STEP });
      else m.set(g, { ...cur, bottom: cur.bottom + STEP });
      return m;
    });
  };

  const cut = f.path.lastIndexOf("/");
  const dir = cut >= 0 ? f.path.slice(0, cut + 1) : "";
  const name = f.path.slice(cut + 1);
  // A file added has no lines before and one deleted none after: unified, it keeps one column of numbers.
  const oldCol = split || f.status !== "added";
  const newCol = split || f.status !== "deleted";
  const cols = split ? 4 : 1 + (oldCol ? 1 : 0) + (newCol ? 1 : 0);
  const reading = text === "loading";
  const said = text && typeof text === "object" && "error" in text ? text.error : undefined;
  const filePalette = lines?.palette ?? [];

  const cell = (l: Line | undefined, side: "a" | "b") => {
    if (!l) return [<td key={`${side}n`} className={`${s.ln} ${s.none}`} />, <td key={`${side}c`} className={`${s.code} ${s.none}`} />];
    const tone = l.k === "+" ? s.add : l.k === "-" ? s.del : undefined;
    const num = side === "a" ? l.o : l.n;
    return [
      <td key={`${side}n`} className={`${s.ln} ${tone ?? ""}`}>
        {num}
      </td>,
      <td key={`${side}c`} className={`${s.code} ${tone ?? ""}`}>
        <span className={s.mk}>{l.k === "+" ? "+" : l.k === "-" ? "−" : " "}</span>
        {paint(l.text, l.tok, l.blob ? filePalette : palette, l.hl, l.k === "+" ? s.hlAdd : s.hlDel)}
        {l.eof && <span className={s.eof}>no newline at end</span>}
      </td>,
    ];
  };

  const row = (r: Row) => {
    const key = rowKey(r);
    switch (r.t) {
      case "hunk":
        return (
          <tr key={key} className={s.hunkRow} data-hunk="">
            <td colSpan={cols}>
              <span className={s.hunkAt}>
                @@ −{r.h.o},{r.h.oc} +{r.h.n},{r.h.nc} @@
              </span>
              {r.h.head && <span className={s.hunkHead}>{r.h.head}</span>}
            </td>
          </tr>
        );
      case "line": {
        const l = r.l;
        const tone = l.k === "+" ? s.add : l.k === "-" ? s.del : undefined;
        return (
          <tr key={key} className={tone}>
            {oldCol && <td className={s.ln}>{l.o}</td>}
            {newCol && <td className={s.ln}>{l.n}</td>}
            <td className={s.code}>
              <span className={s.mk}>{l.k === "+" ? "+" : l.k === "-" ? "−" : " "}</span>
              {paint(l.text, l.tok, l.blob ? filePalette : palette, l.hl, l.k === "+" ? s.hlAdd : s.hlDel)}
              {l.eof && <span className={s.eof}>no newline at end</span>}
            </td>
          </tr>
        );
      }
      case "pair":
        return <tr key={key}>{[...cell(r.a, "a"), ...cell(r.b, "b")]}</tr>;
      case "gap": {
        const n = r.count;
        const few = n !== undefined && n <= STEP;
        return (
          <tr key={key} className={s.gapRow}>
            <td colSpan={cols}>
              <div className={s.gapBar}>
                {!few && r.down && (
                  <button type="button" data-how="down" onClick={() => !reading && expand(r.g, "down")} aria-disabled={reading || undefined} aria-label={`Show ${STEP} more unchanged lines below the hunk before`}>
                    ↓ {STEP}
                  </button>
                )}
                <button type="button" data-how="all" onClick={() => !reading && expand(r.g, "all")} aria-disabled={reading || undefined}>
                  {n === undefined ? "Show the rest of the file" : `Show ${n.toLocaleString("en-US")} unchanged ${n === 1 ? "line" : "lines"}`}
                </button>
                {!few && r.up && (
                  <button type="button" data-how="up" onClick={() => !reading && expand(r.g, "up")} aria-disabled={reading || undefined} aria-label={`Show ${STEP} more unchanged lines above the hunk after`}>
                    ↑ {STEP}
                  </button>
                )}
                {reading && <span className={s.gapNote}>reading the file…</span>}
                {said && <span className={s.gapNote}>{said}</span>}
              </div>
            </td>
          </tr>
        );
      }
      case "more":
        return (
          <tr key={key} className={s.moreRow}>
            <td colSpan={cols}>
              <button type="button" onClick={showAll}>
                Show the other {r.hidden.toLocaleString("en-US")} {r.hidden === 1 ? "line" : "lines"}
              </button>
            </td>
          </tr>
        );
    }
  };

  let content: ReactNode;
  if (!open) content = null;
  else if (f.missing)
    content = (
      <p className={s.note}>
        Its lines aren&apos;t in the patch the index sent: the change is longer than the index reads of one.
        {browse && (
          <>
            {" "}
            <IntentLink href={browse}>Read the file at this change →</IntentLink>
          </>
        )}
      </p>
    );
  else if (f.binary) content = <p className={s.note}>A binary file, {f.status === "renamed" ? "moved" : STATUS[f.status].word}: its bytes aren&apos;t shown as text.</p>;
  else if (f.same) content = <p className={s.note}>Moved from <span className="mono">{f.from}</span> with every line as it was.</p>;
  else if (f.later && !f.hunks) content = <p className={s.note}>{failed ? `Its lines couldn't be read: ${failed}.` : waiting || near ? "Reading its lines…" : "Its lines are read when you reach it."}</p>;
  else if (!f.hunks?.length)
    content = <p className={s.note}>{f.mode ? `Only its mode changed: ${f.mode}.` : f.status === "added" ? "An empty file." : f.status === "deleted" ? "An empty file, deleted." : "No lines changed."}</p>;
  else if (!near || !built) content = <div className={s.stub} data-stub="" style={{ height: Math.min(f.size, cap) * LINE_PX + 30 }} />;
  else
    content = (
      <>
        {f.mode && <p className={s.modeNote}>Its mode changed too: {f.mode}.</p>}
        <div className={s.scroll} {...(scrolls ? { tabIndex: 0, role: "region", "aria-label": `The lines of ${f.path}` } : {})}>
          <table className={s.table}>
            <caption className="sr-only">{`The lines of ${f.path}`}</caption>
            <colgroup>
              {split ? (
                <>
                  <col className={s.lnCol} />
                  <col />
                  <col className={s.lnCol} />
                  <col />
                </>
              ) : (
                <>
                  {oldCol && <col className={s.lnCol} />}
                  {newCol && <col className={s.lnCol} />}
                  <col />
                </>
              )}
            </colgroup>
            <thead className="sr-only">
              <tr>
                {split ? (
                  <>
                    <th scope="col">Line before</th>
                    <th scope="col">Before</th>
                    <th scope="col">Line after</th>
                    <th scope="col">After</th>
                  </>
                ) : (
                  <>
                    {oldCol && <th scope="col">Line before</th>}
                    {newCol && <th scope="col">Line after</th>}
                    <th scope="col">Line</th>
                  </>
                )}
              </tr>
            </thead>
            <tbody ref={tbody}>
              {(upto < built.rows.length ? built.rows.slice(0, upto) : built.rows).map(row)}
              {upto < built.rows.length && (
                <tr aria-hidden="true">
                  <td colSpan={cols} style={{ height: (built.rows.length - upto) * LINE_PX }} />
                </tr>
              )}
            </tbody>
          </table>
        </div>
        {f.cut && <p className={s.note}>The patch ends here: the index reads at most 400 KB of a change.</p>}
      </>
    );

  const word = statusWord(f);
  return (
    <section
      ref={ref}
      id={f.id}
      className={`${s.file}${split ? ` ${s.split}` : ""}${wrap ? ` ${s.wrap}` : ""}${viewed ? ` ${s.isViewed}` : ""}`}
      data-file=""
      aria-labelledby={`${f.id}-t`}
    >
      <header className={s.fileHead}>
        <button type="button" className={s.fold} aria-expanded={open} aria-controls={`${f.id}-b`} onClick={() => onFold(f, open)} aria-label={open ? `Fold ${f.path}` : `Unfold ${f.path}`}>
          <span aria-hidden="true">{open ? "▾" : "▸"}</span>
        </button>
        <StatusMark f={f} />
        <h3 id={`${f.id}-t`} className={s.path} tabIndex={-1}>
          <span className="sr-only">{word}: </span>
          {f.from && f.from !== f.path && (
            <>
              <span className={s.fromPath}>{f.from}</span>
              <span className={s.arrow} aria-hidden="true">
                {" "}→{" "}
              </span>
              <span className="sr-only"> moved to </span>
            </>
          )}
          <span className={s.dir}>{dir}</span>
          <span className={s.name}>{name}</span>
        </h3>
        <span className={s.counts}>
          {f.binary ? (
            <span className={s.faint}>binary</span>
          ) : (
            <>
              <span className="add">+{f.added.toLocaleString("en-US")}</span> <span className="del">−{f.removed.toLocaleString("en-US")}</span>
              <Blocks added={f.added} removed={f.removed} />
            </>
          )}
        </span>
        <label className={s.viewed}>
          <input type="checkbox" checked={viewed} onChange={(e) => onViewed(f, e.target.checked)} />
          <span>Viewed</span>
        </label>
        {browse && f.status !== "deleted" && (
          <IntentLink href={browse} className={s.browse} aria-label={`The file ${f.path} at this change`}>
            File
          </IntentLink>
        )}
      </header>
      <div id={`${f.id}-b`} className={s.fileBody} hidden={!open}>
        {content}
      </div>
    </section>
  );
});
