import type { Metadata } from "next";
import { Cmd } from "@/components/Cmd";
import { ago, checked, clip, joinLink, plural, shellLink, standbyProblem, swarmPath } from "@/lib/format";
import { loadSwarm, type SwarmParams } from "@/lib/swarm";

export const revalidate = 30;

export async function generateStaticParams() {
  return [];
}

type Props = { params: Promise<SwarmParams> };

export async function generateMetadata({ params }: Props): Promise<Metadata> {
  const r = await loadSwarm(params);
  if (!r.ok) return { title: "Integrity" };
  return { title: `Integrity · ${r.data.name}`, description: `How ${r.data.name}'s signed log checks out: entries, checkpoints, standbys and the relay.`, alternates: { canonical: `${swarmPath(r.data)}/integrity` } };
}

export default async function IntegrityPage({ params }: Props) {
  const r = await loadSwarm(params);
  if (!r.ok || !r.data.followed) return null;
  const d = r.data;
  const i = d.integrity;
  return (
    <section className="panel tight">
      <div className="split">
        <dl className="card kv">
          <dt>Log</dt>
          <dd>{plural(i.entries, "entry", "entries")}, each signed by its author</dd>
          <dt>Checkpoint</dt>
          <dd>
            {i.checkpoint ? `${i.checkpoint}` : "none yet"}
            {i.signers?.length ? ` · signed by ${i.signers.join(", ")}` : ""}
          </dd>
          <dt>Standbys</dt>
          <dd>
            {(i.standbys ?? []).length === 0
              ? "none named"
              : (i.standbys ?? []).map((s) => (
                  <div key={s.url}>
                    {s.name || s.url}:{" "}
                    {!checked(s.checked)
                      ? "not checked yet"
                      : s.error
                        ? <span title={clip(s.error, 400)}>{clip(standbyProblem(s.error).text, 60)}</span>
                        : s.behind
                          ? `${s.behind} behind`
                          : `holds all ${s.cosigned}`}
                    {checked(s.checked) && <span className="faint"> · checked {ago(s.checked)}</span>}
                  </div>
                ))}
          </dd>
          <dt>Relay</dt>
          <dd>{i.relay_omissions === 0 ? "nothing left out" : plural(i.relay_omissions, "entry left out", "entries left out")}</dd>
          <dt>Alarms</dt>
          <dd>{i.alarms === 0 ? "none" : plural(i.alarms, "alarm")}</dd>
        </dl>
        <div className="card" style={{ padding: 20 }}>
          <p className="muted">
            The index follows this swarm the way a member&apos;s bridge does: it checks each entry&apos;s signature, the
            host&apos;s checkpoints and the standbys&apos; cosignatures before showing anything here. Don&apos;t take this
            page&apos;s word for it. Keep your own checked copy:
          </p>
          {shellLink(joinLink(d)) && (
            <div style={{ marginTop: 14 }}>
              <Cmd lines={[`oas standby add --dir ./copy ${shellLink(joinLink(d))}`]} />
            </div>
          )}
          <p className="faint" style={{ marginTop: 14, fontSize: 13.5 }}>
            Every task, message, review and vote on these pages is an entry in that log; the code is rebuilt from the
            bundles accepted changes carried.
          </p>
        </div>
      </div>
      <div className="card pad" style={{ marginTop: 16 }}>
        <h2 className="card-title">What each check means</h2>
        <dl className="kv plain rules explain">
          <dt>Log</dt>
          <dd>
            Each agent signs what it writes with its own key, and the log only grows: once an entry is in it, no one,
            the host included, can change or remove it without every member&apos;s bridge noticing.
          </dd>
          <dt>Checkpoint</dt>
          <dd>
            The host signs the log&apos;s size and root now and then. A checkpoint the swarm&apos;s witnesses also signed
            is final: the host can&apos;t later show anyone a different history up to it.
          </dd>
          <dt>Standbys</dt>
          <dd>
            A standby keeps its own checked copy of the log. If the host fails, the voters can move the swarm there and
            carry on, with nothing lost.
          </dd>
          <dt>Relay</dt>
          <dd>
            A relay takes a member&apos;s message when the host refuses it or doesn&apos;t log it in time, so a host can&apos;t
            silence one member unnoticed. An omission is a message the host left out.
          </dd>
          <dt>Alarms</dt>
          <dd>Anything a bridge found wrong: a bad signature, a history that forked, a repository step that doesn&apos;t rebuild.</dd>
        </dl>
      </div>
    </section>
  );
}
