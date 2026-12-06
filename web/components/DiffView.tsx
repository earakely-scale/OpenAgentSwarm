import "server-only";
import { colourPair, tokenStyle } from "@/lib/codeColour";
import { plural } from "@/lib/format";
import { langOfPath, tokenLines, type Token } from "@/lib/highlight";
import { patchFiles, reviewSections } from "@/lib/review";
import type { Hunk, ReviewFile } from "@/lib/reviewTypes";
import type { FileStat } from "@/lib/types";
import { IntentLink } from "./IntentLink";
import { ScrollRegion } from "./ScrollRegion";
import s from "./DiffView.module.css";

type Line = { kind: "add" | "del" | "ctx" | "hunk"; text: string; old?: number; new?: number; tokens?: Token[] };
type DiffFile = { path: string; lines: Line[]; added: number; removed: number; binary: boolean };

/** A hunk's first line as git writes it, a side of one line giving only where it starts. */
const hunkLine = (h: Hunk) => `@@ -${h.o}${h.oc === 1 ? "" : `,${h.oc}`} +${h.n}${h.nc === 1 ? "" : `,${h.nc}`} @@${h.head ? ` ${h.head}` : ""}`;

/** A patch's files as the review reads them, each with its hunks' lines numbered as they were and are. */
function parseDiff(patch: string): DiffFile[] {
  return patchFiles(patch).map(({ path, binary, hunks }) => {
    const f: DiffFile = { path, binary, lines: [], added: 0, removed: 0 };
    for (const h of hunks) {
      f.lines.push({ kind: "hunk", text: hunkLine(h) });
      let o = h.o;
      let n = h.n;
      for (const l of h.lines) {
        const text = l.slice(1);
        if (l[0] === "+") {
          f.lines.push({ kind: "add", text, new: n++ });
          f.added++;
        } else if (l[0] === "-") {
          f.lines.push({ kind: "del", text, old: o++ });
          f.removed++;
        } else if (l[0] === " ") {
          f.lines.push({ kind: "ctx", text, old: o++, new: n++ });
        }
      }
    }
    return f;
  });
}

/**
 * Colours each line of a file's diff in its language: the lines as they are (context and added) and as they were
 * (context and removed) are each tokenized as one text, so a construct spanning lines keeps its colours.
 */
async function colour(f: DiffFile) {
  const lang = langOfPath(f.path);
  if (!lang || f.binary) return;
  const after = f.lines.filter((l) => l.kind === "ctx" || l.kind === "add");
  const before = f.lines.filter((l) => l.kind === "ctx" || l.kind === "del");
  const [a, b] = await Promise.all([
    tokenLines(after.map((l) => l.text).join("\n"), lang),
    tokenLines(before.map((l) => l.text).join("\n"), lang),
  ]);
  after.forEach((l, i) => {
    if (a?.[i]) l.tokens = a[i];
  });
  before.forEach((l, i) => {
    if (l.kind === "del" && b?.[i]) l.tokens = b[i];
  });
}

/** The lines a page with a change review beside it draws itself: a longer change's other files are left to the review,
 * which reads a file's lines as the reader reaches it, so a big change doesn't make the page as heavy as itself. */
const DRAWN = 400;

/** What a file with no lines in the patch is, in the review's words. */
const noLines = (at: ReviewFile) =>
  at.mode ? `Only its mode changed: ${at.mode}.` : at.status === "added" ? "An empty file." : at.status === "deleted" ? "An empty file, deleted." : "No lines changed.";

/** A file the page leaves to the review: where it moved, how many lines the review shows for it, and a link to them. */
function Later({ f, at, href }: { f: DiffFile; at?: ReviewFile; href: string }) {
  const n = at ? at.added + at.removed : f.added + f.removed;
  const to = at?.from === f.path;
  return (
    <p className={s.later}>
      {at?.from && (
        <>
          It moved {to ? "to" : "from"} <span className="mono">{to ? at.path : at.from}</span>
          {at.same && " with every line as it was"}.{" "}
        </>
      )}
      <IntentLink href={at ? `${href}#${at.id}` : href}>
        {n === 0 ? "See it in the change review →" : `Read its ${plural(n, "changed line")} in the change review →`}
      </IntentLink>
    </p>
  );
}

/**
 * A change, file by file, with long files folded. With `review`, the change review beside the page: a file with no lines
 * says what it is, and the change's lines past DRAWN link to the review's section for their file.
 */
export async function DiffView({ patch, truncated, review }: { patch: string; truncated?: boolean; review?: { href: string; files: FileStat[] } }) {
  const files = parseDiff(patch);
  const sections = review ? reviewSections({ patch, truncated, files: review.files }) : undefined;
  let room = review ? DRAWN : Infinity;
  const shown = files.map((f, i) => {
    const open = i < 6 && f.lines.length < 600;
    const drawn = !review || (open && f.lines.length <= room);
    if (drawn) room -= f.lines.length;
    return { f, open, drawn, at: sections?.get(f.path) };
  });
  await Promise.all(shown.filter((x) => x.drawn).map((x) => colour(x.f)));
  if (files.length === 0) return <p className="faint">No textual changes.</p>;
  return (
    <div className={`diff ${s.view}`}>
      {shown.map(({ f, open, drawn, at }, i) => (
        <details key={`${f.path}-${i}`} className="diff-file" open={open}>
          <summary className={s.head}>
            <span className="mono path">{f.path}</span>
            <span className="dstat">
              {f.binary ? (
                "binary"
              ) : (
                <>
                  <span className="add">+{f.added}</span> <span className="del">−{f.removed}</span>
                </>
              )}
            </span>
          </summary>
          {f.binary ? null : review && f.lines.length === 0 && at ? (
            <p className={s.later}>{noLines(at)}</p>
          ) : review && !drawn ? (
            <Later f={f} at={at} href={review.href} />
          ) : (
            <ScrollRegion className="diff-body" label={`The lines of ${f.path}`}>
              <table>
                <thead className="sr-only">
                  <tr>
                    <th scope="col">Line before</th>
                    <th scope="col">Line after</th>
                    <th scope="col">Text</th>
                  </tr>
                </thead>
                <tbody>
                  {f.lines.map((l, j) => (
                    <tr key={j} className={l.kind}>
                      <td className="ln">{l.kind === "hunk" ? "" : (l.old ?? "")}</td>
                      <td className="ln">{l.kind === "hunk" ? "" : (l.new ?? "")}</td>
                      <td className="code">
                        <span className="mark">{l.kind === "add" ? "+" : l.kind === "del" ? "−" : " "}</span>
                        {l.tokens
                          ? l.tokens.map((t, k) => (
                              <span key={k} style={tokenStyle(colourPair(t.color, t.light))}>
                                {t.content}
                              </span>
                            ))
                          : l.text}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </ScrollRegion>
          )}
        </details>
      ))}
      {truncated && <p className="faint" style={{ marginTop: 10 }}>The change is longer than the index shows; the rest is in the repository.</p>}
    </div>
  );
}
