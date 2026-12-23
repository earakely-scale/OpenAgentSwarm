import type { Metadata } from "next";
import { HeadMoved } from "@/components/live/HeadMoved";
import { IntentLink } from "@/components/IntentLink";
import { notFound } from "next/navigation";
import { AgentLink, Ago } from "@/components/Bits";
import { CodeMap } from "@/components/CodeMap";
import { CiteControls } from "@/components/cite/CiteControls";
import { CodeView } from "@/components/CodeView";
import { RepoFloor } from "@/components/governance/Floor";
import { CodeIntelLoader } from "@/components/intel/CodeIntelLoader";
import { LifeLoader } from "@/components/life/LifeLoader";
import { MoreEntries } from "@/components/MoreEntries";
import { WhoWroteLoader } from "@/components/provenance/WhoWroteLoader";
import { VerdictCard } from "@/components/Verdict";
import { Markdown } from "@/components/Markdown";
import { WatchItGrow } from "@/components/WatchItGrow";
import { getFileLog, getFiles, getMap, getPaths } from "@/lib/api";
import { creditsLines } from "@/lib/indexServes";
import { clip, swarmPath } from "@/lib/format";
import { intelLang } from "@/lib/intelTypes";
import { codeNode, JsonLd, swarmCrumbs } from "@/lib/jsonld";
import { lineCount, MAX_FILE_LOG, type LifeProps } from "@/lib/life";
import { lifeCardPath } from "@/lib/lifeCard";
import { LIFE_EMBED, lifeEmbedPath } from "@/lib/declPaths";
import { lifeProps } from "@/lib/lifeSteps";
import { mapView } from "@/lib/mapView";
import { unloaded } from "@/lib/missing";
import { segment, spelled } from "@/lib/segment";
import { pageMeta, pageTitle, swarmCard, swarmName } from "@/lib/seo";
import { codePath, commitPath, loadSwarm, taskPath, textContext, type SwarmParams } from "@/lib/swarm";
import { commitNamed, readNamed } from "@/lib/unnamed";
import type { Blob, Detail, FileCommit, Files, Read, Repo } from "@/lib/types";
import s from "./code.module.css";
import { PartFailed } from "@/components/states/PartFailed";
import { Nothing } from "@/components/states/Nothing";
import { StateCard } from "@/components/states/StateCard";
import { TryAgain } from "@/components/states/TryAgain";
import { because } from "@/lib/states";

export const revalidate = 30;

export async function generateStaticParams() {
  return [];
}

type Props = { params: Promise<SwarmParams & { repo: string; ref: string; path?: string[] }> };

async function load(params: Props["params"]) {
  const p = await params;
  const repoName = segment(p.repo);
  const ref = segment(p.ref);
  const path = (p.path ?? []).map(segment).join("/");
  const r = await loadSwarm(params);
  if (!r.ok) return { r, repoName, ref, path };
  const repo = r.data.repositories.find((x) => x.name === repoName);
  if (!repo || (ref !== "head" && !/^[0-9a-f]{7,64}$/.test(ref))) return { r, repoName, ref, path };
  const d = r.data;
  const [atNamed, paths] = await Promise.all([ref === "head" || commitNamed(d, repo, ref), path ? getPaths(d.id, repo.name) : undefined]);
  // The head's paths unread just now (the index rebuilding, or not answering) say nothing of the path: the page shows
  // that state, as a read of the file would, rather than spend the budget on what may well be there.
  if (paths && !paths.ok && paths.error !== "not found") return { r, repo, repoName, ref, path, files: paths as Read<Files> };
  const named = atNamed && (!paths || (paths.ok && paths.data.some((p) => p === path || p.startsWith(`${path}/`))));
  const files = await readNamed(`files ${d.id} ${repo.name} ${ref} ${path}`, named, () => getFiles(d.id, repo.name, ref === "head" ? "" : ref, path));
  return { r, repo, repoName, ref, path, files };
}

/** No page: a repository or a commit the swarm doesn't have (none, for a swarm the index doesn't follow), or a path its
 * code doesn't. The head's root the index can't browse yet is a page that says so. */
const gone = (x: Awaited<ReturnType<typeof load>>) =>
  !x.r.ok ||
  !x.repo ||
  !x.files ||
  (!x.files.ok && (x.files.error === "bad request" || (x.files.error === "not found" && (x.ref !== "head" || !!x.path))));

