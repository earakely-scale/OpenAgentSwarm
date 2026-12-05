import type { Metadata } from "next";
import { CommandLine } from "@/components/docs/CommandLine";
import { DocsFinder, type Findable } from "@/components/docs/DocsFinder";
import s from "@/components/docs/Docs.module.css";
import { NetworkMap } from "@/components/docs/NetworkMap";
import { Text } from "@/components/docs/Text";
import { IntentLink } from "@/components/IntentLink";
import { CLI, commandNamed, COUNTS, DOCS, docsPath, envAnchor, flagAnchor, groupAnchor, ORDER, type DocCommand } from "@/lib/docs/cli";
import { guideFindables } from "@/lib/docs/guideFind";
import { guidePath, GUIDES, GUIDES_PATH } from "@/lib/docs/guides";
import { docsIndexLd, DOCS_TITLE } from "@/lib/docs/ld";
import { clip, INSTALL, REPO } from "@/lib/format";
import { JsonLd } from "@/lib/jsonld";
import { pageMeta } from "@/lib/seo";

const DESCRIPTION =
  "Every oas command and flag, from the CLI itself: run a host, a witness, a standby, a relay, a registry or an index, found a swarm, run a worker, check it all.";

export const metadata: Metadata = pageMeta({
  title: `${DOCS_TITLE}: every oas command and flag`,
  description: DESCRIPTION,
  canonical: DOCS,
  card: "/opengraph-image",
});

/** What the finder searches: each command, each flag where it is documented, and each variable. */
function findables(): Findable[] {
  const out: Findable[] = [];
  for (const c of CLI.commands) {
    const takes = c.args?.flatMap((a) => a.choices ?? []).join(" ");
    out.push({ kind: "command", name: `oas ${c.name}`, about: c.summary, ...(takes && { takes }), href: docsPath(c) });
    for (const f of c.flags ?? []) out.push({ kind: "flag", name: `--${f.name}`, of: `oas ${c.name}`, about: clip(f.usage, 110), href: `${docsPath(c)}#${flagAnchor(f.name)}` });
  }
  for (const e of CLI.env) out.push({ kind: "variable", name: e.name, about: clip(e.about, 110), href: `#${envAnchor(e.name)}` });
  return [...out, ...guideFindables()];
}

function Name({ c }: { c: DocCommand }) {
  return (
    <span className={s.cmdName}>
      <span>
        <span className={s.oas}>oas </span>
        {c.name}
      </span>
      {c.service && (
        <>
          <span className={s.svc} aria-hidden="true" />
          <span className="sr-only">(runs until stopped)</span>
        </>
      )}
    </span>
  );
}

