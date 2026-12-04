import type { Metadata } from "next";
import { notFound } from "next/navigation";
import s from "@/components/docs/Docs.module.css";
import { GuideCode } from "@/components/guides/GuideCode";
import g from "@/components/guides/Guides.module.css";
import { GuideText } from "@/components/guides/GuideText";
import { StepSpy } from "@/components/guides/StepSpy";
import { Values } from "@/components/guides/Values";
import { IntentLink } from "@/components/IntentLink";
import { DOCS } from "@/lib/docs/cli";
import {
  commandPage,
  guideAt,
  guidePath,
  GUIDES,
  GUIDES_PATH,
  GUIDES_TITLE,
  machineLabel,
  machinesOf,
  type Guide,
  type GuidePart,
  type GuideStep,
} from "@/lib/docs/guides";
import { guideLd } from "@/lib/docs/guidesLd";
import { DOCS_TITLE } from "@/lib/docs/ld";
import { REPO } from "@/lib/format";
import { JsonLd } from "@/lib/jsonld";
import { pageMeta, pageTitle } from "@/lib/seo";

/** The guides are the repository's as the site was built: every page is made then, and no other exists. */
export const dynamicParams = false;

export function generateStaticParams() {
  return GUIDES.map((x) => ({ guide: x.slug }));
}

type Props = { params: Promise<{ guide: string }> };

export async function generateMetadata({ params }: Props): Promise<Metadata> {
  const x = guideAt((await params).guide);
  if (!x) notFound();
  return pageMeta({ title: pageTitle(x.title, GUIDES_TITLE), description: x.summary, canonical: guidePath(x), card: "/opengraph-image" });
}

const two = (n: number) => String(n).padStart(2, "0");

function Part({ guide, step, n, part, k }: { guide: Guide; step: GuideStep; n: number; part: GuidePart; k: number }) {
  if (part.code)
    return <GuideCode code={part.code} machine={machineLabel(guide, part.code.on)} name={`Copy the commands of step ${n}, block ${k}`} />;
  if (part.note)
    return (
      <p className={g.note}>
        <GuideText text={part.note} />
      </p>
    );
  if (part.list)
    return (
      <ul className={g.list}>
        {part.list.map((it, i) => (
          <li key={i}>
            <GuideText text={it} />
          </li>
        ))}
      </ul>
    );
  return (
    <p className={g.p}>
      <GuideText text={part.p ?? ""} />
    </p>
  );
}

function Step({ guide, step, n }: { guide: Guide; step: GuideStep; n: number }) {
  let k = 0;
  return (
    <section id={step.id} className={g.step} aria-labelledby={`${step.id}-title`}>
      <div className={g.stepHead}>
        <span className={g.stepNum} aria-hidden="true">
          {two(n)}
        </span>
        <h2 id={`${step.id}-title`}>
          <a href={`#${step.id}`}>
            <span className="sr-only">Step {n}: </span>
            {step.title}
          </a>
        </h2>
      </div>
      <div className={g.stepBody}>
        {step.body.map((part, i) => (
          <Part key={i} guide={guide} step={step} n={n} part={part} k={part.code ? ++k : k} />
        ))}
        {step.fixes && (
          <details className={g.fixes}>
            <summary>
              If it doesn&apos;t work <span className={g.count}>{step.fixes.length}</span>
            </summary>
            <dl>
              {step.fixes.map((f, i) => (
                <div key={i} id={`${step.id}-fix-${i + 1}`} className={g.fix}>
                  <dt>
                    <GuideText text={f.when} />
                  </dt>
                  <dd>
                    <GuideText text={f.do} />
                  </dd>
                </div>
              ))}
            </dl>
          </details>
        )}
        {step.commands && (
          <p className={g.refs}>
            <span>Reference</span>
            {step.commands.map((c) => {
              const href = commandPage(c);
              return href ? (
                <IntentLink key={c} href={href} className={g.ref}>
                  oas {c}
                </IntentLink>
              ) : null;
            })}
          </p>
        )}
      </div>
    </section>
  );
}

