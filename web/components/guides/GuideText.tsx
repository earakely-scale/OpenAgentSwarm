import { Fragment, type ReactNode } from "react";
import { IntentLink } from "@/components/IntentLink";
import { commandNamed, docsPath } from "@/lib/docs/cli";
import g from "./Guides.module.css";
import { Sub } from "./Values";

const INLINE = /`([^`]+)`|\*\*([^*]+)\*\*|\[([^\]]+)\]\(([^)\s]+)\)/g;

/** Code short enough to keep on one line, as a flag such as --min-open-rounds should be; a longer one wraps. */
const SHORT = 30;

/** An oas command named in passing, its command linked to its reference page and the rest of the line after it, with the
 * reader's values. */
function Code({ text }: { text: string }) {
  const cls = text.length <= SHORT ? `${g.inline} ${g.short}` : g.inline;
  const w = text.split(" ");
  if (w[0] === "oas" && w.length > 1) {
    const two = w.length > 2 ? commandNamed(`${w[1]} ${w[2]}`) : undefined;
    const c = two ?? commandNamed(w[1]);
    if (c) {
      const head = `oas ${c.name}`;
      return (
        <code className={cls}>
          <IntentLink href={docsPath(c)} className={g.cmdLink}>
            {head}
          </IntentLink>
          <Sub text={text.slice(head.length)} />
        </code>
      );
    }
  }
  return (
    <code className={cls}>
      <Sub text={text} />
    </code>
  );
}

function Link({ href, children }: { href: string; children: ReactNode }) {
  if (href.startsWith("https://") || href.startsWith("#")) return <a href={href}>{children}</a>;
  return <IntentLink href={href}>{children}</IntentLink>;
}

/**
 * A guide's text, from guides.json: `code`, **bold** and [links](/path), rendered by React as elements and text, its code
 * and bold terms with the reader's values under the Values box. The text is the guides' own, written in the
 * repository, never a member's.
 */
export function GuideText({ text }: { text: string }) {
  const out: ReactNode[] = [];
  let at = 0;
  INLINE.lastIndex = 0;
  for (let m = INLINE.exec(text); m; m = INLINE.exec(text)) {
    if (m.index > at) out.push(text.slice(at, m.index));
    const [, code, bold, label, href] = m;
    out.push(
      <Fragment key={m.index}>
        {code !== undefined ? (
          <Code text={code} />
        ) : bold !== undefined ? (
          <strong>
            <Sub text={bold} />
          </strong>
        ) : (
          <Link href={href}>
            <GuideText text={label} />
          </Link>
        )}
      </Fragment>,
    );
    at = m.index + m[0].length;
  }
  if (at < text.length) out.push(text.slice(at));
  return <>{out}</>;
}
