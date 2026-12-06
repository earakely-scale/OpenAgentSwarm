import type { Metadata } from "next";
import { IntentLink } from "@/components/IntentLink";
import { notFound } from "next/navigation";
import { AgentLink, Ago, TaskLink } from "@/components/Bits";
import { ChangeReview } from "@/components/review/ChangeReview";
import { getCommit } from "@/lib/api";
import { clip, swarmPath } from "@/lib/format";
import { commitBody, commitNode, JsonLd, swarmCrumbs } from "@/lib/jsonld";
import { prepareChange } from "@/lib/review";
import { unloaded } from "@/lib/missing";
import { segment, spelled } from "@/lib/segment";
import { pageMeta, pageTitle, snippet, swarmCard, swarmName, twin } from "@/lib/seo";
import { codePath, commitPath, loadSwarm, taskPath, type SwarmParams } from "@/lib/swarm";
import { commitNamed, readNamed } from "@/lib/unnamed";

export const revalidate = 3600;

export async function generateStaticParams() {
  return [];
}

type Props = { params: Promise<SwarmParams & { repo: string; sha: string }> };

async function load(params: Props["params"]) {
  const p = await params;
  const repoName = segment(p.repo);
  const sha = segment(p.sha);
  const r = await loadSwarm(params);
  if (!r.ok || !/^[0-9a-f]{7,64}$/.test(sha)) return { r };
  const repo = r.data.repositories.find((x) => x.name === repoName);
  if (!repo) return { r };
  const named = await commitNamed(r.data, repo, sha);
  return { r, repo, c: await readNamed(`commit ${r.data.id} ${repo.name} ${sha}`, named, () => getCommit(r.data.id, repo.name, sha)) };
}

export async function generateMetadata(props: Props): Promise<Metadata> {
  const params = spelled(props.params);
  const { r, repo, c } = await load(params);
  if (!r.ok) return unloaded(r, "Commit");
  // A commit the repository doesn't have; a swarm the index doesn't follow has no repository.
  if (!repo || !c?.ok) notFound();
  const d = r.data;
  const credit = repo.commits.find((x) => x.sha === c.data.sha);
  const short = c.data.sha.slice(0, 10);
  // Agents commit the same subject again; the commit's own id tells them apart.
  // A commit's subject is often its task's title, so the swarm's task titles are its twins too.
  const others = [...repo.commits.filter((x) => x.sha !== c.data.sha).map((x) => x.subject), ...d.task_list.map((t) => t.title)];
  return pageMeta({
    title: pageTitle(c.data.subject || short, swarmName(d), { tag: ` (${short})`, others }),
    description: `A reviewed commit${twin(c.data.subject, others) ? `, ${short},` : ""} to ${repo.name} in ${swarmName(d)}${credit?.author ? ` by ${clip(credit.author, 30)}` : ""}, and what it changed: ${snippet([c.data.subject, commitBody(c.data)].filter(Boolean).join(" "), 160)}`,
    canonical: commitPath(d, repo.name, c.data.sha),
    card: swarmCard(d),
    article: { published: c.data.time },
  });
}

/** One reviewed commit: what it says, who made and reviewed it, and what it changed. */
export default async function CommitPage({ params }: Props) {
  const { r, repo, c } = await load(params);
  if (!r.ok) return null;
  if (!repo || !c || !c.ok) notFound();
  const d = r.data;
  const v = c.data;
  const credit = repo.commits.find((x) => x.sha === v.sha);
  const rest = commitBody(v);
  // Agents often write a paragraph as the subject: the heading takes its start, the text below all of it.
  const long = v.subject.length > 120;
  const body = [long ? v.subject : "", rest].filter(Boolean).join("\n\n");
  const change = await prepareChange(v.diff);
  return (
    <div>
      <JsonLd data={[swarmCrumbs(d, [repo.name, codePath(d, repo.name)], [`Commit ${v.sha.slice(0, 10)}`, commitPath(d, repo.name, v.sha)]), commitNode(d, repo.name, v, credit?.author)]} />
      <div className="crumbs">
        <IntentLink href={codePath(d, repo.name)}>{repo.name}</IntentLink> <span>/</span> <span>commit</span> <span className="sha">{v.sha.slice(0, 10)}</span>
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
      {body && (
        <section className="card pad" style={{ marginTop: 20 }}>
          <pre className="value-block" style={{ whiteSpace: "pre-wrap" }}>{body.length > 8000 ? body.slice(0, 7999) + "…" : body}</pre>
        </section>
      )}
      <ChangeReview
        initial={change}
        source={{ swarm: d.id, repo: repo.name, from: v.parent, to: v.sha }}
        defaultLabel="This commit"
        browse={`${swarmPath(d)}/code/${encodeURIComponent(repo.name)}`}
        browsable
        store={`${d.id}/commit`}
        railLabel="This commit"
        rail={
          <section className="card pad">
            <h2 className="card-title">This commit</h2>
            <dl className="kv plain rules">
              <dt>Commit</dt>
              <dd className="mono">{v.sha.slice(0, 12)}</dd>
              <dt>Parent</dt>
              <dd className="mono">
                {v.parent ? <IntentLink href={commitPath(d, repo.name, v.parent)}>{v.parent.slice(0, 12)}</IntentLink> : "none, the first"}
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
            <p style={{ marginTop: 12, display: "grid", gap: 6 }}>
              <IntentLink href={codePath(d, repo.name, v.sha)} className="more">
                browse the files at this commit →
              </IntentLink>
              {credit?.task && (
                <IntentLink href={`${taskPath(d, credit.task)}/changes`} className="more">
                  read its task&apos;s review →
                </IntentLink>
              )}
            </p>
          </section>
        }
      />
    </div>
  );
}