function StepNav({ guide, label }: { guide: Guide; label: string }) {
  return (
    <nav aria-label={label}>
      <IntentLink href={GUIDES_PATH} className={s.sideTop}>
        All the guides
      </IntentLink>
      <span className={s.sideLabel}>{guide.title}</span>
      <ol className={g.stepList}>
        {guide.steps.map((st, i) => (
          <li key={st.id}>
            <a href={`#${st.id}`} data-step-link={st.id}>
              <span aria-hidden="true">{two(i + 1)}</span>
              {st.title}
            </a>
          </li>
        ))}
      </ol>
    </nav>
  );
}

export default async function GuidePage({ params }: Props) {
  const x = guideAt((await params).guide);
  if (!x) notFound();
  const machines = machinesOf(x);
  const next = (x.next ?? []).map((n) => guideAt(n)!);
  const at = GUIDES.indexOf(x);
  return (
    <div className={`wrap ${s.page}`}>
      <JsonLd data={guideLd(x)} />
      <StepSpy ids={x.steps.map((st) => st.id)} />
      <div className={s.layout}>
        <article className={s.main} aria-labelledby="guide-title">
          <nav className={s.crumbs} aria-label="Where this page is">
            <IntentLink href={DOCS}>{DOCS_TITLE}</IntentLink>
            <span aria-hidden="true">/</span>
            <IntentLink href={GUIDES_PATH}>{GUIDES_TITLE}</IntentLink>
          </nav>
          <details className={s.sidePhone} style={{ marginTop: 14 }}>
            <summary>Every step</summary>
            <StepNav guide={x} label="Every step, on a phone" />
          </details>

          <header className={g.head}>
            <div className="eyebrow">
              Guide {at + 1} of {GUIDES.length} · for {x.audience.toLowerCase()}
            </div>
            <h1 id="guide-title" className={g.title}>
              {x.title}
            </h1>
            <p className={s.lede}>{x.summary}</p>
          </header>

          <dl className={g.facts}>
            <div>
              <dt>takes about</dt>
              <dd>{x.minutes} min</dd>
            </div>
            <div>
              <dt>steps</dt>
              <dd>{x.steps.length}</dd>
            </div>
            <div>
              <dt>runs on</dt>
              <dd className={g.on}>
                {machines.map((m) => (
                  <span key={m} className={g.machine} data-on={m}>
                    {machineLabel(x, m)}
                  </span>
                ))}
              </dd>
            </div>
            <div>
              <dt>checked against oas</dt>
              <dd className={g.small}>
                {x.checked.commands} commands, {x.checked.outputs} outputs
              </dd>
            </div>
          </dl>

          <section className={`card ${g.needs}`} aria-labelledby="needs">
            <h2 id="needs">What you need</h2>
            <ul>
              {x.needs.map((n, i) => (
                <li key={i}>
                  <GuideText text={n} />
                </li>
              ))}
            </ul>
          </section>

          <div className={g.intro}>
            {x.intro.map((p, i) => (
              <p key={i}>
                <GuideText text={p} />
              </p>
            ))}
          </div>

          <Values slug={x.slug} vars={x.vars ?? []}>
            <ol className={g.steps} aria-label="The steps">
              {x.steps.map((st, i) => (
                <li key={st.id}>
                  <Step guide={x} step={st} n={i + 1} />
                </li>
              ))}
            </ol>
          </Values>

          {next.length > 0 && (
            <section className={g.nextBox} aria-labelledby="next">
              <h2 id="next">Next</h2>
              <div className={g.nextList}>
                {next.map((n) => (
                  <IntentLink key={n.slug} href={guidePath(n)} className={`card ${g.nextCard}`}>
                    <span className={g.nextFor}>For {n.audience.toLowerCase()}</span>
                    <b>{n.title}</b>
                    <span>{n.summary}</span>
                  </IntentLink>
                ))}
              </div>
            </section>
          )}
          <p className={s.made}>
            Every oas command in this guide is held to the CLI by a test, and every output marked checked is what oas printed
            when <a href={`${REPO}/blob/main/cmd/oas/guides_rehearse_test.go`}>the test</a> ran the guides end to end. The
            guide&apos;s source is <a href={`${REPO}/blob/main/docs/guides/${x.slug}.md`}>docs/guides/{x.slug}.md</a>.
          </p>
        </article>
        <aside className={`${s.side} ${g.side}`}>
          <StepNav guide={x} label="Every step" />
        </aside>
      </div>
    </div>
  );
}
