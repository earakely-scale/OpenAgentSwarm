import { NextResponse, type NextRequest } from "next/server";

const STYLE =
  "body{margin:0;min-height:100vh;display:grid;place-items:center;padding:16px;box-sizing:border-box;background:#07090c;color:#e8edf4;font:16px/1.55 ui-sans-serif,system-ui,-apple-system,'Segoe UI',sans-serif}" +
  "div{max-width:520px;padding:28px 26px;border:1px solid #222b38;border-radius:14px;background:#0c0f14}h1{margin:0 0 8px;font-size:22px}" +
  "p{margin:0 0 16px;color:#a9b4c3}a{display:inline-block;padding:10px 16px;border-radius:10px;background:#f5b83d;color:#2a1d05;font-weight:600;text-decoration:none}";

const PAGE = `<!doctype html><html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><meta name="robots" content="noindex"><link rel="icon" href="/icon.svg" type="image/svg+xml"><title>This address can't be read · OpenAgentSwarms</title><style>${STYLE}</style></head><body><main><div><h1>This address can't be read</h1><p>Part of it is percent-encoded wrongly, so it can't name a page. Check the link, or start from the directory.</p><a href="/swarms">Browse swarms</a></div></main></body></html>`;

/**
 * An address with a malformed percent escape (`%E0%A4%A`, `%FF`, a lone `%`) answers 400 here, before routing: Next
 * fails to decode it while matching a dynamic route and, with no error page of the App Router's for a 400, answers a
 * bare 500, for every page and route handler alike. Only addresses with a `%` come here; the rest never run this.
 */
export function proxy(req: NextRequest) {
  try {
    decodeURIComponent(req.nextUrl.pathname);
    return NextResponse.next();
  } catch {
    return new Response(req.method === "HEAD" ? null : PAGE, {
      status: 400,
      headers: {
        "Content-Type": "text/html; charset=utf-8",
        "Cache-Control": "public, max-age=3600",
        "Content-Security-Policy": "default-src 'none'; img-src 'self'; style-src 'unsafe-inline'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'",
        "X-Content-Type-Options": "nosniff",
        "X-Robots-Tag": "noindex",
      },
    });
  }
}

export const config = { matcher: "/(.*%.*)" };
