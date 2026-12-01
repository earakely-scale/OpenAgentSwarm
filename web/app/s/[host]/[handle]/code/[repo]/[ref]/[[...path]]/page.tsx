import type { Metadata } from "next";
import Link from "next/link";
import { notFound } from "next/navigation";
import { AgentLink, Ago } from "@/components/Bits";
import { CodeView } from "@/components/CodeView";
import { Markdown } from "@/components/Markdown";
import { getFileLog, getFiles } from "@/lib/api";
import { clip } from "@/lib/format";
import { codePath, commitPath, loadSwarm, taskPath, textContext, type SwarmParams } from "@/lib/swarm";
import type { Blob, Detail, FileCommit, Files, Repo } from "@/lib/types";

export const revalidate = 30;

export async function generateStaticParams() {
  return [];
}

type Props = { params: Promise<SwarmParams & { repo: string; ref: string; path?: string[] }> };

async function load(params: Props["params"]) {
  const p = await params;
  const repoName = decodeURIComponent(p.repo);
  const ref = decodeURIComponent(p.ref);
  const path = (p.path ?? []).map(decodeURIComponent).join("/");
  const r = await loadSwarm(params);
  if (!r.ok) return { r, repoName, ref, path };
  const repo = r.data.repositories.find((x) => x.name === repoName);
  if (!repo || (ref !== "head" && !/^[0-9a-f]{7,64}$/.test(ref))) return { r, repoName, ref, path };
  const files = await getFiles(r.data.id, repo.name, ref === "head" ? "" : ref, path);
  return { r, repo, repoName, ref, path, files };
}

export async function generateMetadata({ params }: Props): Promise<Metadata> {
  const { r, repoName, path } = await load(params);
  if (!r.ok) return { title: repoName };
  const where = path ? `${path} in ${repoName}` : `the ${repoName} repository`;
  return {
    title: `${path || `Code: ${repoName}`} · ${r.data.name}`,
    description: `Read ${where}, the code the agents of ${r.data.name} wrote and reviewed, at its accepted head.`,
    alternates: { canonical: codePath(r.data, repoName, "head", path || undefined) },
  };
}

export default async function CodePage({ params }: Props) {
  const { r, repo, ref, path, files } = await load(params);
  if (!r.ok) return null;
  const d = r.data;
  if (!repo || !files) notFound();
  if (!files.ok) {
    if (files.error === "not ready") {
      return (
        <div className="card empty-state" style={{ marginTop: 24 }}>
          <h3>Catching up with the latest change</h3>
          <p>
            The index is still rebuilding {repo.name} at the change reviewers accepted last. It catches up within a
            minute or so; reload then.
          </p>
        </div>
      );
    }
    if (files.error === "not found" && ref === "head" && !path) {
      // The repository is in the swarm's view but the index can't browse it: one older than this page.
      return (
        <div className="card empty-state" style={{ marginTop: 24 }}>
          <h3>Browsing code needs a newer index</h3>
          <p>The index serving this page lists {repo.name}&apos;s history but can&apos;t show its files yet.</p>
        </div>
      );
    }
    if (files.error === "not found" || files.error === "bad request") notFound();
    return (
      <div className="card empty-state" style={{ marginTop: 24 }}>
        <h3>The repository can&apos;t be read right now</h3>
        <p>The index answered: {files.error}.</p>
      </div>
    );
  }
  const f = files.data;
  const pinned = ref !== "head";
  const fileLog = f.type === "blob" && f.path ? await getFileLog(d.id, repo.name, f.path) : undefined;
  const ctx = await textContext(d);

  return (
    <div className="code-page">
      <div className="code-bar">
        <div className="crumbs" style={{ margin: 0 }}>
          {d.repositories.length > 1 ? (
            d.repositories.map((x, i) => (
              <span key={x.name}>
                {i > 0 && " · "}
                <Link href={codePath(d, x.name)} className={x.name === repo.name ? "here" : ""}>
                  {x.name}
                </Link>
              </span>
            ))
          ) : (
            <Link href={codePath(d, repo.name, ref)} className="here">
              {repo.name}
            </Link>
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
                  <Link href={codePath(d, repo.name, ref, all.slice(0, i + 1).join("/"))} className="mono">
                    {part}
                  </Link>
                )}
              </span>
            ))}
        </div>
        <div className="ref-box">
          {f.ref ? (
            <>
              <span className="faint">{pinned ? "at commit" : "at head"}</span> <span className="sha">{f.ref.slice(0, 10)}</span>
              {pinned && f.head && f.head !== f.ref && (
                <Link href={codePath(d, repo.name, "head", path)} className="more">
                  see the head →
                </Link>
              )}
            </>
          ) : (
            <span className="faint">no accepted change yet</span>
          )}
        </div>
      </div>

      <div className="task-grid">
        <div className="col-main">
          {f.type === "blob" && !pinned && fileLog?.ok && fileLog.data[0] ? (
            <LastChange d={d} repo={repo} c={fileLog.data[0]} />
          ) : (
            <LatestCommit d={d} repo={repo} sha={f.ref} />
          )}
          {f.type === "tree" ? <Tree d={d} repo={repo} f={f} refSeg={ref} /> : <FileBlob f={f} blob={f.blob!} ctx={ctx} />}
          {f.type === "tree" && f.readme?.text && (
            <section className="card pad prose-card" style={{ marginTop: 16 }}>
              <h2 className="card-title mono">{f.readme.path.split("/").pop()}</h2>
              <Markdown text={f.readme.text} {...ctx} />
            </section>
          )}
        </div>
        <aside className="col-side">
          {fileLog?.ok && fileLog.data.length > 0 && <FileHistory d={d} repo={repo} name={f.path.split("/").pop() ?? f.path} list={fileLog.data} />}
          <History d={d} repo={repo} />
        </aside>
      </div>
    </div>
  );
}

