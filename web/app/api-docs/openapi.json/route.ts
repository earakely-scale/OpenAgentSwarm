import doc from "@/lib/openapi.json";

export const dynamic = "force-static";

/** The Index API's OpenAPI document, as the index builds it from its Go types; the index serves its own at /v1/openapi.json. */
export function GET() {
  return new Response(JSON.stringify(doc, null, 2) + "\n", {
    headers: { "Content-Type": "application/json; charset=utf-8", "Access-Control-Allow-Origin": "*" },
  });
}
