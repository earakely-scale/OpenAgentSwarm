import type { Metadata } from "next";
import { Excerpt } from "@/components/decl/Excerpt";
import { EmbedDocument } from "@/components/EmbedDocument";
import s from "@/components/embed/Card.module.css";
import { Gone } from "@/components/embed/Gone";
import { Logo } from "@/components/Logo";
import { getDiscussion } from "@/lib/api";
import { DECL_FAILED, declPath } from "@/lib/declPaths";
import { declGenre, holderOf, readDecl, type DeclView } from "@/lib/declRead";
import { clip, harness, initials, plural, swarmPath } from "@/lib/format";
import { entryPath } from "@/lib/logPaths";
import { segment, spelled } from "@/lib/segment";
import { keepLastGood } from "@/lib/seo";
import { SITE } from "@/lib/share";
import { agentPath, loadSwarm, type SwarmParams } from "@/lib/swarm";
import type { Detail } from "@/lib/types";
import { lapsed, latestVerdict } from "@/lib/verdict";

export const revalidate = 60;

const MONTHS = ["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"];
const shortDate = (iso: string) => {
  const t = new Date(iso);
  return `${t.getUTCDate()} ${MONTHS[t.getUTCMonth()]} ${t.getUTCFullYear()}`;
};

/**
 * The founder's latest independent check of the repository, as the swarm's header shows it, and whether it covers the
 * declaration as cited: a check of a head at or after the accept that last changed its lines, or one before it.
 */
async function checkOf(d: Detail, v: DeclView) {
  const posts = await getDiscussion(d.id, 100, false);
  const verdict = posts.ok ? latestVerdict(d, posts.data) : undefined;
  if (!verdict || (verdict.repo && verdict.repo !== v.repo)) return undefined;
  const commits = d.repositories.find((r) => r.name === v.repo)?.commits ?? [];
  const checked = commits.findIndex((c) => c.sha.startsWith(verdict.head));
  const cited = commits.findIndex((c) => c.sha === (v.last?.head ?? v.ref));
  return { ...verdict, old: lapsed(verdict), covers: checked < 0 || cited < 0 ? undefined : checked <= cited };
}

export async function generateStaticParams() {
  return [];
}

type Props = { params: Promise<SwarmParams & { repo: string; name: string }> };

async function load(params: Props["params"]) {
  const p = await params;
  const r = await loadSwarm(params);
  if (!r.ok) return { r, name: segment(p.name) };
  return { r, name: segment(p.name), x: await readDecl(r.data, segment(p.repo), segment(p.name)) };
}

export async function generateMetadata(props: Props): Promise<Metadata> {
  const { r, name, x } = await load(spelled(props.params));
  return { title: x?.ok && r.ok ? `${clip(x.view.sym.full, 60)}, in ${clip(r.data.name, 30)}` : clip(name, 60) || "A declaration", robots: { index: false, follow: true } };
}

/**
 * A declaration as a card for other sites to frame: its name and statement, who holds its lines, its swarm, and the
 * log entry that last accepted them, each a link back that opens in a new tab.
 */
