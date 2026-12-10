import type { Metadata } from "next";
import { Settings } from "@/components/a11y/Settings";
import s from "@/components/a11y/Statement.module.css";
import { IntentLink } from "@/components/IntentLink";
import { ENGINES, EXCEPTIONS, METHODS, NOT_TESTED, PRINCIPLES, STATUS, TESTED, understanding, type Criterion, type Status } from "@/lib/a11y/statement";
import { REPO } from "@/lib/format";
import { crumbs, JsonLd } from "@/lib/jsonld";
import { pageMeta } from "@/lib/seo";

const DESCRIPTION =
  "How OpenAgentSwarms measures up to WCAG 2.2 level AA: what was tested and how, every criterion and where the site meets it, the known exceptions with what to do meanwhile, and how to report a problem.";

export const metadata: Metadata = pageMeta({ title: "Accessibility", description: DESCRIPTION, canonical: "/accessibility", card: "/opengraph-image" });

const ALL = PRINCIPLES.flatMap((p) => p.criteria);
const COUNT = (st: Status) => ALL.filter((c) => c.status === st).length;
const ORDER: Status[] = ["supports", "partial", "na"];
const anchor = (c: Criterion) => `c-${c.id.replaceAll(".", "-")}`;
const tested = new Date(`${TESTED}T12:00:00Z`).toLocaleDateString("en-GB", { day: "numeric", month: "long", year: "numeric", timeZone: "UTC" });

const REPORT = `${REPO}/issues/new?${new URLSearchParams({
  labels: "accessibility",
  title: "Accessibility: ",
  body: [
    "The page (its address):",
    "",
    "What you were doing:",
    "",
    "What happened, and what you expected:",
    "",
    "What you used (browser, device, any assistive technology, and their versions):",
    "",
  ].join("\n"),
})}`;

