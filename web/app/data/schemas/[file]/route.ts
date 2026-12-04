import { DATASETS, jsonSchema } from "@/lib/datasets";

export const dynamic = "force-static";
export const dynamicParams = false;

export function generateStaticParams() {
  return DATASETS.map((ds) => ({ file: `${ds.id}.schema.json` }));
}

/** A dataset's JSON file described as a JSON Schema: the same for every swarm. */
export async function GET(_req: Request, { params }: { params: Promise<{ file: string }> }) {
  const { file } = await params;
  const ds = DATASETS.find((d) => `${d.id}.schema.json` === file)!;
  return new Response(JSON.stringify(jsonSchema(ds), null, 2) + "\n", {
    headers: { "Content-Type": "application/schema+json; charset=utf-8", "Access-Control-Allow-Origin": "*" },
  });
}