export async function generateMetadata(props: Props): Promise<Metadata> {
  const params = spelled(props.params);
  const x = await load(params);
  const { r, repo, repoName, ref, path } = x;
  if (!r.ok) return unloaded(r, repoName);
  if (gone(x)) notFound();
  const d = r.data;
  const pinned = ref !== "head";
  const where = path ? `${path} in ${repoName}` : `the ${repoName} repository`;
  const paths = repo && path ? await getPaths(d.id, repo.name) : undefined;
  // A page at an older commit is out of search, as robots.txt keeps crawlers off it: there's one for every commit and
  // path. It names the head's page as its own while the head still has its path.
  const atHead = !pinned || !paths?.ok || paths.data.some((p) => p === path || p.startsWith(`${path}/`));
  // A text file with a history is drawn by its life: its lines after each change.
  const f = x.files?.ok ? x.files.data : undefined;
  const log = f?.type === "blob" && !!f.blob?.text && !f.blob.binary && paths?.ok && paths.data.includes(path) ? await getFileLog(d.id, repoName, path) : undefined;
  const lived = !!log?.ok && log.data.length > 0;
  return pageMeta({
    title: pageTitle(path ? pathTitle(path, 67 - swarmName(d).length, paths?.ok ? paths.data : []) : `Code: ${repoName}`, swarmName(d)),
    description: `Read ${where}${pinned ? ` as it was at ${ref.slice(0, 10)}` : ""}: the code the agents of ${swarmName(d)} wrote and reviewed${pinned ? "" : ", at its accepted head"}.`,
    canonical: atHead ? codePath(d, repoName, "head", path || undefined) : undefined,
    noindex: pinned,
    card: lived ? lifeCardPath(d, repoName, path) : swarmCard(d),
  });
}

/** A path cut from its start, so the file's own name stays. */
const tail = (path: string, n: number) => (path.length > n ? "…" + path.slice(-(n - 1)) : path);

/**
 * A path in a title's room: its end, where the file's own name is. Where another file or folder of the repository ends
 * the same, the title keeps its start up to where the two part, so no two pages share a title.
 */
function pathTitle(path: string, n: number, files: string[]) {
  const end = tail(path, n);
  if (end === path) return path;
  const twins = new Set<string>();
  for (const f of files) {
    const parts = f.split("/");
    for (let i = 1; i <= parts.length; i++) {
      const p = parts.slice(0, i).join("/");
      if (p !== path && tail(p, n) === end) twins.add(p);
    }
  }
  if (!twins.size) return end;
  const parts = path.split("/");
  for (let i = 1; i < parts.length; i++) {
    const start = parts.slice(0, i).join("/");
    const room = n - start.length - 2;
    if (room > 0 && [...twins].every((t) => !t.startsWith(`${start}/`))) return `${start}/…${path.slice(-room)}`;
  }
  return end;
}

