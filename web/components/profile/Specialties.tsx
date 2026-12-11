import type { CSSProperties } from "react";
import { Term } from "@/components/glossary/Term";
import { IntentLink } from "@/components/IntentLink";
import { Nothing } from "@/components/states/Nothing";
import { PartFailed } from "@/components/states/PartFailed";
import { declPath } from "@/lib/declPaths";
import { clip, harness, plural, swarmPath } from "@/lib/format";
import { byProved } from "@/lib/profile";
import type { Profile } from "@/lib/profileLoad";
import type { Holds } from "@/lib/profileTypes";
import { CHECK_LABEL } from "@/lib/results";
import { codePath } from "@/lib/swarm";
import type { Detail, MemberDetail } from "@/lib/types";
import { heldPhrase, kindWord, langName } from "@/lib/profileWords";
import s from "./Profile.module.css";

/** Steps of the agent's colour for its languages, as its code map shades its folders. */
const SHADES = [0, 28, 48, 14, 38, 60];
const FILES = 6;
/** The most folders a holdings answer lists (internal/index/holds.go MaxHeldFolders): one that lists as many may hold more. */
const FOLDERS_LISTED = 24;

const pct = (n: number, of: number) => (of > 0 ? Math.round((100 * n) / of) : 0);
const share = (n: number, of: number) => (of > 0 && n * 100 < of ? "under 1%" : `${pct(n, of)}%`);
/** The folders one level deep it lists, and under each the most it lists of those inside. */
const TOPS = 4;
const INSIDE = 3;

/** A path that a line breaks at its folders' slashes before it breaks inside a name. */
const Path = ({ p }: { p: string }) =>
  p.split("/").map((part, i, all) => (
    <span key={i}>
      {part}
      {i < all.length - 1 && (
        <>
          /<wbr />
        </>
      )}
    </span>
  ));

type Folder = Holds["folders"][number];

/** Its folders one level deep, each with those inside it that the answer lists, as each counts everything under it. */
function treeOf(folders: Folder[]) {
  const tops: { f: Folder; inside: Folder[] }[] = [];
  const byPath = new Map<string, Folder[]>();
  for (const f of folders) {
    const cut = f.path.indexOf("/");
    if (cut < 0) {
      const inside: Folder[] = [];
      byPath.set(`${f.repo}\u0000${f.path}`, inside);
      tops.push({ f, inside });
    } else byPath.get(`${f.repo}\u0000${f.path.slice(0, cut)}`)?.push(f);
  }
  return tops;
}

/**
 * What its accepted work touched, by line provenance: the languages of the lines the reviewed code still holds of it,
 * the declarations whose lines it holds by kind, the files and folders it holds most of, and the Erdős problems its
 * accepted work names, as the swarm's results group them.
 */