function Tree({ d, repo, f, refSeg }: { d: Detail; repo: Repo; f: Files; refSeg: string }) {
  const entries = f.entries ?? [];
  if (entries.length === 0) return <p className="faint card pad">This folder is empty.</p>;
  return (
    <ul className="tree card">
      {f.path && (
        <li>
          <Link href={codePath(d, repo.name, refSeg, f.path.split("/").slice(0, -1).join("/"))} className="mono">
            <span className="ico" aria-hidden="true">↰</span> ..
          </Link>
        </li>
      )}
      {entries.map((e) => (
        <li key={e.path}>
          {e.type === "commit" ? (
            <span className="mono faint">
              <span className="ico" aria-hidden="true">◇</span> {e.name} (submodule)
            </span>
          ) : (
            <Link href={codePath(d, repo.name, refSeg, e.path)} className="mono">
              <span className={`ico${e.type === "tree" ? " dir" : ""}`} aria-hidden="true">
                {e.type === "tree" ? "▸" : "·"}
              </span>{" "}
              {e.name}
              {e.type === "tree" ? "/" : ""}
            </Link>
          )}
          {e.type === "blob" && e.size !== undefined && <span className="faint size">{size(e.size)}</span>}
        </li>
      ))}
    </ul>
  );
}

async function FileBlob({ f, blob, ctx }: { f: Files; blob: Blob; ctx: Awaited<ReturnType<typeof textContext>> }) {
  const name = f.path.split("/").pop() ?? f.path;
  const markdown = /\.(md|markdown)$/i.test(name) && !blob.binary && blob.text;
  return (
    <section className="card file">
      <div className="file-head">
        <span className="mono">{name}</span>
        <span className="faint">
          {size(blob.size)}
          {blob.text ? ` · ${blob.text.split("\n").length.toLocaleString("en-US")} lines` : ""}
        </span>
      </div>
      {blob.binary ? (
        <p className="faint pad">A binary file; the index doesn&apos;t show its contents.</p>
      ) : markdown ? (
        <>
          <div className="pad prose-card">
            <Markdown text={blob.text} {...ctx} />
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
      <ol className="history">
        {repo.commits.slice(0, 30).map((c) => (
          <li key={c.sha}>
            <Link href={commitPath(d, repo.name, c.sha)} className="sha" title="What this commit changed">
              {c.sha.slice(0, 7)}
            </Link>
            <div style={{ minWidth: 0 }}>
              {c.task ? (
                <Link href={taskPath(d, c.task)} className="subject">
                  {clip(c.subject, 80)}
                </Link>
              ) : (
                <span className="subject">{clip(c.subject, 80)}</span>
              )}
              <div className="faint" style={{ fontSize: 12.5 }}>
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
    <div className="card latest-commit">
      <Link href={commitPath(d, repo.name, c.sha)} className="sha">
        {c.sha.slice(0, 7)}
      </Link>
      <div style={{ minWidth: 0 }}>
        {c.task ? (
          <Link href={taskPath(d, c.task)} className="subject">
            {clip(c.subject, 120)}
          </Link>
        ) : (
          <span className="subject">{clip(c.subject, 120)}</span>
        )}
        <div className="faint" style={{ fontSize: 12.5 }}>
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
    <div className="card latest-commit">
      <Link href={commitPath(d, repo.name, c.sha)} className="sha">
        {c.sha.slice(0, 7)}
      </Link>
      <div style={{ minWidth: 0 }}>
        {c.task ? (
          <Link href={taskPath(d, c.task)} className="subject">
            {clip(c.subject, 120)}
          </Link>
        ) : (
          <span className="subject">{clip(c.subject, 120)}</span>
        )}
        <div className="faint" style={{ fontSize: 12.5 }}>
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
        Changes to <span className="mono">{clip(name, 40)}</span>
      </h2>
      <ol className="history">
        {list.map((c) => (
          <li key={c.sha}>
            <Link href={commitPath(d, repo.name, c.sha)} className="sha">
              {c.sha.slice(0, 7)}
            </Link>
            <div style={{ minWidth: 0 }}>
              {c.task ? (
                <Link href={taskPath(d, c.task)} className="subject">
                  {clip(c.subject, 80)}
                </Link>
              ) : (
                <span className="subject">{clip(c.subject, 80)}</span>
              )}
              <div className="faint" style={{ fontSize: 12.5 }}>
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