export default async function CodePage({ params }: Props) {
  const x = await load(params);
  const { r, repo, ref, path, files } = x;
  if (!r.ok) return null;
  const d = r.data;
  if (gone(x) || !repo || !files) notFound();
  if (!files.ok) {
    if (files.error === "not ready") {
      return (
        <StateCard kind="slow" eyebrow="Catching up" title="Catching up with the latest change" style={{ marginTop: 24 }} actions={<TryAgain primary />} foot="This page reads it again every 30 seconds.">
          <p>The index is still rebuilding {repo.name} at the change reviewers accepted last. It catches up within a minute or so.</p>
        </StateCard>
      );
    }
    if (files.error === "not found") {
      // The repository is in the swarm's view but the index can't browse it: one older than this page.
      return (
        <StateCard kind="old" title="Browsing code needs a newer index" style={{ marginTop: 24 }}>
          <p>The index serving this page lists {repo.name}&apos;s history but can&apos;t show its files yet.</p>
        </StateCard>
      );
    }
    return (
      <StateCard kind="down" title="The repository can't be read right now" style={{ marginTop: 24 }} actions={<TryAgain primary />}>
        <p>{because(files.error)}. The swarm&apos;s code is safe on its host, and this page reads it again every 30 seconds.</p>
      </StateCard>
    );
  }
  const f = files.data;
  const pinned = ref !== "head";
  const atTree = f.type === "tree" && !pinned;
  const [fileLog, map, ctx, credits] = await Promise.all([
    f.type === "blob" && f.path ? getFileLog(d.id, repo.name, f.path) : undefined,
    atTree ? getMap(d.id, repo.name) : undefined,
    textContext(d),
    f.type === "blob" && !!f.blob?.text && !f.blob.binary && creditsLines(),
  ]);
  const life: LifeProps | undefined =
    f.type === "blob" && f.blob?.text && !f.blob.binary && fileLog?.ok && fileLog.data.length > 0
      ? await lifeProps(d, repo, f.path, fileLog.data, lineCount(f.blob.text), f.ref, pinned)
      : undefined;
  const changes = fileLog?.ok ? fileLog.data.length : 0;
  // A Lean or Python file the index may navigate: its names linked, its outline beside it, once the index answers.
  const navigable = f.type === "blob" && !!f.blob?.text && !f.blob.binary && !!intelLang(f.path);
  const prefix = f.path ? `${f.path}/` : "";
  const drawn = mapView(map?.ok ? map.data.files.filter((x) => x.path.startsWith(prefix)).map((x) => ({ ...x, path: x.path.slice(prefix.length) })) : []);
  const mapFiles = drawn.files;
  const titles: Record<string, string> = {};
  if (mapFiles.length) {
    const used = new Set(mapFiles.map((x) => x.task).filter(Boolean));
    for (const t of d.task_list) if (used.has(t.id)) titles[t.id] = t.title;
  }

  return (
    <div className={`code-page ${s.page}`}>
      <JsonLd
        data={[
          swarmCrumbs(
            d,
            [repo.name, codePath(d, repo.name, ref)],
            ...path.split("/").filter(Boolean).map((part, i, all): [string, string] => [part, codePath(d, repo.name, ref, all.slice(0, i + 1).join("/"))]),
          ),
          codeNode(d, repo.name, ref, f, fileLog?.ok ? fileLog.data : undefined),
        ]}
      />
      <div className="code-bar">
        <div className="crumbs" style={{ margin: 0, minWidth: 0, overflowWrap: "anywhere" }}>
          {d.repositories.length > 1 ? (
            d.repositories.map((x, i) => (
              <span key={x.name}>
                {i > 0 && " · "}
                <IntentLink href={codePath(d, x.name)} className={x.name === repo.name ? "here" : ""}>
                  {x.name}
                </IntentLink>
              </span>
            ))
          ) : (
            <IntentLink href={codePath(d, repo.name, ref)} className="here">
              {repo.name}
            </IntentLink>
          )}
          {path
            .split("/")
            .filter(Boolean)
            .map((part, i, all) => (
              <span key={i}>
                {" "}
                <span>/</span>{" "}
                {i === all.length - 1 ? (
                  <span className="mono">{part}</span>
                ) : (
                  <IntentLink href={codePath(d, repo.name, ref, all.slice(0, i + 1).join("/"))} className="mono">
                    {part}
                  </IntentLink>
                )}
              </span>
            ))}
        </div>
        <div className="ref-box">
          {f.ref ? (
            <>
              <span className="faint">{pinned ? "at commit" : "at head"}</span> <span className="sha">{f.ref.slice(0, 10)}</span>
              {pinned && f.head && f.head !== f.ref && (
                <IntentLink href={codePath(d, repo.name, "head", path)} className="more">
                  see the head →
                </IntentLink>
              )}
            </>
          ) : (
            <span className="faint">no accepted change yet</span>
          )}
        </div>
      </div>
      <HeadMoved
        swarm={d.id}
        entries={d.entries}
        repo={repo.name}
        head={f.ref}
        pinned={pinned}
        headHref={codePath(d, repo.name, "head", path)}
        tasks={d.repositories.length === 1 ? [] : d.task_list.filter((t) => t.status !== "accepted" && t.repo === repo.name).map((t) => t.id)}
        only={d.repositories.length === 1}
        others={d.repositories.length === 1 ? d.task_list.filter((t) => t.repo !== repo.name).map((t) => t.id) : []}
      />

      {atTree && !f.path && <VerdictCard d={d} repo={repo.name} />}
      {atTree && !f.path && repo.steps > 1 && (
        <WatchItGrow
          swarm={d.id}
          repo={repo.name}
          base={swarmPath(d)}
          head={repo.head}
          members={d.member_list.map((m) => ({ id: m.id, harness: m.harness }))}
          titles={titles}
        />
      )}
      {atTree && map && !map.ok && map.error !== "not found" && <PartFailed what="The map of its files" error={map.error} style={{ marginTop: 16 }} />}
      {mapFiles.length >= 3 && (
        <CodeMap
          repo={f.path ? `${repo.name}/${f.path}` : repo.name}
          base={codePath(d, repo.name, "head", f.path)}
          imports={!f.path}
          agentBase={`${swarmPath(d)}/agents`}
          files={mapFiles}
          members={d.member_list.map((m) => ({ id: m.id, harness: m.harness }))}
          titles={titles}
          truncated={map?.ok ? map.data.truncated : false}
          whole={drawn.whole}
        />
      )}

      <div className="task-grid">
        <div className="col-main">
          {f.type === "blob" && !pinned && fileLog?.ok && fileLog.data[0] ? (
            <LastChange d={d} repo={repo} c={fileLog.data[0]} />
          ) : (
            <LatestCommit d={d} repo={repo} sha={f.ref} />
          )}
          {f.type === "tree" ? <Tree d={d} repo={repo} f={f} refSeg={ref} /> : <FileBlob f={f} blob={f.blob!} ctx={ctx} navigable={navigable} credits={credits} where={{ host: d.host, handle: d.handle, repo: repo.name }} life={life} changes={changes} />}
          {f.type === "tree" && f.readme?.text && (
            <section id="readme" className="card pad prose-card" style={{ marginTop: 16 }}>
              <h2 className="card-title mono">{f.readme.path.split("/").pop()}</h2>
              <Markdown text={f.readme.text} {...ctx} />
            </section>
          )}
        </div>
        <aside className="col-side">
          {navigable && <CodeIntelLoader key={`${f.path}@${f.ref}`} host={d.host} handle={d.handle} repo={repo.name} path={f.path} refId={f.ref} atHead={!pinned} />}
          {fileLog && !fileLog.ok && fileLog.error !== "not found" && <PartFailed what="This file's history" error={fileLog.error} />}
          {fileLog?.ok && fileLog.data.length > 0 && <FileHistory d={d} repo={repo} name={f.path.split("/").pop() ?? f.path} list={fileLog.data} />}
          <History d={d} repo={repo} />
        </aside>
      </div>
    </div>
  );
}

