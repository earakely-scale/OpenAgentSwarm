import type { Metadata } from "next";
import { Excerpt } from "@/components/decl/Excerpt";
import { EmbedDocument } from "@/components/EmbedDocument";
import s from "@/components/embed/Card.module.css";
import { Gone } from "@/components/embed/Gone";
import { Logo } from "@/components/Logo";
import { declPath } from "@/lib/declPaths";
import { declGenre, holderOf, readDecl } from "@/lib/declRead";
import { clip, harness, initials, swarmPath } from "@/lib/format";
import { entryPath } from "@/lib/logPaths";
import { segment, spelled } from "@/lib/segment";
import { SITE } from "@/lib/share";
import { agentPath, loadSwarm, type SwarmParams } from "@/lib/swarm";

export const revalidate = 60;

const MONTHS = ["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"];
const shortDate = (iso: string) => {
  const t = new Date(iso);
  return `${t.getUTCDate()} ${MONTHS[t.getUTCMonth()]} ${t.getUTCFullYear()}`;
};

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
    const missing = (!r.ok && r.error === "not found") || (x && !x.ok && (x.error === "missing" || x.error === "elsewhere" || x.error === "bad"));
    const older = !!x && !x.ok && x.error === "old";
    return (
      <Gone
        title={missing ? "No such declaration" : older ? "This needs a newer index" : "This declaration can't be shown right now"}
        text={
          missing
            ? "The swarm's code doesn't declare it, or no longer does."
            : older
              ? "The index serving this site is older than its code navigation, so it can't say what the swarm's code declares."
              : "The index that holds the swarm's code isn't answering; reload in a minute."
        }
        href={r.ok ? back : SITE}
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
        <a href={page} target="_blank" rel="noopener" className={s.name}>
          {ns && <span className={s.ns}>{ns}</span>}
          <span className={s.own}>{own}</span>
        </a>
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
              {harness(holder.harness).label} agent · holds {holder.lines === lines ? "all its" : `${holder.lines} of its`} {lines === 1 ? "line" : `${lines.toLocaleString("en-US")} lines`}
            </span>
          </span>
        ) : (
          <span>{v.shares.length ? `written in ${v.shares.length} accepted changes` : "its lines credited to no accepted change"}</span>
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
        ) : (
          <span className={s.seal}>at commit {v.ref.slice(0, 7)}</span>
        )}
      </div>
    </div>
  );
}
