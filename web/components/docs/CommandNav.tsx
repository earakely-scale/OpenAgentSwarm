import { IntentLink } from "@/components/IntentLink";
import { CLI, commandNamed, DOCS, docsPath, groupAnchor } from "@/lib/docs/cli";
import s from "./Docs.module.css";

/** Every command, by the group it belongs to, the page's own marked: beside a command's page, or folded above it on a
 * phone. A subcommand sits under its command. */
export function CommandNav({ current, label }: { current: string; label: string }) {
  return (
    <nav aria-label={label}>
      <IntentLink href={DOCS} className={s.sideTop}>
        All of the reference
      </IntentLink>
      {CLI.groups.map((g) => (
        <div key={g.id}>
          <IntentLink href={`${DOCS}#${groupAnchor(g.id)}`} className={s.sideLabel}>
            {g.title}
          </IntentLink>
          <ul className={s.sideList}>
            {g.commands.map((n) => {
              const c = commandNamed(n)!;
              return (
                <li key={n}>
                  <IntentLink href={docsPath(c)} className={c.parent ? s.sub : undefined} aria-current={n === current ? "page" : undefined}>
                    {c.parent ? n.slice(c.parent.length + 1) : n}
                  </IntentLink>
                </li>
              );
            })}
          </ul>
        </div>
      ))}
    </nav>
  );
}