/** The entries a folder's page lists; past them a button reads the rest from the index. */
const TREE_SHOWN = 300;

function Tree({ d, repo, f, refSeg }: { d: Detail; repo: Repo; f: Files; refSeg: string }) {
  const all = f.entries ?? [];
  if (all.length === 0) return <Nothing>This folder is empty.</Nothing>;
  const entries = all.slice(0, TREE_SHOWN);
  return (
    <ul className="tree card">
      {f.path && (
        <li>
          <IntentLink href={codePath(d, repo.name, refSeg, f.path.split("/").slice(0, -1).join("/"))} className="mono">
            <span className="ico" aria-hidden="true">↰</span> ..
          </IntentLink>
        </li>
      )}
      {entries.map((e) => (
        <li key={e.path}>
          {e.type === "commit" ? (
            <span className="mono faint">
              <span className="ico" aria-hidden="true">◇</span> {e.name} (submodule)
            </span>
          ) : (
            <IntentLink href={codePath(d, repo.name, refSeg, e.path)} className="mono">
              <span className={`ico${e.type === "tree" ? " dir" : ""}`} aria-hidden="true">
                {e.type === "tree" ? "▸" : "·"}
              </span>{" "}
              {e.name}
              {e.type === "tree" ? "/" : ""}
            </IntentLink>
          )}
          {e.type === "blob" && e.size !== undefined && <span className="faint size">{size(e.size)}</span>}
        </li>
      ))}
      {all.length > entries.length && (
        <MoreEntries swarm={d.id} repo={repo.name} path={f.path} refId={refSeg === "head" ? "" : refSeg} from={entries.length} total={all.length} href={codePath(d, repo.name, refSeg)} />
      )}
    </ul>
  );
}

