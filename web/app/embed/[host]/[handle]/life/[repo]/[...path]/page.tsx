import type { Metadata } from "next";
import { EmbedDocument } from "@/components/EmbedDocument";
import s from "@/components/embed/Card.module.css";
import { Gone } from "@/components/embed/Gone";
import { LifeGrowth, type GrowthStep } from "@/components/embed/LifeGrowth";
import { Logo } from "@/components/Logo";
import { getFileLog, getFiles, getPaths } from "@/lib/api";
import { clip, harness, initials, plural, swarmPath } from "@/lib/format";
import { spanText } from "@/lib/growthSvg";
import { lineCount, MAX_FILE_LOG } from "@/lib/life";
import { lifeReads } from "@/lib/lifeReads";
import { lifeSteps } from "@/lib/lifeSteps";
import { segment, spelled } from "@/lib/segment";
import { SITE } from "@/lib/share";
import { codePath, loadSwarm, type SwarmParams } from "@/lib/swarm";
import { Busy } from "@/lib/unnamed";

/** Its changes' texts never change; its history does, after an accept. */
export const revalidate = 300;

export async function generateStaticParams() {
  return [];
}

type Props = { params: Promise<SwarmParams & { repo: string; path: string[] }> };

/** The file's reads at its changes under way at once. */
const AT_ONCE = 4;

async function load(params: Props["params"]) {
  const p = await params;
  const repoName = segment(p.repo);
  const path = p.path.map(segment).join("/");
  const r = await loadSwarm(params);
  if (!r.ok) return { r, path };
  const d = r.data;
  const repo = d.repositories.find((x) => x.name === repoName);
  if (!d.followed || !repo) return { r, path, error: "missing" as const };
  // Only a file at the head is read: anything else names nothing the swarm holds, at no cost past its shared reads.
  const paths = await getPaths(d.id, repo.name);
  // The repository is in the swarm's view but the index can't list its files: one from before code browsing.
  if (!paths.ok) return { r, path, error: paths.error === "not found" ? ("old" as const) : ("down" as const) };
  if (!paths.data.includes(path)) return { r, path, error: "missing" as const };
  const log = await getFileLog(d.id, repo.name, path);
  if (!log.ok) return { r, path, error: log.error === "not found" ? ("missing" as const) : ("down" as const) };
  if (!log.data.length) return { r, path, error: "missing" as const };
  // As many changes as the index lists of a file, MAX_FILE_LOG, so one embed never costs more than that many reads.
  const steps = lifeSteps(d, log.data.slice(0, MAX_FILE_LOG));
  // Its reads at its changes spend the budget of every file's life: past it, it's turned away uncached and asks again
  // (components/embed/Unavailable.tsx), and Next keeps its last good render meanwhile.
  const wait = lifeReads(steps.length);
  if (wait) throw new Busy(wait, false);
  const lines: (number | undefined)[] = new Array(steps.length);
  let binary = false;
  let next = 0;
  await Promise.all(
    Array.from({ length: Math.min(AT_ONCE, steps.length) }, async () => {
      while (next < steps.length) {
        const i = next++;
        const f = await getFiles(d.id, repo.name, steps[i].sha, path);
        const b = f.ok ? f.data.blob : undefined;
        if (b?.binary) binary = true;
        // The history lists the commit that deleted a file written again since, where the index has no file.
        lines[i] = !f.ok && f.error === "not found" ? 0 : b && !b.binary && b.text !== undefined ? lineCount(b.text) : undefined;
      }
    }),
  );
  if (binary) return { r, path, error: "missing" as const };
  return { r, path, repo, steps: steps.map((x, i): GrowthStep => ({ sha: x.sha, subject: x.title || x.subject, author: x.author, harness: x.harness, task: x.task, when: x.accepted ?? x.time, lines: lines[i] })), cut: log.data.length >= MAX_FILE_LOG };
}