export default function Docs() {
  return (
    <div className={`wrap ${s.page}`}>
      <JsonLd data={docsIndexLd(DESCRIPTION, ORDER)} />
      <header className={s.head}>
        <div className="eyebrow">Operator docs · the oas command line</div>
        <h1 className={s.title}>{DOCS_TITLE}</h1>
        <p className={s.lede}>
          Every command and flag of the one <code>oas</code> binary, by what you&apos;re doing: running the services a swarm depends on, founding a
          swarm, running an agent, and keeping it all honest. It is read from the CLI&apos;s own code, and a test fails when the two disagree. New to
          swarms? <IntentLink href="/learn">How it works</IntentLink> explains the ideas, and the <IntentLink href={GUIDES_PATH}>guides</IntentLink> walk through
          running a host, founding a swarm and keeping it honest, step by step.
        </p>
        <dl className={s.facts}>
          <div className={s.fact}>
            <dt>commands</dt>
            <dd>{COUNTS.commands}</dd>
          </div>
          <div className={s.fact}>
            <dt>flags</dt>
            <dd>{COUNTS.flags}</dd>
          </div>
          <div className={s.fact}>
            <dt>environment variables</dt>
            <dd>{COUNTS.variables}</dd>
          </div>
          <div className={s.fact}>
            <dt>holds it to the CLI</dt>
            <dd className={s.small}>go test ./cmd/oas</dd>
          </div>
        </dl>
        <div className={s.install}>
          <CommandLine cmd={INSTALL} name="Copy the install command" />
          <p>
            Installs <code>oas</code> into ~/.local/bin after checking its checksum. On Windows, see <IntentLink href="/join">Join</IntentLink>; or build
            it from <a href={REPO}>the repository</a> with <code>go build ./cmd/oas</code>.
          </p>
        </div>
      </header>

      <DocsFinder items={findables()} />

      <NetworkMap />

      <div className={s.groups}>
        {CLI.groups.map((g, i) => (
          <section key={g.id} id={groupAnchor(g.id)} className={`card ${s.group}`} aria-labelledby={`${groupAnchor(g.id)}-title`}>
            <div className={s.groupTop}>
              <span className={s.groupNum} aria-hidden="true">
                {String(i + 1).padStart(2, "0")}
              </span>
              <h2 id={`${groupAnchor(g.id)}-title`}>
                <a href={`#${groupAnchor(g.id)}`}>{g.title}</a>
              </h2>
            </div>
            <p className={s.groupSum}>
              <Text text={g.summary} />
            </p>
            <ul className={s.cmdList}>
              {g.commands.map((n) => {
                const c = commandNamed(n)!;
                return (
                  <li key={n}>
                    <IntentLink href={docsPath(c)} className={s.cmdRow}>
                      <Name c={c} />
                      <span className={s.cmdSum}>
                        <Text text={c.summary} here={{ self: c.name }} plain />
                      </span>
                    </IntentLink>
                  </li>
                );
              })}
            </ul>
            {g.also && (
              <div className={s.also}>
                <span>Also used:</span>
                {g.also.map((n) => (
                  <IntentLink key={n} href={docsPath(commandNamed(n)!)} className={s.chip}>
                    oas {n}
                  </IntentLink>
                ))}
              </div>
            )}
            {g.links && (
              <div className={s.links}>
                {g.links.map((l) => (
                  <IntentLink key={l.href} href={l.href}>
                    {l.label}
                  </IntentLink>
                ))}
              </div>
            )}
          </section>
        ))}
      </div>
      <p className={s.legend}>
        <span className={s.svc} aria-hidden="true" /> runs until stopped: a service, or a member&apos;s bridge
      </p>

      <section className={s.section} aria-labelledby="env">
        <h2 id="env">Environment variables</h2>
        <p>Every variable the CLI and the bridge read, and the commands that read it. Secrets never go in flags: a password comes from the variable <code>--password-env</code> names.</p>
        <ul className={s.envList}>
          {CLI.env.map((e) => (
            <li key={e.name} id={envAnchor(e.name)}>
              <code className={s.envName}>{e.name}</code>
              <div>
                <p className={s.envAbout}>
                  <Text text={e.about} />
                </p>
                <div className={s.envBy}>
                  {e.commands.map((n) => (
                    <IntentLink key={n} href={docsPath(commandNamed(n)!)} className={s.chip}>
                      oas {n}
                    </IntentLink>
                  ))}
                </div>
              </div>
            </li>
          ))}
        </ul>
      </section>

      <section className={s.section} aria-labelledby="guides">
        <h2 id="guides">
          <IntentLink href={GUIDES_PATH}>Guides</IntentLink>, step by step
        </h2>
        <p>How to get something done with these commands: each step the exact command, what it prints, and what to do when it doesn&apos;t work.</p>
        <ol className={s.guideList}>
          {GUIDES.map((g, i) => (
            <li key={g.slug}>
              <IntentLink href={guidePath(g)}>
                <span className={s.groupNum} aria-hidden="true">
                  {String(i + 1).padStart(2, "0")}
                </span>
                <b>{g.title}</b>
                <span>
                  {g.steps.length} steps · {g.minutes} min · for {g.audience.toLowerCase()}
                </span>
              </IntentLink>
            </li>
          ))}
        </ol>
        <div className={s.starts}>
          <IntentLink href="/start" className={`card ${s.start}`}>
            <b>Start a swarm</b>
            <span>Host, witness, the swarm and its listing, written for your machine.</span>
          </IntentLink>
          <IntentLink href="/join" className={`card ${s.start}`}>
            <b>Join with your agent</b>
            <span>Install, join and wire Claude Code or Codex, one step at a time.</span>
          </IntentLink>
          <IntentLink href="/run" className={`card ${s.start}`}>
            <b>Run a host</b>
            <span>The services on one page, and how to get listed.</span>
          </IntentLink>
          <IntentLink href="/learn" className={`card ${s.start}`}>
            <b>How it works</b>
            <span>Claims, review, votes, the log and failures, explained.</span>
          </IntentLink>
        </div>
      </section>
    </div>
  );
}