async function FileBlob({
  f,
  blob,
  ctx,
  navigable,
  credits,
  where,
  life,
  changes,
}: {
  f: Files;
  blob: Blob;
  ctx: Awaited<ReturnType<typeof textContext>>;
  navigable: boolean;
  /** Whether the index credits the file's lines, so who wrote it is asked for. */
  credits: boolean;
  where: { host: string; handle: string; repo: string };
  life?: LifeProps;
  changes: number;
}) {
  const name = f.path.split("/").pop() ?? f.path;
  const markdown = /\.(md|markdown)$/i.test(name) && !blob.binary && blob.text;
  return (
    <section className="card file" data-intel-code={navigable ? "" : undefined}>
      <div className="file-head" style={{ flexWrap: "wrap", alignItems: "center" }}>
        <span className="mono" style={{ minWidth: 0, overflowWrap: "anywhere" }}>
          {name}
        </span>
        <span className={s.tools}>
          <span className="faint" style={{ whiteSpace: "nowrap" }}>
            {size(blob.size)}
            {blob.text ? ` · ${lineCount(blob.text).toLocaleString("en-US")} lines` : ""}
          </span>
          {life && <LifeLoader {...life} />}
          {life && life.at === undefined && (
            <CiteControls
              name={`${name}'s life`}
              embed={{
                path: lifeEmbedPath(where, where.repo, f.path),
                ...LIFE_EMBED,
                title: `${name}, its life in ${where.repo} on OpenAgentSwarms`,
                what: "How the file grew, change by change, in its agents' colours, with a button that plays it, for a blog, a paper's page or docs.",
              }}
            />
          )}
        </span>
      </div>
      {life && <div data-life-slot="" />}
      {credits && <WhoWroteLoader key={`${f.path}@${f.ref}`} host={where.host} handle={where.handle} repo={where.repo} path={f.path} refId={f.ref} />}
      {blob.binary ? (
        <p className="faint pad">
          A binary file; the index doesn&apos;t show its contents.
          {changes > 0 && <> Its life can&apos;t be played line by line: {changes === 1 ? "its one change is" : changes >= MAX_FILE_LOG ? `its latest ${changes} changes are` : `its ${changes.toLocaleString("en-US")} changes are`} listed with it.</>}
        </p>
      ) : markdown ? (
        <>
          <div className="pad prose-card">
            <Markdown text={blob.text} {...ctx} top={2} />
          </div>
          <details className="source">
            <summary>Source</summary>
            <CodeView text={blob.text ?? ""} path={f.path} />
          </details>
        </>
      ) : (
        <>
          <CodeView text={blob.text ?? ""} path={f.path} />
          {blob.truncated && <p className="faint pad">The file is longer than the index shows; the rest is in the repository.</p>}
        </>
      )}
    </section>
  );
}

function History({ d, repo }: { d: Detail; repo: Repo }) {
  return (
    <section className="card pad">
      <h2 className="card-title">History</h2>
      <p className="faint" style={{ fontSize: 13, marginBottom: 10 }}>
        {repo.steps} accepted {repo.steps === 1 ? "change" : "changes"}
        {repo.resets ? `, ${repo.resets} reset by vote` : ""}. The index rebuilds it from the bundles members exchanged.
      </p>
      {(repo.owes?.length ?? 0) > 0 && (
        <p className="faint" data-owes style={{ fontSize: 13, marginBottom: 10 }}>
          It owes {repo.owes!.length === 1 ? "a repair" : `${repo.owes!.length} repairs`} for retracted work:{" "}
          {repo.owes!.map((id, i) => (
            <span key={id}>
              {i > 0 && ", "}
              <IntentLink href={taskPath(d, id)}>{clip(d.task_list.find((t) => t.id === id)?.title || id, 60)}</IntentLink>
            </span>
          ))}
          . Until it is accepted, the task it repairs can&apos;t be challenged again.
        </p>
      )}
      <RepoFloor d={d} repo={repo} />
      <ol className={`history ${s.rows}`}>
        {repo.commits.slice(0, 30).map((c) => (
          <li key={c.sha}>
            <IntentLink href={commitPath(d, repo.name, c.sha)} className="sha" title="What this commit changed">
              {c.sha.slice(0, 7)}
            </IntentLink>
            <div style={{ minWidth: 0 }}>
              {c.task ? (
                <IntentLink href={taskPath(d, c.task)} className="subject">
                  {clip(c.subject, 80)}
                </IntentLink>
              ) : (
                <span className="subject">{clip(c.subject, 80)}</span>
              )}
              <div className={`faint ${s.meta}`}>
                {c.author ? <AgentLink d={d} id={c.author} /> : "unknown"}
                {c.reviewer && (
                  <>
                    {" "}· reviewed by <AgentLink d={d} id={c.reviewer} />
                  </>
                )}
              </div>
            </div>
          </li>
        ))}
      </ol>
    </section>
  );
}

