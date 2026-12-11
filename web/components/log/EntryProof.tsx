"use client";

import { useEffect, useState, type ReactNode } from "react";
import { hostApi, logPath } from "@/lib/logPaths";
import { utcStamp } from "@/lib/utc";
import { hex, unb64url } from "@/lib/verify/bytes";
import type { EntryCheck } from "@/lib/verify/entry";
import { standing, type Standing } from "@/lib/verify/standing";
import s from "./Entry.module.css";

type Props = {
  host: string;
  handle: string;
  swarm: string;
  index: number;
  id: string;
  /** The entry's message and the swarm's genesis, exactly as logged. */
  message: string;
  genesis: string;
  witnesses?: string[];
  /** The word tiles as the page marks its first use (a glossary Term the server renders). */
  tiles: ReactNode;
};

const fmt = (n: number) => n.toLocaleString("en-US");
const cut = (h: string, n = 10) => `${h.slice(0, n)}…`;
const range = (a: number, b: number) => (b - a === 1 ? `#${fmt(a)}` : `#${fmt(a)}–#${fmt(b - 1)}`);
const when = (t: number) => utcStamp(t * 1000, true);

type Pinned = { size: number; root: Uint8Array };

/** How often, and how many times, a link's checkpoint past the host's latest is asked about again: the host's answer
 * this page reads may be a few seconds older than the one the link was made from. */
const PAST_EVERY_MS = 10_000;
const PAST_TRIES = 6;

/**
 * The checkpoint an address pins, as a citation's link does: #checkpoint=<size>&root=<its root, base64url>, with any
 * stop, quote or bracket a copy took from the text around it. Null where it names none, "unread" where it names one
 * in a form this page can't read.
 */
function pinOf(hash: string): Pinned | null | "unread" {
  let h = hash;
  try {
    h = decodeURIComponent(hash);
  } catch {}
  if (!h.startsWith("#checkpoint=")) return null;
  const m = /^#checkpoint=(\d{1,15})&root=([A-Za-z0-9_-]{43})[.,;:!?)\]>'"]*$/.exec(h);
  const root = m ? unb64url(m[2]) : undefined;
  return m && root?.length === 32 ? { size: Number(m[1]), root } : "unread";
}

/** The headline for what the check found, and its tone: the entry's own verdict. What the link's checkpoint says is a
 * line of its own, since anyone can write a link's fragment and nothing signs it. */
function headline(st: Standing, c: EntryCheck, index: number): [string, "good" | "bad" | "neutral"] {
  const cp = c.checkpoint;
  const n = cp ? fmt(cp.size) : "";
  const hostSeal = c.seals.find((x) => x.role === "host");
  switch (st) {
    case "error":
      return [`The check couldn't finish: ${c.error}`, "neutral"];
    case "origin":
      return [`The host's checkpoint is for another log, ${cp && cp.origin.length > 72 ? cut(cp.origin, 72) : cp?.origin}, not this swarm's.`, "bad"];
    case "ahead":
      return [`Logged after the host's latest checkpoint, at ${n} entries: the next one will cover it. Checking again shortly.`, "neutral"];
    case "entry":
      return ["This entry doesn't check out against the host's log.", "bad"];
    case "genesis":
      return ["The swarm's first entry doesn't hash to its id, so the host key it names isn't this swarm's.", "bad"];
    case "host":
      return [
        hostSeal?.present
          ? `Its path reaches the root of the host's checkpoint of ${n} entries, but the host's signature on that checkpoint doesn't verify.`
          : `Its path reaches the root of the host's checkpoint of ${n} entries, but the checkpoint isn't signed with the key the genesis names.`,
        "bad",
      ];
    case "witness":
      return [`In the log the host signed as entry #${fmt(index)} of ${n}, but a witness's seal on that checkpoint doesn't verify.`, "bad"];
    case "moved":
      return [`Its path reaches the root of the host's checkpoint of ${n} entries. The host's signature is checked by verifying the whole log.`, "neutral"];
    case "signed":
      return [`In the log the host signed: entry #${fmt(index)} of ${n}.`, "good"];
  }
}

function Mark({ ok, pending }: { ok?: boolean; pending?: boolean }) {
  return <span className={`${s.mark} ${pending ? s.wait : ok ? s.yes : s.no}`} role="img" aria-label={pending ? "checking" : ok ? "checks out" : "fails"} />;
}

