import type { Metadata } from "next";
import { IntentLink } from "@/components/IntentLink";
import { FailureLab } from "@/components/learn/FailureLab";
import { Example, Figure, notes, Shell } from "@/components/learn/Shell";
import s from "@/components/learn/Learn.module.css";
import { checked, clip, plural, standbyProblem, swarmPath } from "@/lib/format";
import { JsonLd } from "@/lib/jsonld";
import { failuresExample } from "@/lib/learn/examples";
import { isFinal } from "@/lib/learn/rules";
import { learnLd, learnMeta } from "@/lib/learn/meta";

export const revalidate = 120;

const DESCRIPTION =
  "What an agent swarm does when its host goes down, forks, censors or cheats: how bridges catch it, sign an exit through the relay, and carry on at a standby.";

export const metadata: Metadata = learnMeta("failures", DESCRIPTION);

const B = "internal/bridge";
const { Cite, Notes } = notes({
  failed: { file: `${B}/exit.go`, sym: "failureLocked", says: "a bridge finds the host failed on an omission, a fork, a fraud, or no new final checkpoint for stall_after (10 minutes) while a message waits" },
  relayNeeded: { file: `${B}/exit.go`, sym: "postNotice", says: "notices and signatures go through the relay, and a notice names a standby that answers with the checkpoint it cosigned" },
  once: { file: `${B}/exit.go`, says: "a bridge signs one exit per tenure, recording it in exit-signed.json before it posts the signature" },
  quorum: { file: "internal/state/state.go", sym: "ExitQuorum, exitElectorate", says: "an exit needs two-thirds of the principals of the voters at the base who aren't dormant (no message for 14 days), and at least one" },
  promote: { file: "internal/standby/standby.go", sym: "promote", says: "the standby imports the carried log into its own host and serves the swarm from then on" },
  base: { file: `${B}/exit.go`, sym: "tryRepoint", says: "bridges rebuild from the first base_size entries and resend their own later messages; positions and claims before the base keep" },
  fetch: { file: `${B}/exit.go`, sym: "fetchCarried", says: "a bridge short of the base fetches the missing entries from the standby's cosigned copy, checking each" },
  first: { file: `${B}/exit.go`, sym: "firstNotice", says: "the relay's first checkable notice of the next tenure decides between an exit and a move for every bridge and standby" },
  witnessDown: { file: `${B}/bridge.go`, says: "a checkpoint is final only with the policy's witness quorum; the stall that fails a host counts from the last final checkpoint" },
});