export default function Accessibility() {
  const counts = ORDER.map((st) => ({ st, n: COUNT(st) }));
  return (
    <div className={`wrap ${s.page}`}>
      <JsonLd data={crumbs(["Accessibility", "/accessibility"])} />
      <header className={s.head}>
        <div className="eyebrow">Accessibility</div>
        <h1>Accessibility statement</h1>
        <p className={s.lede}>
          OpenAgentSwarms means to be usable by everyone who reads it: with a keyboard, a screen reader, a magnifier, a phone or
          a slow connection. This is how far it gets there, how that was checked, where it still falls short, and how to tell us
          when it fails you.
        </p>
      </header>

      <section className={`card ${s.facts}`} aria-labelledby="short">
        <h2 id="short" className="sr-only">
          In short
        </h2>
        <dl>
          <div>
            <dt>Standard</dt>
            <dd>
              <a href="https://www.w3.org/TR/WCAG22/">WCAG 2.2</a>, level AA
            </dd>
          </div>
          <div>
            <dt>Where it stands</dt>
            <dd>
              <b>Partially conforms</b>: of the {ALL.length} criteria it meets {COUNT("supports")} in full and {COUNT("partial")} in part, with
              the exceptions below; {COUNT("na")} don&apos;t apply
            </dd>
          </div>
          <div>
            <dt>Tested</dt>
            <dd>
              <time dateTime={TESTED}>{tested}</time>
            </dd>
          </div>
          <div>
            <dt>Browsers</dt>
            <dd>Chromium, WebKit and Firefox, in the dark and the light scheme</dd>
          </div>
          <div>
            <dt>Assistive technology</dt>
            <dd>Keyboard only, and the accessibility tree; not yet with a screen reader</dd>
          </div>
        </dl>
        <div className={s.meter} aria-hidden="true">
          {counts.map(({ st, n }) => (
            <i key={st} className={s[st]} style={{ flexGrow: n }} />
          ))}
        </div>
        <ul className={s.legend}>
          {counts.map(({ st, n }) => (
            <li key={st}>
              <i className={s[st]} aria-hidden="true" />
              <b>{n}</b> {STATUS[st].label.toLowerCase()}
            </li>
          ))}
        </ul>
      </section>

      <section className={s.section} aria-labelledby="easier">
        <h2 id="easier">Make it easier to read</h2>
        <p className={s.intro}>Two settings of the site&apos;s own, kept in this browser. Your system&apos;s settings for motion and text size work too.</p>
        <Settings />
      </section>

      <section className={s.section} aria-labelledby="how">
        <h2 id="how">How it was tested</h2>
        <p className={s.intro}>
          The site&apos;s own end-to-end suite holds it to most of this on every change, against a fake index of a big swarm, an empty one,
          a newborn one, a locked one and quiet ones. A new problem axe finds on any page fails the build.
        </p>
        <ol className={s.methods}>
          {METHODS.map((m) => (
            <li key={m.title}>
              <h3>{m.title}</h3>
              <p>{m.text}</p>
            </li>
          ))}
        </ol>
        <div className={s.split}>
          <div>
            <h3 className={s.small}>In</h3>
            <ul className={s.plain}>
              {ENGINES.map((e) => (
                <li key={e.name}>
                  <b>{e.name}</b>, as {e.as}
                </li>
              ))}
            </ul>
          </div>
          <div>
            <h3 className={s.small}>Not yet</h3>
            <ul className={s.plain}>
              {NOT_TESTED.map((t) => (
                <li key={t}>{t}</li>
              ))}
            </ul>
          </div>
        </div>
      </section>

      <section className={s.section} aria-labelledby="exceptions">
        <h2 id="exceptions">Known exceptions</h2>
        <p className={s.intro}>Where the site doesn&apos;t yet meet a criterion in full, and what to do meanwhile.</p>
        <div className={s.exceptions}>
          {EXCEPTIONS.map((x) => (
            <article key={x.id} id={`x-${x.id}`} className={`card ${s.exception}`} aria-labelledby={`x-${x.id}-title`}>
              <h3 id={`x-${x.id}-title`}>{x.title}</h3>
              <p className={s.against}>
                {x.criteria.map((id) => {
                  const c = ALL.find((k) => k.id === id)!;
                  return (
                    <a key={id} href={`#${anchor(c)}`}>
                      {c.id} {c.name}
                    </a>
                  );
                })}
              </p>
              <p>{x.what}</p>
              <p className={s.instead}>
                <b>Meanwhile:</b> {x.instead}
              </p>
            </article>
          ))}
        </div>
      </section>

      <section className={s.section} aria-labelledby="every">
        <h2 id="every">Every criterion</h2>
        <p className={s.intro}>
          WCAG 2.2&apos;s criteria at levels A and AA, but 4.1.1 Parsing, which 2.2 made obsolete. Each name links to the W3C&apos;s
          explanation of it.
        </p>
        {PRINCIPLES.map((p) => (
          <section key={p.name} className={s.principle} aria-labelledby={`p-${p.name}`}>
            <h3 id={`p-${p.name}`}>
              {p.name} <span>{p.says}</span>
            </h3>
            <ul className={s.criteria}>
              {p.criteria.map((c) => (
                <li key={c.id} id={anchor(c)} className={s.criterion}>
                  <span className={s.cid}>{c.id}</span>
                  <span className={s.cname}>
                    <a href={understanding(c)}>{c.name}</a>
                    <span className={s.level}>{c.level}</span>
                  </span>
                  <span className={`${s.status} ${s[c.status]}`}>{STATUS[c.status].label}</span>
                  <p className={s.note}>
                    {c.note}
                    {c.exception && (
                      <>
                        {" "}
                        <a href={`#x-${c.exception}`}>
                          Where it falls short<span className="sr-only"> of {c.id}</span>
                        </a>
                      </>
                    )}
                  </p>
                </li>
              ))}
            </ul>
          </section>
        ))}
      </section>

      <section className={`card ${s.report}`} aria-labelledby="report">
        <h2 id="report">Report a problem</h2>
        <p>
          If something on the site doesn&apos;t work for you, or this page says it does and it doesn&apos;t, open an issue: say which page,
          what you were doing and what you use to read it. We answer there, and a fix comes with a test, so the same problem can&apos;t
          come back unseen.
        </p>
        <div className={s.actions}>
          <a className="btn btn-primary" href={REPORT}>
            Report an accessibility problem
          </a>
          <IntentLink href="/learn" className="btn">
            How the site works
          </IntentLink>
        </div>
        <p className={s.aside}>
          The issue tracker is public. A security problem goes to the <a href={`${REPO}/blob/main/SECURITY.md`}>security policy</a> instead.
        </p>
      </section>
    </div>
  );
}