/**
 * The entry checked in this browser: its bytes against its id, its author's signature, then its audit path read from
 * the host's tiles, drawn as the climb from the entry to the root of the host's latest checkpoint, each step the
 * hash of the stretch of the log beside it, and the checkpoint's signatures.
 */
export function EntryProof({ host, handle, swarm, index, id, message, genesis, witnesses, tiles }: Props) {
  const [c, setC] = useState<EntryCheck | undefined>();
  const [failed, setFailed] = useState("");
  const [round, setRound] = useState(0);
  const [tries, setTries] = useState(0);
  /** The checkpoint the address pins: undefined until the address is read, null for none, "unread" for one it can't read. */
  const [pinned, setPinned] = useState<Pinned | null | "unread">();

  useEffect(() => {
    const read = () => {
      setPinned(pinOf(location.hash));
      setTries(0);
    };
    read();
    addEventListener("hashchange", read);
    return () => removeEventListener("hashchange", read);
  }, []);

  useEffect(() => {
    if (pinned === undefined) return;
    let live = true;
    Promise.all([import("@/lib/verify/entry"), import("@/lib/verify/source")])
      .then(([E, S]) => {
        const enc = new TextEncoder();
        return E.checkEntry(S.proxySource(hostApi({ host, handle })), {
          swarm,
          index,
          id,
          message: enc.encode(message),
          genesis: enc.encode(genesis),
          witnesses,
          pinned: pinned && pinned !== "unread" ? pinned : undefined,
        });
      })
      .then((r) => live && setC(r))
      .catch((e) => live && setFailed(String(e)));
    return () => {
      live = false;
    };
  }, [host, handle, swarm, index, id, message, genesis, witnesses, round, pinned]);

  useEffect(() => {
    if (!c?.ahead) return;
    const t = setTimeout(() => setRound((r) => r + 1), 10_000);
    return () => clearTimeout(t);
  }, [c]);

  const past = c?.pinned?.state === "past";
  useEffect(() => {
    if (!past || tries >= PAST_TRIES) return;
    const t = setTimeout(() => {
      setTries((n) => n + 1);
      setRound((r) => r + 1);
    }, PAST_EVERY_MS);
    return () => clearTimeout(t);
  }, [past, tries]);

  const cp = c?.checkpoint;
  const steps = c?.steps ?? [];
  const st = c && standing(c);
  const [said, tone] = c && st ? headline(st, c, index) : [failed ? `The check couldn't run: ${failed}` : "Checking this entry in your browser…", "neutral" as const];
  const witnessed = !!c && c.seals.some((x) => x.role === "witness") && c.seals.every((x) => x.ok);
  return (
    <div className={s.proof}>
      <p className={`${s.proofHead} ${tone === "good" ? s.good : tone === "bad" ? s.badHead : s.neutral}`} role="status">
        {said}
      </p>

      <ul className={s.checks}>
        <li>
          <Mark ok={c?.idOk} pending={!c} />
          <span>
            Its bytes hash to its id
            {c && <code className={s.h}> {cut(c.leaf, 16)}</code>}
          </span>
        </li>
        <li>
          <Mark ok={c?.signature} pending={!c} />
          <span>{c?.problem ? `Its message ${c.problem}` : "Its author's Ed25519 signature verifies"}</span>
        </li>
        {c && c.checkpoint && !c.originOk && (
          <li>
            <Mark ok={false} />
            <span>The host&apos;s checkpoint names another log than this swarm&apos;s</span>
          </li>
        )}
        {c && c.originOk && !c.ahead && !c.error && (
          <li>
            <Mark ok={c.rootOk} />
            <span>
              Its path of {steps.length} {steps.length === 1 ? "hash" : "hashes"} up the tree, from {c.tiles.length} of the host&apos;s {tiles}, reaches the checkpoint&apos;s root
            </span>
          </li>
        )}
        {c?.seals.map((x) => (
          <li key={`${x.role}-${x.name}`}>
            <Mark ok={x.ok} />
            <span>
              {x.role === "host"
                ? x.ok
                  ? `Signed by the host, ${x.name}, with the key the genesis names`
                  : x.present
                    ? `The signature of the host, ${x.name}, doesn't verify under the key the genesis names`
                    : `Not signed by the host, ${x.name}, with the key the genesis names`
                : x.ok
                  ? `Cosigned by the witness ${x.name}${x.time ? ` at ${when(x.time)}` : ""}`
                  : x.present
                    ? `The cosignature of ${x.name} doesn't verify`
                    : `Not cosigned by ${x.name} yet`}
            </span>
          </li>
        ))}
        {c?.pinned && (
          <li>
            <Mark ok={c.pinned.state === "held"} pending={c.pinned.state === "short" || (c.pinned.state === "past" && tries < PAST_TRIES)} />
            <span>
              {c.pinned.state === "held"
                ? `The checkpoint this link pins, of ${fmt(c.pinned.size)} entries with root ${cut(c.pinned.root, 12)}, is where the host's log ${c.checkpoint && c.checkpoint.size > c.pinned.size ? `of ${fmt(c.checkpoint.size)} still begins: the log grew past it and changed nothing in it` : "stands now"}`
                : c.pinned.state === "differs"
                  ? `This link's checkpoint, of ${fmt(c.pinned.size)} entries with root ${cut(c.pinned.root, 12)}, isn't one the host's log has: the host's first ${fmt(c.pinned.size)} entries hash to another root. The link may have been changed, or the host rewrote its log; compare its root with the citation's.`
                  : c.pinned.state === "past"
                    ? tries < PAST_TRIES
                      ? `This link pins a checkpoint of ${fmt(c.pinned.size)} entries, more than the ${c.checkpoint ? fmt(c.checkpoint.size) : ""} of the host's latest this page has read. Checking again shortly.`
                      : `This link pins a checkpoint of ${fmt(c.pinned.size)} entries, still more than the ${c.checkpoint ? fmt(c.checkpoint.size) : ""} of the host's latest: the link may have been changed, or the host's log went back; compare its root with the citation's.`
                    : `The checkpoint this link pins, of ${fmt(c.pinned.size)} entries, doesn't reach this entry`}
            </span>
          </li>
        )}
        {c && pinned === "unread" && (
          <li>
            <Mark pending />
            <span>This link names a checkpoint in a form this page can&apos;t read (#checkpoint=&lt;size&gt;&amp;root=&lt;root&gt;), so only the entry is checked</span>
          </li>
        )}
        {c && !c.genesisOk && (
          <li>
            <Mark ok={false} />
            <span>The swarm&apos;s first entry doesn&apos;t hash to its id</span>
          </li>
        )}
        {c && cp && c.originOk && cp.tenure > 0 && (
          <li>
            <Mark pending />
            <span>
              The swarm has moved host since its genesis; <a href={logPath({ host, handle })}>verifying the whole log</a> checks the new host&apos;s key.
            </span>
          </li>
        )}
      </ul>

      {c && cp && c.originOk && !c.ahead && !c.error && (
        <ol className={`${s.ladder}${c.rootOk ? ` ${s.lit}` : ` ${s.broke}`}`} aria-label={`The audit path from entry ${index} up to the root`}>
          <li className={s.end} style={{ "--k": steps.length + 1 } as React.CSSProperties}>
            <span className={s.knot} />
            <span>
              <b>root</b> <code className={s.h}>{cut(cp.root, 14)}</code>
            </span>
            <span className={s.note}>
              {!c.rootOk
                ? "not the root of the host's checkpoint"
                : st === "signed"
                  ? witnessed
                    ? "the root the host signed and its witness cosigned"
                    : "the root the host signed"
                  : "the root of the host's checkpoint"}
            </span>
          </li>
          {[...steps].reverse().map((st, k) => {
            const sib = (
              <span className={`${s.sib} ${st.side === "left" ? s.fromLeft : s.fromRight}`}>
                <span className={s.sibRange}>{range(st.from, st.to)}</span>
                <span className={s.note}>
                  {fmt(st.to - st.from)} {st.to - st.from === 1 ? "entry" : "entries"} · <code>{cut(hex(st.hash), 8)}</code>
                </span>
              </span>
            );
            return (
              <li key={k} className={s.rung} style={{ "--k": steps.length - k } as React.CSSProperties}>
                <span className={s.left}>{st.side === "left" && sib}</span>
                <span className={s.spine}>
                  <span className={`${s.knot} ${s.small}`} />
                  <code className={s.node}>{cut(hex(st.node), 6)}</code>
                </span>
                <span className={s.right}>{st.side === "right" && sib}</span>
              </li>
            );
          })}
          <li className={s.end} style={{ "--k": 0 } as React.CSSProperties}>
            <span className={s.knot} />
            <span>
              <b>entry #{fmt(index)}</b> <code className={s.h}>{cut(c.record, 14)}</code>
            </span>
            <span className={s.note}>its leaf: SHA-256 of 0x00 and its id</span>
          </li>
        </ol>
      )}
    </div>
  );
}