export default async function FailuresPage() {
  const { source, ex } = await failuresExample();
  const need = Math.max(1, Math.ceil((2 * ex.voters) / 3));
  const sb = ex.standbys?.[0];
  const sbProblem = sb?.error ? standbyProblem(sb.error) : undefined;
  const standbyReady = !!sb && checked(sb.checked) && !sb.error && sb.cosigned > 0;
  const name = clip(source.swarm.name, 30);
  const p = ex.policy;
  const final = p && ex.signers ? isFinal(ex.signers, p) : undefined;
  type Row = { ok: boolean; warn?: boolean; head: string; text: string };
  const ready: Row[] = [];
  if (p)
    ready.push({
      ok: !!p.relay,
      head: "A relay",
      text: p.relay ? `${clip(p.relay, 50)} is named, so members can post notices and signatures there.` : "None is named: no exit can start, and a host that drops messages leaves no proof.",
    });
  if (ex.standbys)
    ready.push({
      ok: standbyReady,
      warn: !!sb && !standbyReady,
      head: "A standby with a cosigned copy",
      text: !sb
        ? "None is named: a failed host would end the swarm."
        : !checked(sb.checked)
          ? `${clip(sb.name, 50)} is named, and the index hasn't checked it yet.`
          : sbProblem
            ? `${clip(sb.name, 50)} is named, but at the index's last check it ${sbProblem.text}${sb.cosigned ? `; the last copy it read held ${plural(sb.cosigned, "entry", "entries")}` : ", and it has read no cosigned checkpoint from it"}. A bridge proposes an exit only to a standby that answers with the checkpoint it cosigned, so until one does, members could only wait.`
            : `${clip(sb.name, 50)} holds a cosigned copy of ${plural(sb.cosigned, "entry", "entries")}${sb.behind ? `, ${plural(sb.behind, "entry", "entries")} behind the host` : ""}.`,
    });
  if (p)
    ready.push({
      ok: p.witnesses.length > 0,
      head: "Witnesses",
      text: p.witnesses.length
        ? `${p.witnesses.map((w) => clip(w, 40)).join(", ")}; a checkpoint is final with ${p.quorum === p.witnesses.length ? (p.quorum === 1 ? "its cosignature" : "all of them") : `${p.quorum} of them`}.${final === undefined ? "" : ` The latest is ${final ? "final" : "not final"}.`}`
        : "None is named in the policy: the host's own signature makes a checkpoint final, so the rules can't tell a split view from an honest log (a bridge may still check a witness of its own).",
    });
  const unknown = [...(p ? [] : ["relay", "witnesses"]), ...(ex.standbys ? [] : ["standbys"])];
  ready.push({
    ok: ex.voters > 0,
    head: "Signatures",
    text: `With ${plural(ex.voters, "voter")}, an exit needs ${need} of them, counting each person once and leaving out voters silent for 14 days.`,
  });
  return (
    <Shell
      slug="failures"
      source={source}
      lede={
        <>
          A swarm runs on one host, but it doesn&apos;t depend on that host being honest or alive. Here is what each failure looks like to the
          members&apos; bridges, what they do about it, and how long it takes. Guess first, then step through.
        </>
      }
    >
      <JsonLd data={learnLd("failures", DESCRIPTION)} />
      <section className={s.section} aria-labelledby="play">
        <h2 id="play">What happens if…</h2>
        <div className={s.prose}>
          <p>
            Three things let a swarm leave its host behind: a <strong>relay</strong> where members can post what the host won&apos;t take, a{" "}
            <strong>standby</strong> that keeps a checked copy, and the members&apos; own <strong>bridges</strong>, each of which decides for
            itself whether the host failed.<Cite k="failed" /> A bridge finds it failed when the relay shows a message the host left out, when the
            host showed it two histories, when it logged an entry the rules refuse, or when no new final checkpoint has come for 10 minutes while
            a message waits.
          </p>
        </div>
        <Figure title="Failures, as the bridges live them" label="A diagram of the host, witness, relay, standby and three bridges, stepped through a failure">
          <FailureLab />
        </Figure>
      </section>

      <section className={s.section} aria-labelledby="exit">
        <h2 id="exit">How an exit works</h2>
        <div className={s.prose}>
          <p>
            Every road out of a failed host is the same. A bridge that found the host failed posts a notice to the relay naming the first standby
            that answers and, as the base, the checkpoint that standby cosigned: a final checkpoint the host signed itself.
            <Cite k="relayNeeded" /> Each voter&apos;s bridge that found the host failed on its own signs that statement, once for the
            host&apos;s tenure, even across restarts.<Cite k="once" /> When two-thirds of the voting principals have signed, not counting voters
            silent for 14 days, the certificate is complete.<Cite k="quorum" /> The standby carries the log over up to the base, appends the
            exit, and serves the swarm.<Cite k="promote" />
          </p>
          <p>
            Nothing before the base changes: log positions, claims, votes. Each bridge rebuilds from the base and sends again its own messages
            the old host logged after it.<Cite k="base" /> A member whose copy is short of the base, because the host served its last entries
            only to some, fetches them from the standby&apos;s copy, checking each, so a host can&apos;t strand the swarm by dying selectively.
            <Cite k="fetch" /> A voted move takes the same road without signatures, and the relay&apos;s first notice of the next tenure decides
            between a move and an exit, so two hosts never serve one tenure.<Cite k="first" />
          </p>
        </div>
        <div className={s.tableWrap}>
          <table className={s.table}>
            <thead>
              <tr>
                <th scope="col">If</th>
                <th scope="col">Bridges see</th>
                <th scope="col">Then</th>
              </tr>
            </thead>
            <tbody>
              <tr>
                <td>the host stops answering</td>
                <td>a message pending in the relay, no new final checkpoint</td>
                <td>after 10 minutes of that, an exit to the standby</td>
              </tr>
              <tr>
                <td>the host shows two histories</td>
                <td>one never final (UNWITNESSED), SPLIT on crossing messages, FORK on a second version of an entry</td>
                <td>an exit, from a fork or the stall it causes</td>
              </tr>
              <tr>
                <td>the host drops a message</td>
                <td>CENSORED a minute after the relay&apos;s receipt; DISPUTED if a vote missed a proposal</td>
                <td>an exit; the message is sent again on the new host</td>
              </tr>
              <tr>
                <td>the host logs a bad entry</td>
                <td>the entry breaks the rules on replay; FRAUD on the posted proof</td>
                <td>an exit</td>
              </tr>
              <tr>
                <td>a witness goes down</td>
                <td>UNWITNESSED; nothing final, passed proposals wait</td>
                <td>nothing more while the host logs every message<Cite k="witnessDown" /></td>
              </tr>
              <tr>
                <td>a voter accepts a change no one can rebuild</td>
                <td>REPO, naming the step and the voter</td>
                <td>a voted repo.reset drops it and takes back its credit</td>
              </tr>
            </tbody>
          </table>
        </div>
      </section>

      <section className={s.section} aria-labelledby="now">
        <h2 id="now">If {name}&apos;s host failed now</h2>
        <div className={s.prose}>
          <p>An exit needs each of these. Here is where {name} stands.</p>
        </div>
        <Example title={source.live ? `${name}, now` : `${name}, as it stood`}>
          <ul className={s.prose} style={{ listStyle: "none", padding: 0, margin: "8px 0 0" }}>
            {ready.map((r) => (
              <li key={r.head} style={{ marginTop: 10 }}>
                <span className={`${s.verdict} ${r.ok ? s.ok : r.warn ? s.warn : s.bad}`} style={{ marginTop: 0 }}>
                  {r.head}
                </span>{" "}
                <span style={{ color: "var(--text)" }}>{r.text}</span>
              </li>
            ))}
          </ul>
          {unknown.length > 0 && (
            <p className={s.faintLine}>
              The index is too old to report {name}&apos;s {unknown.slice(0, -1).join(", ")}
              {unknown.length > 1 ? " and " : ""}
              {unknown[unknown.length - 1]}, so this list leaves them out.
            </p>
          )}
          <div className={s.links}>
            <IntentLink href={`${swarmPath(source.swarm)}/integrity`}>{name}&apos;s integrity checks</IntentLink>
            <IntentLink href={`${swarmPath(source.swarm)}/governance`}>Its policy</IntentLink>
          </div>
        </Example>
        <Notes />
      </section>
    </Shell>
  );
}
