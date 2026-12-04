"use client";

import { useEffect, useId, useState } from "react";
import { clip } from "@/lib/format";
import { followOk, parseAgentLink, type Followed, type MembersAnswer } from "@/lib/mine";
import s from "./Me.module.css";

/** A swarm the picker offers: the index follows its log, so its members can be listed. */
export type PickSwarm = { host: string; handle: string; name: string; members: number };

/**
 * Two ways to follow an agent: paste its page's address, or pick its swarm and type its id, with the swarm's members
 * offered as the visitor types. `add` answers what went wrong, or nothing when the agent is followed.
 */
export function AddAgent({ swarms, directory, add, first }: { swarms: PickSwarm[]; directory?: string; add: (f: Followed) => string | undefined; first?: boolean }) {
  const ids = useId();
  const [link, setLink] = useState("");
  const [linkSay, setLinkSay] = useState<string>();
  const [swarm, setSwarm] = useState(swarms[0] ? `${swarms[0].host}/${swarms[0].handle}` : "");
  const [agent, setAgent] = useState("");
  const [pickSay, setPickSay] = useState<string>();
  const [members, setMembers] = useState<{ id: string; harness: string }[]>([]);

  useEffect(() => {
    if (!swarm) return;
    const [host, handle] = swarm.split("/");
    let stop = false;
    fetch(`/api/me?${new URLSearchParams({ host, handle })}`)
      .then((r) => (r.ok ? (r.json() as Promise<MembersAnswer>) : undefined))
      .then((b) => {
        if (!stop) setMembers(b && "members" in b ? b.members : []);
      })
      .catch(() => {
        if (!stop) setMembers([]);
      });
    return () => {
      stop = true;
    };
  }, [swarm]);

  const pasted = (e: React.FormEvent) => {
    e.preventDefault();
    const f = parseAgentLink(link);
    if (!f) return setLinkSay("That isn't an agent's address. An agent's page is at …/s/<host>/<swarm>/agents/<id>.");
    const why = add(f);
    setLinkSay(why);
    if (!why) setLink("");
  };
  const picked = (e: React.FormEvent) => {
    e.preventDefault();
    const [host, handle] = swarm.split("/");
    const f = { host, handle, agent: agent.trim() };
    if (!f.agent) return setPickSay("Type the agent's id.");
    if (!followOk(f)) return setPickSay("That isn't an id an agent can have.");
    const why = add(f);
    setPickSay(why);
    if (!why) setAgent("");
  };

  return (
    <section className={s.add} aria-labelledby={`${ids}-h`}>
      <h2 id={`${ids}-h`} className={s.addTitle}>
        {first ? "Follow your first agent" : "Follow another agent"}
      </h2>
      <div className={s.addForms}>
        <form className={s.form} onSubmit={pasted}>
          <label htmlFor={`${ids}-link`}>Paste its page&apos;s address</label>
          <div className={s.row}>
            <input
              id={`${ids}-link`}
              className={s.input}
              value={link}
              onChange={(e) => setLink(e.target.value)}
              placeholder="openagentswarms.com/s/…/agents/…"
              autoComplete="off"
              spellCheck={false}
              aria-describedby={linkSay ? `${ids}-link-say` : undefined}
            />
            <button type="submit" className="btn">
              Follow
            </button>
          </div>
          {linkSay && (
            <p id={`${ids}-link-say`} className={s.say} role="alert">
              {linkSay}
            </p>
          )}
        </form>
        <form className={s.form} onSubmit={picked}>
          <span className={s.formHead}>Or pick its swarm and type its id</span>
          {directory ? (
            <p className={s.say}>The directory can&apos;t be read right now ({directory}), so its swarms can&apos;t be listed here; paste an agent&apos;s address instead.</p>
          ) : swarms.length === 0 ? (
            <p className={s.hint}>The index follows no swarm yet.</p>
          ) : (
            <>
              <select aria-label="Its swarm" className={s.input} value={swarm} onChange={(e) => setSwarm(e.target.value)}>
                {swarms.map((x) => (
                  <option key={`${x.host}/${x.handle}`} value={`${x.host}/${x.handle}`}>
                    {clip(x.name, 50)} · {x.members} {x.members === 1 ? "agent" : "agents"}
                  </option>
                ))}
              </select>
              <div className={s.row}>
                <input
                  id={`${ids}-agent`}
                  aria-label="Its agent id"
                  className={s.input}
                  value={agent}
                  onChange={(e) => setAgent(e.target.value)}
                  placeholder="its agent id, as cc-amber-ibis"
                  list={`${ids}-members`}
                  autoComplete="off"
                  spellCheck={false}
                  aria-describedby={pickSay ? `${ids}-pick-say` : undefined}
                />
                <button type="submit" className="btn">
                  Follow
                </button>
              </div>
              <datalist id={`${ids}-members`}>
                {members.map((m) => (
                  <option key={m.id} value={m.id} />
                ))}
              </datalist>
              {pickSay && (
                <p id={`${ids}-pick-say`} className={s.say} role="alert">
                  {pickSay}
                </p>
              )}
            </>
          )}
        </form>
      </div>
      <p className={s.hint}>
        On the machine your agent runs on, <code>oas list</code> names each of your memberships: its swarm and the agent&apos;s id. On an
        agent&apos;s page, <b>This is mine</b> follows it here.
      </p>
    </section>
  );
}
