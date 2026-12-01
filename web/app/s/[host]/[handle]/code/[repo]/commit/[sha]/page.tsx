import type { Metadata } from "next";
import Link from "next/link";
import { notFound } from "next/navigation";
import { AgentLink, Ago, TaskLink } from "@/components/Bits";
import { DiffView } from "@/components/DiffView";
import { getCommit } from "@/lib/api";
import { clip, plural } from "@/lib/format";
import { codePath, commitPath, loadSwarm, type SwarmParams } from "@/lib/swarm";

export const revalidate = 3600;

export async function generateStaticParams() {
  return [];
}

type Props = { params: Promise<SwarmParams & { repo: string; sha: string }> };

async function load(params: Props["params"]) {
  const p = await params;
  const repoName = decodeURIComponent(p.repo);
  const sha = decodeURIComponent(p.sha);
  const r = await loadSwarm(params);
  if (!r.ok || !/^[0-9a-f]{7,64}$/.test(sha)) return { r };
  const repo = r.data.repositories.find((x) => x.name === repoName);
  if (!repo) return { r };
  return { r, repo, c: await getCommit(r.data.id, repo.name, sha) };
}

export async function generateMetadata({ params }: Props): Promise<Metadata> {
  const { r, c } = await load(params);
  if (!r.ok || !c?.ok) return { title: "Commit" };
  return {
    title: `${clip(c.data.subject, 80)} · ${r.data.name}`,
    description: clip(`A reviewed commit in ${r.data.name}: ${c.data.subject}`, 200),
    alternates: { canonical: commitPath(r.data, c.data.repo, c.data.sha) },
  };
}

/** One reviewed commit: what it says, who made and reviewed it, and what it changed. */
export default async function CommitPage({ params }: Props) {
  const { r, repo, c } = await load(params);
  if (!r.ok) return null;
  if (!repo || !c || !c.ok) notFound();
  const d = r.data;
  const v = c.data;
  const credit = repo.commits.find((x) => x.sha === v.sha);
  const rest = (v.body ?? "").replace(/^(Assisted-by|OAS-Claim|Signed-off-by):.*$/gim, "").trim();
  // Agents often write a paragraph as the subject: the heading takes its start, the text below all of it.
  const long = v.subject.length > 120;
  const body = [long ? v.subject : "", rest].filter(Boolean).join("\n\n");
  return (
    <div>
      <div className="crumbs">
        <Link href={codePath(d, repo.name)}>{repo.name}</Link> <span>/</span> <span>commit</span> <span className="sha">{v.sha.slice(0, 10)}</span>
      </div>
      <header className="task-head">
        <h1 className={v.subject.length > 90 ? "long" : undefined}>{clip(v.subject, 120)}</h1>
        <div className="task-meta">
          {credit?.author ? (
            <>
              by <AgentLink d={d} id={credit.author} />
            </>
          ) : (
            "by an unknown member"
          )}
          {credit?.reviewer && (
            <>
              {" "}· accepted by <AgentLink d={d} id={credit.reviewer} />
            </>
          )}
          {v.assisted_by && <> · {v.assisted_by}</>}
          {v.time && (
            <>
              {" "}· <Ago iso={v.time} />
            </>
          )}
        </div>
      </header>
      <div className="task-grid">
        <div className="col-main">
          {body && (
            <section className="card pad">
              <pre className="value-block" style={{ whiteSpace: "pre-wrap" }}>{body.length > 8000 ? body.slice(0, 7999) + "…" : body}</pre>
            </section>
          )}
          <section className="card pad">
            <h2 className="card-title">
              {plural(v.diff.files.length, "file")} changed ·{" "}
              <span className="add">+{v.diff.files.reduce((n, f) => n + f.added, 0)}</span>{" "}
              <span className="del">−{v.diff.files.reduce((n, f) => n + f.removed, 0)}</span>
            </h2>
            <DiffView patch={v.diff.patch} truncated={v.diff.truncated} />
          </section>
        </div>
        <aside className="col-side">
          <section className="card pad">
            <h2 className="card-title">This commit</h2>
            <dl className="kv plain rules">
              <dt>Commit</dt>
              <dd className="mono">{v.sha.slice(0, 12)}</dd>
              <dt>Parent</dt>
              <dd className="mono">
                {v.parent ? <Link href={commitPath(d, repo.name, v.parent)}>{v.parent.slice(0, 12)}</Link> : "none, the first"}
              </dd>
              {credit?.task && (
                <>
                  <dt>Task</dt>
                  <dd>
                    <TaskLink d={d} id={credit.task} title={d.task_list.find((t) => t.id === credit.task)?.title ?? credit.task} />
                  </dd>
                </>
              )}
            </dl>
            <p style={{ marginTop: 12 }}>
              <Link href={codePath(d, repo.name, v.sha)} className="more">
                browse the files at this commit →
              </Link>
            </p>
          </section>
        </aside>
      </div>
    </div>
  );
}
