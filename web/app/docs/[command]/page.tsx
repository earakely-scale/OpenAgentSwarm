import type { Metadata } from "next";
import { notFound } from "next/navigation";
import { Fragment } from "react";
import { CommandLine } from "@/components/docs/CommandLine";
import { CommandNav } from "@/components/docs/CommandNav";
import { SideList } from "@/components/docs/SideList";
import s from "@/components/docs/Docs.module.css";
import { Text } from "@/components/docs/Text";
import { IntentLink } from "@/components/IntentLink";
import {
  CLI,
  commandAt,
  commandNamed,
  defaultGloss,
  DOCS,
  docsPath,
  envAnchor,
  envNamed,
  flagAnchor,
  groupAnchor,
  groupNamed,
  groupOf,
  ORDER,
  type DocArg,
  type DocCommand,
  type DocFlag,
} from "@/lib/docs/cli";
import { guidePath, stepsUsing } from "@/lib/docs/guides";
import { commandLd, DOCS_TITLE } from "@/lib/docs/ld";
import { REPO } from "@/lib/format";
import { JsonLd } from "@/lib/jsonld";
import { pageMeta, pageTitle } from "@/lib/seo";

/** The reference is the CLI's as the site was built: every page is made then, and no other exists. */
export const dynamicParams = false;

export function generateStaticParams() {
  return CLI.commands.map((c) => ({ command: c.slug }));
}

type Props = { params: Promise<{ command: string }> };