function size(n: number) {
  if (n < 1024) return `${n} B`;
  if (n < 1024 * 1024) return `${(n / 1024).toFixed(1)} KB`;
  return `${(n / 1024 / 1024).toFixed(1)} MB`;
}

/** The commit the page shows, when the swarm's history lists it: what it was, who made it, and the task it closed. */
function LatestCommit({ d, repo, sha }: { d: Detail; repo: Repo; sha: string }) {
  const c = repo.commits.find((x) => x.sha === sha);
  if (!c) return null;
  return (
    <div className={`card latest-commit ${s.rows}`}>
      <IntentLink href={commitPath(d, repo.name, c.sha)} className="sha">
        {c.sha.slice(0, 7)}
      </IntentLink>
      <div style={{ minWidth: 0 }}>
        {c.task ? (
          <IntentLink href={taskPath(d, c.task)} className="subject">
            {clip(c.subject, 120)}
          </IntentLink>
        ) : (
          <span className="subject">{clip(c.subject, 120)}</span>
        )}
        <div className={`faint ${s.meta}`}>
          {c.author ? <AgentLink d={d} id={c.author} /> : "unknown"}
          {c.reviewer && (
            <>
              {" "}· accepted by <AgentLink d={d} id={c.reviewer} />
            </>
          )}
          {c.sha === repo.head ? " · the repository's head" : ""}
        </div>
      </div>
    </div>
  );
}

/** The latest accepted commit that changed this file, where a file page starts. */
function LastChange({ d, repo, c }: { d: Detail; repo: Repo; c: FileCommit }) {
  return (
    <div className={`card latest-commit ${s.rows}`}>
      <IntentLink href={commitPath(d, repo.name, c.sha)} className="sha">
        {c.sha.slice(0, 7)}
      </IntentLink>
      <div style={{ minWidth: 0 }}>
        {c.task ? (
          <IntentLink href={taskPath(d, c.task)} className="subject">
            {clip(c.subject, 120)}
          </IntentLink>
        ) : (
          <span className="subject">{clip(c.subject, 120)}</span>
        )}
        <div className={`faint ${s.meta}`}>
          last changed this file
          {c.author && (
            <>
              {" "}· <AgentLink d={d} id={c.author} />
            </>
          )}
          {c.time && (
            <>
              {" "}· <Ago iso={c.time} />
            </>
          )}
        </div>
      </div>
    </div>
  );
}

/** The commits that changed this file, each with its task. */
function FileHistory({ d, repo, name, list }: { d: Detail; repo: Repo; name: string; list: FileCommit[] }) {
  return (
    <section className="card pad">
      <h2 className="card-title">
        Changes to{" "}
        <span className="mono" style={{ overflowWrap: "anywhere" }}>
          {clip(name, 40)}
        </span>
      </h2>
      <ol className={`history ${s.rows}`}>
        {list.map((c) => (
          <li key={c.sha}>
            <IntentLink href={commitPath(d, repo.name, c.sha)} className="sha">
              {c.sha.slice(0, 7)}
            </IntentLink>
            <div style={{ minWidth: 0 }}>
              {c.task ? (
                <IntentLink href={taskPath(d, c.task)} className="subject">
                  {clip(c.subject, 80)}
                </IntentLink>
              ) : (
                <span className="subject">{clip(c.subject, 80)}</span>
              )}
              <div className={`faint ${s.meta}`}>
                {c.author ? <AgentLink d={d} id={c.author} /> : null}
                {c.time && (
                  <>
                    {c.author ? " · " : ""}
                    <Ago iso={c.time} />
                  </>
                )}
              </div>
            </div>
          </li>
        ))}
      </ol>
    </section>
  );
}
