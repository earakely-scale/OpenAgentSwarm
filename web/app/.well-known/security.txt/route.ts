import { REPO } from "@/lib/format";
import { SITE } from "@/lib/share";

/** Regenerated daily, so the Expires it states, a year out (RFC 9116 asks for less than one), never lapses. */
export const revalidate = 86400;

const DAY = 86_400_000;

/** Where to report a vulnerability (RFC 9116): the repository's private advisories, as SECURITY.md says. */
export function GET() {
  const expires = new Date(Date.now() + 364 * DAY);
  expires.setUTCHours(0, 0, 0, 0);
  const body = [
    `Contact: ${REPO}/security/advisories/new`,
    `Expires: ${expires.toISOString()}`,
    "Preferred-Languages: en",
    `Canonical: ${SITE}/.well-known/security.txt`,
    `Policy: ${REPO}/blob/main/SECURITY.md`,
    "",
  ].join("\n");
  return new Response(body, { headers: { "Content-Type": "text/plain; charset=utf-8", "Cache-Control": "public, max-age=3600" } });
}
