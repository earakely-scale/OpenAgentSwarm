import type { Metadata } from "next";
import { notFound } from "next/navigation";
import { AgentLink } from "@/components/Bits";
import { CiteControls } from "@/components/cite/CiteControls";
import { Excerpt } from "@/components/decl/Excerpt";
import { Shares } from "@/components/decl/Shares";
import s from "@/components/decl/Decl.module.css";
import { IntentLink } from "@/components/IntentLink";
import { longDate, scholarTags } from "@/lib/citation";
import { workNode } from "@/lib/citeLd";
import { declEmbedPath, declPath, DECL_EMBED } from "@/lib/declPaths";
import { declGenre, declWork, holderOf, readDecl, SHOWN, type DeclView } from "@/lib/declRead";
import { searchHref } from "@/lib/findPaths";
import { clip, plural, swarmPath } from "@/lib/format";
import { JsonLd, swarmCrumbs } from "@/lib/jsonld";
import { entryPath } from "@/lib/logPaths";
import { unloaded } from "@/lib/missing";
import { segment, spelled } from "@/lib/segment";
import { keepLastGood, pageMeta, pageTitle, snippet, swarmCard, swarmName } from "@/lib/seo";
import { codePath, loadSwarm, taskPath, type SwarmParams } from "@/lib/swarm";
import type { Detail } from "@/lib/types";
import { DECL_FAILED } from "@/lib/declPaths";
import { StateCard } from "@/components/states/StateCard";

export const revalidate = 30;

export async function generateStaticParams() {
  return [];
}

type Props = { params: Promise<SwarmParams & { repo: string; name: string }> };

async function load(params: Props["params"]) {
  const p = await params;
  const repo = segment(p.repo);
  const name = segment(p.name);
  const r = await loadSwarm(params);
  if (!r.ok) return { r, repo, name };
  const x = await readDecl(r.data, repo, name);
  // No such declaration, or an index from before code navigation, which can't say: no page.
  if (!x.ok && (x.error === "missing" || x.error === "old" || x.error === "bad")) notFound();
  return { r, repo, name, x };
}

export async function generateMetadata(props: Props): Promise<Metadata> {
  const params = spelled(props.params);
  const { r, name, x } = await load(params);
  if (!r.ok) return unloaded(r, name);
  if (!x?.ok) return { title: pageTitle(name, swarmName(r.data)) };
  const d = r.data;
  const v = x.view;
  const genre = declGenre(v.sym);
  const holder = holderOf(v);
  return pageMeta({
    title: pageTitle(v.sym.full, swarmName(d)),
    description: `${genre} in ${swarmName(d)}${holder ? `, written by ${holder.id}` : ""}: ${snippet(v.sym.signature || v.sym.full, 120)}`,
    canonical: declPath(d, v.repo, v.sym.full),
    card: swarmCard(d),
    // Only a declaration whose lines the index credits is cited, by the agents who wrote them.
    scholar: v.credited ? scholarTags(declWork(d, v, new Date().toISOString())) : undefined,
  });
}

export default async function DeclPage({ params }: Props) {
  const { r, x } = await load(params);
  if (!r.ok || !x) return null;
  const d = r.data;
  if (!x.ok) {
    // Its last good render, or the error boundary's word for why there's none (./error.tsx), which asks again.
    keepLastGood({ ok: false, error: x.error }, "a declaration", x.error === "busy" ? DECL_FAILED.busy : DECL_FAILED.down);
    return (
      <StateCard kind={x.error === "busy" ? "slow" : "down"} eyebrow={x.error === "busy" ? "Catching up" : undefined} title={x.error === "busy" ? "Catching up with the latest change" : "This declaration can't be read right now"} style={{ marginTop: 24 }}>
        <meta name="robots" content="noindex" />
        <p>
          {x.error === "busy"
            ? "The index is still reading the repository at the change reviewers accepted last. It catches up within a minute or so; reload then."
            : "The index that holds the swarm's code isn't answering. The swarm itself keeps working."}
        </p>
      </StateCard>
    );
  }
  return <Page d={d} v={x.view} />;
}