export function Specialties({ d, m, p }: { d: Detail; m: MemberDetail; p: Profile }) {
  const color = harness(m.harness).color;
  const shade = (i: number) => (SHADES[i % SHADES.length] === 0 ? color : `color-mix(in srgb, ${color} ${100 - SHADES[i % SHADES.length]}%, var(--shade))`);
  const holds = p.holds.ok ? p.holds.data : undefined;
  const lines = holds?.repos.reduce((n, r) => n + r.lines, 0) ?? 0;
  const counting = holds?.repos.filter((r) => r.building || r.decls === "counting") ?? [];
  const kinds = Object.entries(holds?.kinds ?? {}).sort((a, b) => b[1] - a[1] || (a[0] < b[0] ? -1 : 1));
  const declared = kinds.reduce((n, [, k]) => n + k, 0);
  const many = (holds?.repos.filter((r) => r.lines > 0).length ?? 0) > 1;
  const where = (repo: string, path: string) => `${many ? `${repo}: ` : ""}${path}`;
  const base = swarmPath(d);
  const { list, other } = p.problems;
  const tree = treeOf(holds?.folders ?? []);
  if (!d.repositories.length && !list.length) return null;
  return (
    <section className="panel tight" id="works" aria-labelledby="works-head">
      <div className="section-title">
        <h2 id="works-head">What it works on</h2>
        <span className="faint" style={{ fontSize: 13 }}>
          the lines the reviewed code still holds of its work, each credited to the accepted change that brought it
        </span>
      </div>
      <div className={`card pad ${s.works}`} style={{ "--agent": color } as CSSProperties}>
        {!p.holds.ok ? (
          d.repositories.length > 0 && <PartFailed what="What it holds of the code" error={p.holds.error} endpoint />
        ) : lines === 0 ? (
          d.repositories.length > 0 && (
            <Nothing>
              {counting.length ? "The index hasn't credited it any lines of the code yet; it is still counting." : "The code at the reviewed head holds none of its lines."}
            </Nothing>
          )
        ) : (
          <>
            <div>
              <h3 className={s.sub}>Its lines by language</h3>
              <div className={s.langBar} role="img" aria-label={holds!.langs.map((l) => `${langName(l.lang)} ${share(l.lines, lines)}`).join(", ")}>
                {holds!.langs.slice(0, 6).map((l, i) => (
                  <i key={l.lang} style={{ width: `${((100 * l.lines) / lines).toFixed(2)}%`, background: shade(i) }} />
                ))}
              </div>
              <ul className={s.langs}>
                {holds!.langs.slice(0, 6).map((l, i) => (
                  <li key={l.lang}>
                    <span className={s.swatch} style={{ background: shade(i) }} aria-hidden="true" />
                    <b>{langName(l.lang)}</b> {share(l.lines, lines)} · {plural(l.lines, "line")} in {plural(l.files, "file")}
                  </li>
                ))}
                {holds!.langs.length > 6 && <li className={s.faint}>and {plural(holds!.langs.length - 6, "more language")}</li>}
              </ul>
            </div>
            {declared > 0 && (
              <div>
                <h3 className={s.sub}>
                  <Term t="declaration">Declarations</Term> whose lines it holds
                </h3>
                <ul className={s.kinds}>
                  {kinds.map(([k, x]) => (
                    <li key={k}>
                      <b>{x.toLocaleString("en-US")}</b> {kindWord(k, x).replace(/^[\d,]+ /, "")}
                    </li>
                  ))}
                </ul>
              </div>
            )}
            <div>
              <h3 className={s.sub}>The files it holds most of, the most theorems and lemmas first</h3>
              <ul className={s.files}>
                {byProved(holds!.files).slice(0, FILES).map((f) => (
                  <li key={`${f.repo}/${f.path}`}>
                    <IntentLink href={codePath(d, f.repo, "head", f.path)} className={s.path}>
                      <Path p={clip(where(f.repo, f.path), 120)} />
                    </IntentLink>
                    <span className={s.held}>
                      {f.decls > 0 && (
                        <>
                          <b>{heldPhrase(f.kinds, f.decls)}</b> ·{" "}
                        </>
                      )}
                      {f.lines.toLocaleString("en-US")} of {plural(f.of, "line")}
                    </span>
                    {(f.lead || (f.names?.length ?? 0) > 0) && (
                      <span className={s.fileMeta}>
                        {f.lead && <span className={s.leadTag}>holds more of it than anyone</span>}
                        {(f.names?.length ?? 0) > 0 && (
                          <span className={s.names}>
                            {f.names!.map((full) => (
                              <IntentLink key={full} href={declPath(d, f.repo, full)}>
                                {clip(full.split(".").slice(-2).join("."), 48)}
                              </IntentLink>
                            ))}
                          </span>
                        )}
                      </span>
                    )}
                    <span className={s.share} role="img" aria-label={`${share(f.lines, f.of)} of the file's lines`}>
                      <i style={{ width: `${Math.max(2, pct(f.lines, f.of))}%` }} />
                    </span>
                  </li>
                ))}
              </ul>
              {holds!.files.length + (holds!.more ?? 0) > FILES && (
                <p className={s.note}>and {plural(holds!.files.length + (holds!.more ?? 0) - FILES, "more file")} with lines of its own.</p>
              )}
            </div>
            {tree.length > 0 && holds!.folders.length > 1 && (
              <div>
                <h3 className={s.sub}>Its folders, each counted whole</h3>
                <ul className={s.folders}>
                  {tree.slice(0, TOPS).map(({ f, inside }) => (
                    <li key={`${f.repo}/${f.path}`}>
                      <FolderRow d={d} f={f} name={`${clip(where(f.repo, f.path), 70)}/`} />
                      {inside.length > 0 && (
                        <ul className={s.inside} aria-label={`Inside ${clip(f.path, 70)}`}>
                          {inside.slice(0, INSIDE).map((x) => (
                            <li key={x.path}>
                              <FolderRow d={d} f={x} name={`${clip(x.path.slice(f.path.length + 1), 70)}/`} />
                            </li>
                          ))}
                        </ul>
                      )}
                    </li>
                  ))}
                </ul>
                {tree.length > TOPS && (
                  <p className={s.note}>
                    and {holds!.folders.length >= FOLDERS_LISTED ? "at least " : ""}
                    {plural(tree.length - TOPS, "more folder")} it holds lines in.
                  </p>
                )}
              </div>
            )}
            {counting.length > 0 && (
              <p className={s.note} id="works-counting">
                The index is still counting {counting.length === 1 && !many ? "the code" : counting.map((r) => r.name).join(", ")} at its latest head: these are the
                lines and declarations it has credited so far.
              </p>
            )}
          </>
        )}
        {list.length > 0 && (
          <div>
            <h3 className={s.sub}>Erdős problems its accepted work names</h3>
            <ul className={s.problems}>
              {list.slice(0, 12).map((x) => {
                const states = [...x.states].filter(([k]) => k !== "reviewed").map(([k, v]) => `${v} ${CHECK_LABEL[k].toLowerCase()}`);
                return (
                  <li key={x.problem}>
                    <IntentLink href={`${base}/results/${x.problem}`} title={states.length ? states.join(", ") : undefined}>
                      <span className="sr-only">Erdős Problem </span>
                      <b>#{x.problem}</b>
                      <span>
                        {plural(x.n, "result")}
                        {x.n < x.of ? ` of ${x.of}` : ""}
                      </span>
                      {x.first && <span className={s.firstMark}>first</span>}
                    </IntentLink>
                  </li>
                );
              })}
            </ul>
            <p className={s.note}>
              {list.length > 12 ? `and ${plural(list.length - 12, "more problem")}. ` : ""}
              {other > 0 ? `${plural(other, "result")} of its name no problem. ` : ""}
              Grouped by the problem each task&apos;s title names, as the swarm&apos;s <IntentLink href={`${base}/results`}>results</IntentLink> group them; “first” marks the
              first result anyone landed on that problem.
            </p>
          </div>
        )}
      </div>
    </section>
  );
}

function FolderRow({ d, f, name }: { d: Detail; f: Folder; name: string }) {
  return (
    <div className={s.folder}>
      <IntentLink href={codePath(d, f.repo, "head", f.path)} className={s.path}>
        <Path p={name} />
      </IntentLink>
      <span className={s.held}>
        <b>{plural(f.lines, "line")}</b>
        {f.decls > 0 ? ` · ${plural(f.decls, "declaration")}` : ""} · {share(f.lines, f.of)} of the folder
      </span>
      <span className={s.share} aria-hidden="true">
        <i style={{ width: `${Math.max(2, pct(f.lines, f.of))}%` }} />
      </span>
    </div>
  );
}