export async function generateMetadata({ params }: Props): Promise<Metadata> {
  const c = commandAt((await params).command);
  if (!c) notFound();
  return pageMeta({
    title: pageTitle(`oas ${c.name}`, DOCS_TITLE),
    description: `oas ${c.name}: ${c.summary}`,
    canonical: docsPath(c),
    card: "/opengraph-image",
  });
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

/** A flag's required ones first, in the order the command requires them, then the rest as -h lists them. */
function ordered(flags: DocFlag[]): DocFlag[] {
  return [...flags.filter((f) => f.required), ...flags.filter((f) => !f.required)];
}

function Flag({ f, here }: { f: DocFlag; here: Parameters<typeof Text>[0]["here"] }) {
  const gloss = defaultGloss(f);
  return (
    <li id={flagAnchor(f.name)} className={s.row}>
      <div className={s.rowName}>
        <a href={`#${flagAnchor(f.name)}`} className={s.flagLink} aria-label={`--${f.name}${f.type === "bool" ? "" : `, ${f.type}`}: link to this flag`}>
          --{f.name}
          {f.type !== "bool" && <span className={s.vt}> &lt;{f.type}&gt;</span>}
        </a>
        {f.required && <span className={`${s.badge} ${s.req}`}>required</span>}
        {f.repeat && <span className={s.badge}>repeatable</span>}
        {f.type === "bool" && <span className={s.badge}>switch</span>}
      </div>
      <div className={s.rowBody}>
        <p className={s.usage}>
          <Text text={f.usage} here={here} />
        </p>
        {f.note && (
          <p className={s.note}>
            <Text text={f.note} here={here} />
          </p>
        )}
        {f.default !== undefined && (
          <p className={s.dflt}>
            <span>Default</span>
            <code>{f.default}</code>
            {gloss && <span>= {gloss}</span>}
          </p>
        )}
      </div>
    </li>
  );
}

function Arg({ a }: { a: DocArg }) {
  return (
    <li className={s.row}>
      <div className={s.rowName}>
        <span className={`${s.flagLink} ${s.argName}`}>
          {a.choices
            ? a.choices.map((v, i) => (
                <Fragment key={v}>
                  {i > 0 && (
                    <>
                      |<wbr />
                    </>
                  )}
                  {v}
                </Fragment>
              ))
            : `<${a.name}>`}
        </span>
        {a.optional && <span className={s.badge}>optional</span>}
        {a.repeat && <span className={s.badge}>one or more</span>}
      </div>
      <div className={s.rowBody}>
        <p className={s.usage}>
          <Text text={a.about} />
        </p>
        {a.choices && (
          <div className={s.choices} aria-label={`The values ${a.name} takes`}>
            {a.choices.map((v) => (
              <code key={v} className={s.chip}>
                {v}
              </code>
            ))}
          </div>
        )}
      </div>
    </li>
  );
}

export default async function CommandPage({ params }: Props) {
  const c = commandAt((await params).command);
  if (!c) notFound();
  const group = groupOf(c);
  const here = { self: c.name, flags: new Set((c.flags ?? []).map((f) => f.name)), env: new Set(c.env ?? []) };
  const parent = c.parent ? commandNamed(c.parent) : undefined;
  const at = ORDER.findIndex((x) => x.name === c.name);
  const prev = at > 0 ? ORDER[at - 1] : undefined;
  const next = at < ORDER.length - 1 ? ORDER[at + 1] : undefined;
  const flags = ordered(c.flags ?? []);
  const byFlag = new Map(flags.map((f) => [f.name, f]));
  const others = c.groups.slice(1).map((id) => groupNamed(id)!);
  return (
    <div className={`wrap ${s.page}`}>
      <JsonLd data={commandLd(c)} />
      <div className={s.layout}>
        <article className={s.main} aria-labelledby="command-title">
          <nav className={s.crumbs} aria-label="Where this page is">
            <IntentLink href={DOCS}>{DOCS_TITLE}</IntentLink>
            <span aria-hidden="true">/</span>
            <a href={`${DOCS}#${groupAnchor(group.id)}`}>{group.title}</a>
            {parent && (
              <>
                <span aria-hidden="true">/</span>
                <IntentLink href={docsPath(parent)}>oas {parent.name}</IntentLink>
              </>
            )}
          </nav>
          <details className={s.sidePhone} style={{ marginTop: 14 }}>
            <summary>Every command</summary>
            <CommandNav current={c.name} label="Every command" />
          </details>

          <header className={s.cmdHead}>
            <div className={s.kind}>
              <span className="eyebrow">{c.subcommands ? "Command group" : c.service ? "Service" : "Command"}</span>
              {c.service && (
                <span className="pill ok">
                  <span className="dot" aria-hidden="true" />
                  runs until stopped
                </span>
              )}
            </div>
            <h1 id="command-title" className={s.cmdTitle}>
              <span className={s.oas}>oas </span>
              {c.name}
            </h1>
            <p className={s.lede}>
              <Text text={c.summary} here={here} />
            </p>
          </header>

          <div className={s.synopsis}>
            <CommandLine cmd={c.synopsis} name={`Copy the synopsis of oas ${c.name}`} />
          </div>
          <p className={s.meta}>
            {c.flags && <span>{c.flags.length === 1 ? "1 flag" : `${c.flags.length} flags`}</span>}
            {c.env && (
              <span>
                reads{" "}
                {c.env.map((e, i) => (
                  <span key={e}>
                    {i > 0 && ", "}
                    <a href={`#${envAnchor(e)}`}>
                      <code>{e}</code>
                    </a>
                  </span>
                ))}
              </span>
            )}
            <span>
              defined in{" "}
              <a href={`${REPO}/blob/main/${c.source.file}`}>
                <code>{c.source.file}</code>
              </a>
              , <code>{c.source.func}</code>
            </span>
          </p>

          {c.about && (
            <div className={s.prose}>
              {c.about.map((p, i) => (
                <p key={i}>
                  <Text text={p} here={here} />
                </p>
              ))}
            </div>
          )}

          {c.subcommands && (
            <section className={s.section} aria-labelledby="subcommands">
              <h2 id="subcommands">Subcommands</h2>
              <div className={s.subs}>
                {c.subcommands.map((n) => {
                  const sub = commandNamed(n)!;
                  return (
                    <IntentLink key={n} href={docsPath(sub)} className={`card ${s.subCard}`}>
                      <Name c={sub} />
                      <p>
                        <Text text={sub.summary} here={{ self: sub.name }} plain />
                      </p>
                    </IntentLink>
                  );
                })}
              </div>
            </section>
          )}

          {c.args && (
            <section className={s.section} aria-labelledby="arguments">
              <h2 id="arguments">Arguments</h2>
              <ul className={s.rows}>
                {c.args.map((a) => (
                  <Arg key={a.name} a={a} />
                ))}
              </ul>
            </section>
          )}

          {flags.length > 0 && (
            <section className={s.section} aria-labelledby="flags">
              <div className={s.rowsHead}>
                <h2 id="flags">Flags</h2>
                <p>Each takes one dash or two, and its value after a space or =. A switch is on by itself, or =false.</p>
              </div>
              {c.sections ? (
                c.sections.map((sec) => (
                  <div key={sec.title} className={s.flagSection}>
                    <h3>{sec.title}</h3>
                    <ul className={s.rows}>
                      {sec.flags.map((n) => (
                        <Flag key={n} f={byFlag.get(n)!} here={here} />
                      ))}
                    </ul>
                  </div>
                ))
              ) : (
                <ul className={s.rows}>
                  {flags.map((f) => (
                    <Flag key={f.name} f={f} here={here} />
                  ))}
                </ul>
              )}
            </section>
          )}
          {!flags.length && !c.subcommands && <p className={s.meta}>It takes no flags.</p>}

          {c.env && (
            <section className={s.section} aria-labelledby="environment">
              <h2 id="environment">Environment</h2>
              <ul className={s.envList}>
                {c.env.map((name) => (
                  <li key={name} id={envAnchor(name)}>
                    <code className={s.envName}>{name}</code>
                    <p className={s.envAbout}>
                      <Text text={envNamed(name)?.about ?? ""} here={here} />
                    </p>
                  </li>
                ))}
              </ul>
            </section>
          )}

          {c.examples && (
            <section className={s.section} aria-labelledby="examples">
              <h2 id="examples">Examples</h2>
              <div className={s.examples}>
                {c.examples.map((ex, i) => (
                  <div key={i} className={s.example}>
                    {ex.about && <p>{ex.about}</p>}
                    <CommandLine cmd={ex.cmd} name={`Copy example ${i + 1} of oas ${c.name}`} />
                  </div>
                ))}
              </div>
            </section>
          )}

          {stepsUsing(c.name).length > 0 && (
            <section className={s.section} aria-labelledby="in-guides">
              <h2 id="in-guides">In the guides</h2>
              <ul className={s.inGuides}>
                {stepsUsing(c.name).map(({ guide, step, n }) => (
                  <li key={`${guide.slug} ${step.id}`}>
                    <IntentLink href={`${guidePath(guide)}#${step.id}`}>
                      <span>{guide.title}</span>
                      <b>
                        Step {n}: {step.title}
                      </b>
                    </IntentLink>
                  </li>
                ))}
              </ul>
            </section>
          )}

          {c.name === "help" && (
            <section className={s.section} aria-labelledby="usage">
              <h2 id="usage">What it prints</h2>
              <pre className={s.usageText} tabIndex={0} aria-label="oas help's output">
                {CLI.usage}
              </pre>
            </section>
          )}

          {(c.see || c.links || others.length > 0) && (
            <section className={s.section} aria-labelledby="see">
              <h2 id="see">See also</h2>
              {c.see && (
                <ul className={s.seeList}>
                  {c.see.map((n) => {
                    const o = commandNamed(n)!;
                    return (
                      <li key={n}>
                        <IntentLink href={docsPath(o)}>
                          <Name c={o} />
                          <p>
                            <Text text={o.summary} here={{ self: o.name }} plain />
                          </p>
                        </IntentLink>
                      </li>
                    );
                  })}
                </ul>
              )}
              {(c.links || others.length > 0) && (
                <div className={s.links} style={{ marginTop: 14 }}>
                  {c.links?.map((l) => (
                    <IntentLink key={l.href} href={l.href}>
                      {l.label}
                    </IntentLink>
                  ))}
                  {others.map((g) => (
                    <a key={g.id} href={`${DOCS}#${groupAnchor(g.id)}`}>
                      {g.title}
                    </a>
                  ))}
                </div>
              )}
            </section>
          )}

          <nav className={s.pager} aria-label="The next and previous commands">
            {prev && (
              <IntentLink href={docsPath(prev)}>
                <span>Previous</span>
                <Name c={prev} />
              </IntentLink>
            )}
            {next && (
              <IntentLink href={docsPath(next)} className={s.next}>
                <span>Next</span>
                <Name c={next} />
              </IntentLink>
            )}
          </nav>
          <p className={s.made}>
            Read from the CLI: {c.flags ? "each flag's type, default and usage are its flag set's own, " : ""}and{" "}
            <a href={`${REPO}/blob/main/cmd/oas/docs_test.go`}>a test</a> fails when this page and the code disagree.
          </p>
        </article>
        <SideList className={s.side}>
          <CommandNav current={c.name} label="Every command" />
        </SideList>
      </div>
    </div>
  );
}
