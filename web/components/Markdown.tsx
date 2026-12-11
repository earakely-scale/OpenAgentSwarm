import "server-only";
import "katex/dist/katex.min.css";
import Link from "next/link";
import type { Element, ElementContent } from "hast";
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
  /** The level its own top headings take: 3 under a section's h2, 2 for a document that is the page's body. */
  top?: 2 | 3;
};

/**
 * Members' text rendered as Markdown with math, safely: raw HTML is dropped, links leave with nofollow, images show
 * as links, and code is highlighted on the server into elements, never into an HTML string.
 */
export async function Markdown({ text, refs, lang, className, top = 3 }: Props) {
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
      components: { a: Anchor, img: Image, pre: Pre, table: Table, p: Paragraph, span: MathSpan, ...HEADINGS[top] },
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

/** Whether an element holds math, which can't wrap and so scrolls in its box when wider than it. */
const holdsMath = (n?: ElementContent): boolean =>
  n?.type === "element" && (String(n.properties?.className ?? "").includes("katex") || n.children.some(holdsMath));

/** What scrolls when it's wider than the text (a code block, a table, a paragraph with math, a formula on its own line)
 * takes focus, so that it scrolls by keys too. */
function Pre({ node: _, ...props }: ComponentProps<"pre"> & { node?: Element }) {
  return <pre {...props} tabIndex={0} />;
}

function Table({ node: _, ...props }: ComponentProps<"table"> & { node?: Element }) {
  return <table {...props} tabIndex={0} />;
}

function Paragraph({ node, ...props }: ComponentProps<"p"> & { node?: Element }) {
  return <p {...props} tabIndex={holdsMath(node) ? 0 : undefined} />;
}

function MathSpan({ node: _, ...props }: ComponentProps<"span"> & { node?: Element }) {
  return <span {...props} tabIndex={props.className?.split(" ").includes("katex-display") ? 0 : undefined} />;
}

function Image({ src, alt }: ComponentProps<"img"> & { node?: unknown }) {
  if (typeof src !== "string" || !src) return null;
  return (
    <a href={src} rel="nofollow ugc noopener noreferrer" target="_blank" className="md-img">
      [image{alt ? `: ${alt}` : ""}]
    </a>
  );
}

/** Members' headings, a level or two below the page's own: the first two levels look alike, the rest smaller. */
function heading(Tag: "h2" | "h3" | "h4", className: "md-h" | "md-h4") {
  return function Heading({ children }: ComponentProps<"h2"> & { node?: unknown }) {
    return <Tag className={className}>{children}</Tag>;
  };
}

const HEADINGS = {
  2: { h1: heading("h2", "md-h"), h2: heading("h2", "md-h"), ...Object.fromEntries(["h3", "h4", "h5", "h6"].map((h) => [h, heading("h3", "md-h4")])) },
  3: { h1: heading("h3", "md-h"), h2: heading("h3", "md-h"), ...Object.fromEntries(["h3", "h4", "h5", "h6"].map((h) => [h, heading("h4", "md-h4")])) },
};
