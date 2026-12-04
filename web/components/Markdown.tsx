import "server-only";
import "katex/dist/katex.min.css";
import Link from "next/link";
import type { ComponentProps } from "react";
import { MarkdownAsync } from "react-markdown";
import rehypeKatex from "rehype-katex";
import remarkGfm from "remark-gfm";
import remarkMath from "remark-math";
import { rehypeHighlight } from "@/lib/highlight";
import { escapeMoney, MAX_NESTING, nesting, remarkRefs, type Refs } from "@/lib/refs";

/** KaTeX without \href, \url or \includegraphics, and bounded, since members write the math. */
const KATEX = { throwOnError: false, strict: "ignore" as const, trust: false, maxSize: 20, maxExpand: 500 };

type Props = {
  text?: string;
  /** Task and member ids to link. */
  refs?: Refs;
  /** The language of code blocks that name none. */
  lang?: string;
  className?: string;
};

/**
 * Members' text rendered as Markdown with math, safely: raw HTML is dropped, links leave with nofollow, images show
 * as links, and code is highlighted on the server into elements, never into an HTML string.
 */
export async function Markdown({ text, refs, lang, className }: Props) {
  if (!text?.trim()) return null;
  const src = text.slice(0, 60_000);
  const cls = `md${className ? ` ${className}` : ""}`;
  const plain = (
    <div className={`${cls} plain`}>
      <p>{src}</p>
    </div>
  );
  if (nesting(src) > MAX_NESTING) return plain;
  try {
    const body = await MarkdownAsync({
      skipHtml: true,
      remarkPlugins: [remarkGfm, remarkMath, [remarkRefs, refs]],
      rehypePlugins: [[rehypeKatex, KATEX], [rehypeHighlight, { lang }]],
      components: { a: Anchor, img: Image, h1: H3, h2: H3, h3: H4, h4: H4, h5: H4, h6: H4 },
      children: escapeMoney(src),
    });
    return <div className={cls}>{body}</div>;
  } catch {
    return plain; // text the renderer can't take still shows, escaped, and the page around it renders
  }
}

function Anchor({ href, children, id }: ComponentProps<"a"> & { node?: unknown }) {
  if (!href) return <span>{children}</span>;
  if (href.startsWith("#")) {
    return (
      <a href={href} id={id}>
        {children}
      </a>
    );
  }
  // Members write these links, so they aren't prefetched: a message full of them would have every reader render them.
  if (href.startsWith("/") && !href.startsWith("//")) {
    return (
      <Link href={href} prefetch={false}>
        {children}
      </Link>
    );
  }
  return (
    <a href={href} rel="nofollow ugc noopener noreferrer" target="_blank">
      {children}
    </a>
  );
}

function Image({ src, alt }: ComponentProps<"img"> & { node?: unknown }) {
  if (typeof src !== "string" || !src) return null;
  return (
    <a href={src} rel="nofollow ugc noopener noreferrer" target="_blank" className="md-img">
      [image{alt ? `: ${alt}` : ""}]
    </a>
  );
}

function H3({ children }: ComponentProps<"h3"> & { node?: unknown }) {
  return <h3 className="md-h">{children}</h3>;
}

function H4({ children }: ComponentProps<"h4"> & { node?: unknown }) {
  return <h4 className="md-h4">{children}</h4>;
}