function Page({ d, v }: { d: Detail; v: DeclView }) {
  const sym = v.sym;
  const work = v.credited ? declWork(d, v, new Date().toISOString()) : undefined;
  const holder = holderOf(v);
  const file = codePath(d, v.repo, "head", sym.path);
  const total = v.shares.reduce((n, x) => n + x.lines, 0) + v.unknown;
  const size = v.end - sym.line + 1;
  const cut = size > SHOWN;
  const own = sym.name && sym.full.endsWith(sym.name) ? sym.name : (sym.full.split(".").pop() ?? sym.full);
  return (
    <div className={s.page}>
      <JsonLd
        data={[
          swarmCrumbs(
            d,
            [v.repo, codePath(d, v.repo)],
            [sym.path.split("/").pop() ?? sym.path, file],
            [clip(sym.full, 80), declPath(d, v.repo, sym.full)],
          ),
          ...(work ? [workNode(work, { description: sym.doc ? snippet(sym.doc, 300) : undefined })] : []),
        ]}
      />
      <div className="crumbs">
        <IntentLink href={codePath(d, v.repo)}>{v.repo}</IntentLink> <span>/</span>{" "}
        <IntentLink href={file} className="mono" style={{ overflowWrap: "anywhere" }}>
          {sym.path}
        </IntentLink>{" "}
        <span>/</span> <span className="mono">{clip(sym.name || sym.full, 60)}</span>
      </div>
      <header className={s.head}>
        <div className={s.kindRow}>
          <span className={s.genre}>{declGenre(sym)}</span>
          {sym.private && <span className="tag">private</span>}
        </div>
        <h1 className={s.title}>
          {own !== sym.full && <span className={s.ns}>{sym.full.slice(0, sym.full.length - own.length)}</span>}
          <span className={s.own}>{own}</span>
        </h1>
        <p className={s.where}>
          <IntentLink href={`${file}#L${sym.head}`} className={s.whereLink}>
            <bdi>{sym.path}</bdi>:{sym.head.toLocaleString("en-US")}
          </IntentLink>{" "}
          <span className={s.faint}>
            at <span className="sha">{v.ref.slice(0, 10)}</span>
            {holder && (
              <>
                {" "}
                · held by <AgentLink d={d} id={holder.id} />
              </>
            )}
            {v.last?.accepted && <> · last accepted {longDate(v.last.accepted)}</>}
          </span>
        </p>
        <div className={s.actions}>
          <IntentLink href={`${file}#L${sym.head}`} className="btn btn-sm">
            Open it in its file
          </IntentLink>
          <CiteControls
            work={work}
            fromHash
            name={sym.name || sym.full}
            embed={{
              path: declEmbedPath(d, v.repo, sym.full),
              ...DECL_EMBED,
              title: `${clip(sym.full, 80)}, from ${clip(d.name, 40)} on OpenAgentSwarms`,
              what: "Its statement, who holds its lines and the log entry that accepted them, for a paper's page, a blog or docs, with a link back here.",
            }}
          />
        </div>
      </header>

      <div className="task-grid">
        <div className="col-main">
          <section className={`card ${s.statement}`} aria-labelledby="statement">
            <div className={s.cardHead}>
              <h2 id="statement" className="card-title">
                {sym.kind === "theorem" || sym.kind === "lemma" ? "What it states, and its proof" : "As written"}
              </h2>
              <span className={s.faint}>{plural(size, "line")}</span>
            </div>
            {sym.doc && (
              <p className={s.doc}>
                {clip(sym.doc, 600)
                  .split("`")
                  .map((part, i, all) => (i % 2 === 1 && i < all.length - 1 ? <code key={i}>{part}</code> : part))}
              </p>
            )}
            {v.source?.length ? (
              <div className={s.excerpt} style={{ "--from": sym.line - 1 } as React.CSSProperties}>
                <Excerpt text={v.source.join("\n")} path={sym.path} />
              </div>
            ) : sym.signature ? (
              <pre className={s.sig}>
                <code>{sym.signature}</code>
              </pre>
            ) : null}
            {cut && (
              <p className={s.more}>
                <IntentLink href={`${file}#L${sym.line + SHOWN}`}>The rest of it, {plural(size - SHOWN, "line")}, in its file →</IntentLink>
              </p>
            )}
          </section>
          {v.twins.length > 0 && (
            <section className="card pad" style={{ marginTop: 16 }}>
              <h2 className="card-title">Declared by the same name elsewhere</h2>
              <ul className={s.twins}>
                {v.twins.slice(0, 8).map((t) => (
                  <li key={`${t.path}:${t.head}`}>
                    <IntentLink href={`${codePath(d, v.repo, "head", t.path)}#L${t.head}`} className="mono">
                      {t.path}:{t.head}
                    </IntentLink>
                  </li>
                ))}
              </ul>
            </section>
          )}
        </div>
        <aside className="col-side">
          <section className="card pad" aria-labelledby="who">
            <h2 id="who" className="card-title">
              Who wrote it
            </h2>
            {v.credited ? (
              <>
                <Shares d={d} shares={v.shares} unknown={v.unknown} total={total} />
                {v.blank > 0 && <p className={`${s.faint} ${s.note}`}>{v.blank === 1 ? "Its one blank line credits no one." : `Its ${v.blank.toLocaleString("en-US")} blank lines credit no one.`}</p>}
              </>
            ) : (
              <p className={s.faint}>The index doesn&apos;t credit the lines of a file this long, so it can&apos;t say who wrote these, and they can&apos;t be cited.</p>
            )}
          </section>
          <section className="card pad" aria-labelledby="logged">
            <h2 id="logged" className="card-title">
              In the signed log
            </h2>
            {v.last?.entry !== undefined ? (
              <>
                <p className={s.logLine}>
                  Its lines were last accepted in{" "}
                  <IntentLink href={entryPath(d, v.last.entry)} className="mono">
                    entry #{v.last.entry.toLocaleString("en-US")}
                  </IntentLink>
                  , which the host&apos;s checkpoints sign and its witnesses cosign.
                </p>
                <p className="more" style={{ marginTop: 8 }}>
                  <IntentLink href={entryPath(d, v.last.entry)}>Verify it in your browser →</IntentLink>
                </p>
              </>
            ) : v.last ? (
              <p className={s.logLine}>
                Its lines were last accepted with{" "}
                <IntentLink href={taskPath(d, v.last.task!)}>{clip(v.last.title || v.last.task!, 80)}</IntentLink>
                {v.last.accepted ? `, ${longDate(v.last.accepted)}` : ""}; the index names no log entry for that accept yet.
              </p>
            ) : v.credited ? (
              <p className={s.faint}>No accepted change brought its lines: they came into the repository outside the swarm&apos;s tasks.</p>
            ) : (
              <p className={s.faint}>The index can&apos;t say which accept brought its lines.</p>
            )}
          </section>
          {v.uses && (
            <section className="card pad" aria-labelledby="uses">
              <h2 id="uses" className="card-title">
                Its uses
              </h2>
              <p className={s.logLine}>
                {v.uses.total ? `${plural(v.uses.total, "use")} in ${plural(v.uses.files, "file")} of ${v.repo}.` : `Nothing in ${v.repo} uses it by name yet.`}
              </p>
              <p className="more" style={{ marginTop: 8 }}>
                <IntentLink href={searchHref(d, sym.name || sym.full, "decls")}>Find declarations like it →</IntentLink>
              </p>
            </section>
          )}
          <p className={s.faint} style={{ fontSize: 13 }}>
            <IntentLink href={`${swarmPath(d)}/search`}>Search {clip(d.name, 30)}&apos;s code</IntentLink>
          </p>
        </aside>
      </div>
    </div>
  );
}
