import "server-only";
import type { Element } from "hast";
import { toJsxRuntime } from "hast-util-to-jsx-runtime";
import { Fragment, jsx, jsxs } from "react/jsx-runtime";
import { highlight, langOfPath } from "@/lib/highlight";

/**
 * Lines of a file, highlighted for its language, in the code views' look (globals.css's .code-file) but without the
 * file view's own stylesheet: a declaration's page and card show a few lines and link no line, and a stylesheet the
 * file view shares with them would be one more every swarm page loads first. It takes the keyboard's focus so a line
 * too long for it scrolls by keys too.
 */
export async function Excerpt({ text, path }: { text: string; path: string }) {
  const body = text.replace(/\n$/, "");
  const pre = await highlight(body, langOfPath(path));
  if (pre) (pre as Element).properties = { ...(pre as Element).properties, tabIndex: 0 };
  return (
    <div className="code-file">
      {pre ? (
        toJsxRuntime(pre, { Fragment, jsx, jsxs })
      ) : (
        <pre className="shiki plain" tabIndex={0}>
          <code>
            {body.split("\n").map((l, i, all) => (
              <Fragment key={i}>
                <span className="line">{l}</span>
                {i < all.length - 1 && "\n"}
              </Fragment>
            ))}
          </code>
        </pre>
      )}
    </div>
  );
}