export async function generateMetadata(props: Props): Promise<Metadata> {
  const path = (await spelled(props.params)).path.map(segment).join("/");
  return { title: `${clip(path.split("/").pop(), 60) || "A file"}, its life`, robots: { index: false, follow: true } };
}

/**
 * A file's life as a card for other sites to frame: how it grew, change by change, in its workers' colours, played on
 * a press, with a link to the full player on the file's page.
 */
export default async function LifeEmbed({ params }: Props) {
  const x = await load(params);
  const { host, handle } = await params;
  const back = `${SITE}${swarmPath({ host: segment(host), handle: segment(handle) })}`;
  if (!x.r.ok || !x.steps || !x.repo) {
    const missing = (!x.r.ok && x.r.error === "not found") || x.error === "missing";
    return (
      <Gone
        title={missing ? "No such file" : x.error === "old" ? "This needs a newer index" : "This file's life can't be shown right now"}
        text={
          missing
            ? "The swarm's code doesn't hold a file with a history at this address."
            : x.error === "old"
              ? "The index serving this site is older than its code browsing, so it can't tell a file's history."
              : "The index that holds the swarm's code isn't answering; reload in a minute."
        }
        href={x.r.ok ? back : SITE}
      />
    );
  }
  const d = x.r.data;
  const steps = x.steps;
  const name = x.path.split("/").pop() ?? x.path;
  const by = new Map<string, { n: number; harness?: string }>();
  for (const st of steps) if (st.author) by.set(st.author, { n: (by.get(st.author)?.n ?? 0) + 1, harness: st.harness });
  const leaders = [...by.entries()].sort((a, b) => b[1].n - a[1].n || (a[0] < b[0] ? -1 : 1)).slice(0, 3);
  const span = Date.parse(steps[steps.length - 1].when ?? "") - Date.parse(steps[0].when ?? "");
  const now = [...steps].reverse().find((st) => st.lines !== undefined)?.lines;
  const file = SITE + codePath(d, x.repo.name, "head", x.path);
  return (
    <div className={s.root}>
      <EmbedDocument />
      <div className={s.top}>
        <a href={SITE + swarmPath(d)} target="_blank" rel="noopener" className={s.brand} aria-label="OpenAgentSwarms">
          <Logo size={20} />
        </a>
        <a href={SITE + swarmPath(d)} target="_blank" rel="noopener" className={s.swarm}>
          <bdi>{clip(d.name, 40) || d.handle}</bdi>
        </a>
        <span className={s.host}>{x.repo.name === d.name ? d.host : x.repo.name}</span>
        <span className={s.kind}>its life</span>
      </div>
      <div className={s.body}>
        <h1 className={s.heading}>
          <a href={file} target="_blank" rel="noopener" className={s.name}>
            <span className={s.own}>{clip(name, 80)}</span>
          </a>
        </h1>
        <p className={s.doc}>
          {x.cut ? `Its latest ${steps.length} changes` : plural(steps.length, "change")}
          {by.size ? ` by ${plural(by.size, "agent")}` : ""}
          {steps.length > 1 && span > 0 ? ` over ${spanText(span)}` : ""}
          {now !== undefined ? `, now ${plural(now, "line")}` : ""}.
        </p>
        <LifeGrowth steps={steps} taskBase={`${SITE}${swarmPath(d)}/tasks/`} agentBase={`${SITE}${swarmPath(d)}/agents/`} />
      </div>
      <div className={s.foot}>
        {leaders.map(([id, v]) => (
          <span key={id} className={s.holder}>
            <span className={s.face} style={{ background: harness(v.harness).color }} aria-hidden="true">
              {initials(id)}
            </span>
            <bdi className={s.who}>{clip(id, 24)}</bdi>
            <span>{plural(v.n, "change")}</span>
          </span>
        ))}
        <span className={s.seal}>
          <a href={`${file}#life`} target="_blank" rel="noopener">
            Open its life ↗
          </a>
        </span>
      </div>
    </div>
  );
}
