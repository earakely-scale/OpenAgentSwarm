import "server-only";
import type { Element } from "hast";
import { toJsxRuntime } from "hast-util-to-jsx-runtime";
import { Fragment, jsx, jsxs } from "react/jsx-runtime";
import { highlight, langOfPath } from "@/lib/highlight";
import s from "./CodeView.module.css";
import { LineTarget } from "./LineTarget";

/** Gives each line of highlighted code the id L<n>, so a link to #L<n>, as a search hit's, lands on it. */
function numbered(pre: Element): Element {
  const code = pre.children.find((c): c is Element => c.type === "element" && c.tagName === "code");
  let n = 0;
  for (const c of code?.children ?? []) {
    if (c.type !== "element") continue;
    // Shiki writes a line's class as a string; hast's own form is a list.
    const cls = c.properties?.className ?? c.properties?.class;
    if (Array.isArray(cls) ? cls.includes("line") : String(cls ?? "").split(" ").includes("line")) c.properties = { ...c.properties, id: `L${++n}` };
  }
  return pre;
}

/** A file's text with line numbers, highlighted for its language when it has one this site knows. */
export async function CodeView({ text, path }: { text: string; path: string }) {
  const body = text.replace(/\n$/, "");
  const pre = await highlight(body, langOfPath(path));
  return (
    <div className={`code-file ${s.file}`}>
      {pre ? (
        toJsxRuntime(numbered(pre), { Fragment, jsx, jsxs })
      ) : (
        <pre className="shiki plain">
          <code>
            {body.split("\n").map((l, i, all) => (
              // A newline between the lines, as Shiki writes them: inside one, an inline-block line wouldn't break.
              <Fragment key={i}>
                <span className="line" id={`L${i + 1}`}>
                  {l}
                </span>
                {i < all.length - 1 && "\n"}
              </Fragment>
            ))}
          </code>
        </pre>
      )}
      <LineTarget />
    </div>
  );
}