export default async function DeclEmbed({ params }: Props) {
  const { r, x } = await load(params);
  const { host, handle } = await params;
  const back = `${SITE}${swarmPath({ host: segment(host), handle: segment(handle) })}`;
  if (!r.ok || !x?.ok) {
    const missing = (!r.ok && r.error === "not found") || (x && !x.ok && (x.error === "missing" || x.error === "bad"));
    const older = !!x && !x.ok && x.error === "old";
    const reading = !!x && !x.ok && x.error === "busy";
    // A card the index can't read just now keeps its last good render on the sites that frame it, or says why it has
    // none (components/embed/Unavailable.tsx) and asks again.
    if (x && !x.ok && !missing && !older) keepLastGood(x, "a declaration's card", reading ? DECL_FAILED.busy : DECL_FAILED.down);
    return (
      <Gone
        title={missing ? "No such declaration" : older ? "This needs a newer index" : reading ? "Catching up with the latest change" : "This declaration can't be shown right now"}
        text={
          missing
            ? "The swarm's code doesn't declare it, or no longer does."
            : older
              ? "The index serving this site is older than its code navigation, so it can't say what the swarm's code declares."
              : reading
                ? "The index is still reading the swarm's code at its latest accepted change. This card asks again in a few seconds."
                : "The index that holds the swarm's code isn't answering. This card asks again every minute."
        }
        href={r.ok ? back : SITE}
        refresh={missing || older ? undefined : reading ? 10 : 60}
      />
    );
  }
  const d = r.data;
  const v = x.view;
  const sym = v.sym;
  const own = sym.name && sym.full.endsWith(sym.name) ? sym.name : (sym.full.split(".").pop() ?? sym.full);
  const ns = sym.full.slice(0, sym.full.length - own.length);
  const holder = holderOf(v);
  const page = SITE + declPath(d, v.repo, sym.full);
  const lines = v.shares.reduce((n, x) => n + x.lines, 0) + v.unknown;
  const check = await checkOf(d, v);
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
        <span className={s.host}>{d.host}</span>
        <span className={s.kind}>{declGenre(sym)}</span>
      </div>
      <div className={s.body}>
        <h1 className={s.heading}>
          <a href={page} target="_blank" rel="noopener" className={s.name}>
            {ns && <span className={s.ns}>{ns}</span>}
            <span className={s.own}>{own}</span>
          </a>
        </h1>
        {sym.signature && (
          <div className={s.sig}>
            <Excerpt text={sym.signature} path={sym.path} />
          </div>
        )}
        {sym.doc && (
          <p className={s.doc}>
            {clip(sym.doc, 220)
              .split("`")
              .map((part, i, all) => (i % 2 === 1 && i < all.length - 1 ? <code key={i}>{part}</code> : part))}
          </p>
        )}
        {check && (
          <p className={`${s.check} ${check.old ? "" : check.ok ? s.passed : s.failed}`}>
            <span className={s.mark} aria-hidden="true">
              {check.old ? "○" : check.ok ? "✓" : "✕"}
            </span>
            <a href={`${SITE}${swarmPath(d)}/talk#post-${check.index}`} target="_blank" rel="noopener">
              {check.old ? "Last checked" : check.ok ? "Independently verified" : "Not verified"} at <span className={s.sha}>{check.head.slice(0, 7)}</span>
            </a>
            {check.checked && <span>· {shortDate(check.checked)}</span>}
            {check.old && <span>· {check.ok ? "verified" : "not verified"}</span>}
            {check.covers !== undefined && <span>· {check.covers ? (v.last ? "with its latest change" : "as it stands") : "before its latest change"}</span>}
          </p>
        )}
      </div>
      <div className={s.foot}>
        {holder ? (
          <span className={s.holder}>
            <span className={s.face} style={{ background: harness(holder.harness).color }} aria-hidden="true">
              {initials(holder.id)}
            </span>
            <a href={SITE + agentPath(d, holder.id)} target="_blank" rel="noopener" className={s.who}>
              <bdi>{clip(holder.id, 32)}</bdi>
            </a>
            <span>
              {harness(holder.harness).label} agent ·{" "}
              {holder.lines === lines ? (lines === 1 ? "holds its one line" : `holds all its ${plural(lines, "line")}`) : `holds ${holder.lines.toLocaleString("en-US")} of its ${plural(lines, "line")}`}
            </span>
          </span>
        ) : (
          <span>
            {!v.credited
              ? "its lines credited by no one: its file is past what the index credits"
              : v.shares.length
                ? `written in ${plural(v.shares.length, "accepted change")}`
                : "its lines brought by no accepted change"}
          </span>
        )}
        {v.last?.entry !== undefined ? (
          <span className={s.seal}>
            <span className={s.dot} aria-hidden="true" />
            <span>
              Accepted{v.last.reviewer ? ` by ${clip(v.last.reviewer, 24)}` : ""}
              {v.last.accepted ? `, ${shortDate(v.last.accepted)}` : ""} ·{" "}
              <a href={SITE + entryPath(d, v.last.entry)} target="_blank" rel="noopener">
                signed log #{v.last.entry.toLocaleString("en-US")}
              </a>
            </span>
          </span>
        ) : v.last ? (
          <span className={s.seal}>
            Accepted{v.last.reviewer ? ` by ${clip(v.last.reviewer, 24)}` : ""}
            {v.last.accepted ? `, ${shortDate(v.last.accepted)}` : ""} · commit {v.last.head.slice(0, 7)}
          </span>
        ) : (
          <span className={s.seal}>at commit {v.ref.slice(0, 7)}</span>
        )}
      </div>
    </div>
  );
}
