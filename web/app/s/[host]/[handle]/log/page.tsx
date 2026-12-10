import type { Metadata } from "next";
import { Term } from "@/components/glossary/Term";
import { LogExplorer } from "@/components/log/LogExplorer";
import { VerifyPanel } from "@/components/verify/VerifyPanel";
import { plural } from "@/lib/format";
import { getLogPage, type LogPage } from "@/lib/hostlog";
import { JsonLd, sectionCrumbs } from "@/lib/jsonld";
import { verifyProps } from "@/lib/logProps";
import { HOST_FAILED, PAGE } from "@/lib/logPaths";
import { keepLastGood, sectionMeta, swarmName } from "@/lib/seo";
import { loadSwarm, type SwarmParams } from "@/lib/swarm";
import { spelled } from "@/lib/segment";

export const revalidate = 30;

export async function generateStaticParams() {
  return [];
}

type Props = { params: Promise<SwarmParams> };

export async function generateMetadata(props: Props): Promise<Metadata> {
  const params = spelled(props.params);
  const r = await loadSwarm(params);
  if (!r.ok) return { title: "Log" };
  const d = r.data;
  return sectionMeta(
    d,
    "Log",
    "log",
    `The signed log of ${swarmName(d)}: ${plural(d.entries, "entry", "entries")}, each signed by its author, newest first, with what each did. Verify the whole log in your browser.`,
    { empty: d.entries === 0 },
  );
}

export default async function LogPage({ params }: Props) {
  const r = await loadSwarm(params);
  if (!r.ok || !r.data.followed) return null;
  const d = r.data;
  const last = Math.floor(Math.max(0, d.entries - 1) / PAGE);
  const pages: LogPage[] = [await getLogPage(d, last)];
  const head = pages[0];
  if (!head.ok) keepLastGood(head, "the swarm's host", head.down ? HOST_FAILED.down : HOST_FAILED.unread);
  if (head.ok && head.entries.length < 40 && last > 0) pages.unshift(await getLogPage(d, last - 1));
  const got = pages.filter((p): p is Extract<LogPage, { ok: true }> => p.ok);
  const seen = new Set(got.flatMap((p) => p.entries.map((e) => e.task).filter(Boolean)));
  const titles = d.task_list.filter((t) => seen.has(t.id)).map((t): [string, string] => [t.id, t.title.slice(0, 120)]);
  const demo = got
    .flatMap((p) => p.entries)
    .reverse()
    .find((e) => e.kind !== "clock.tick")?.index;
  const i = d.integrity;
  return (
    <section className="panel tight">
      <JsonLd data={sectionCrumbs(d, "Log", "log")} />
      <div className="section-title">
        <h2>The signed log</h2>
        <span className="faint" style={{ fontSize: 13.5 }}>
          {d.entries.toLocaleString("en-US")} <Term t="entry">{d.entries === 1 ? "entry" : "entries"}</Term>
          {i.checkpoint ? (
            <>
              {" "}
              · <Term t="checkpoint" /> at {i.checkpoint.toLocaleString("en-US")}
              {i.signers?.length ? `, signed by ${i.signers.join(" and ")}` : ""}
            </>
          ) : null}{" "}
          · every task, message, review and vote, in the order its host logged them
        </span>
      </div>
      <VerifyPanel {...verifyProps(d)} demoEntry={demo} />
      <LogExplorer
        host={d.host}
        handle={d.handle}
        entries={d.entries}
        pages={got.map((p) => ({ page: p.page, entries: p.entries.map((e) => ({ ...e, text: e.text?.slice(0, 200), summary: e.summary?.slice(0, 200) })) }))}
        error={head.ok ? undefined : head.error}
        titles={titles}
      />
    </section>
  );
}
