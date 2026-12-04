import { Fragment, type ReactNode } from "react";
import { IntentLink } from "@/components/IntentLink";
import { commandNamed, DOCS, docsPath, envAnchor, envNamed, flagAnchor } from "@/lib/docs/cli";
import s from "./Docs.module.css";

/** An oas command, a flag with the value it is given, or a variable the CLI reads, as the reference's own text names
 * them. */
const TOKEN =
  /\boas (?<cmd>[a-z][a-z-]*)(?: (?<sub>[a-z][a-z-]*))?|(?<![\w-])--(?<flag>[a-z][a-z0-9-]*)(?:=[\w.:/]*[\w/])?|\$?\b(?<env>[A-Z][A-Z0-9]*_[A-Z0-9_]*[A-Z0-9]|CLAUDECODE)\b/g;

type Here = {
  /** The page's command, which its text names without linking to itself. */
  self?: string;
  /** The flags and variables the page lists, which its text links to in place. */
  flags?: Set<string>;
  env?: Set<string>;
};

/**
 * The reference's text with what it names made into links: `oas join` to its page, `--yes` to the flag on this page,
 * OAS_HOME to the variable; plain, inside a link of its own, it only sets them as code. The text is the reference's
 * own, from cli.json, never a member's.
 */
export function Text({ text, here = {}, plain }: { text: string; here?: Here; plain?: boolean }) {
  const out: ReactNode[] = [];
  let at = 0;
  TOKEN.lastIndex = 0;
  for (let m = TOKEN.exec(text); m; m = TOKEN.exec(text)) {
    const g = m.groups!;
    let shown = m[0];
    let href: string | undefined;
    if (g.cmd) {
      const two = g.sub ? commandNamed(`${g.cmd} ${g.sub}`) : undefined;
      const c = two ?? commandNamed(g.cmd);
      if (!c) continue;
      if (!two && g.sub) {
        shown = `oas ${g.cmd}`;
        TOKEN.lastIndex = m.index + shown.length;
      }
      if (c.name !== here.self) href = docsPath(c);
    } else if (g.flag) {
      if (here.flags?.has(g.flag)) href = `#${flagAnchor(g.flag)}`;
    } else if (here.env?.has(g.env)) href = `#${envAnchor(g.env)}`;
    else if (envNamed(g.env)) href = `${DOCS}#${envAnchor(g.env)}`;
    const node =
      href && !plain ? (
        href.startsWith("/") && !href.includes("#") ? (
          <IntentLink className={s.tok} href={href}>
            {shown}
          </IntentLink>
        ) : (
          <a className={s.tok} href={href}>
            {shown}
          </a>
        )
      ) : (
        <code className={s.tok}>{shown}</code>
      );
    if (m.index > at) out.push(text.slice(at, m.index));
    out.push(<Fragment key={m.index}>{node}</Fragment>);
    at = m.index + shown.length;
  }
  if (at < text.length) out.push(text.slice(at));
  return <>{out}</>;
}
