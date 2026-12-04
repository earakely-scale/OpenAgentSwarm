import doc from "./openapi.json";

/**
 * The Index API's OpenAPI document as the reference page reads it. It is a copy of the one the index builds from its
 * Go types (internal/index/openapi.go), which a Go test holds equal to this file.
 */

export type Schema = {
  $ref?: string;
  type?: string;
  format?: string;
  description?: string;
  enum?: string[];
  const?: string;
  minimum?: number;
  items?: Schema;
  additionalProperties?: Schema;
  properties?: Record<string, Schema>;
  required?: string[];
  allOf?: Schema[];
};

export type Param = { name: string; in: "path" | "query" | "header"; required: boolean; description: string; schema: Schema };

type Response = { $ref?: string; description?: string; content?: Record<string, { schema?: Schema; "x-events"?: Record<string, Schema> }> };

export type Operation = {
  path: string;
  operationId: string;
  summary: string;
  description: string;
  tags: string[];
  parameters?: Param[];
  responses: Record<string, Response>;
};

type Doc = {
  info: { title: string; version: string; summary: string; description: string };
  servers: { url: string }[];
  tags: { name: string; description: string }[];
  paths: Record<string, { get: Omit<Operation, "path"> }>;
  components: { schemas: Record<string, Schema>; responses: Record<string, { description: string }> };
};

export const SPEC = doc as unknown as Doc;

export const operations: Operation[] = Object.entries(SPEC.paths).map(([path, p]) => ({ path, ...p.get }));

/** The endpoints by the group the document tags them with, in its order. */
export const groups = SPEC.tags.map((t) => ({ ...t, ops: operations.filter((o) => o.tags[0] === t.name) }));

export const schemaNames = Object.keys(SPEC.components.schemas);

export const refName = (ref?: string) => (ref?.startsWith("#/components/schemas/") ? ref.slice("#/components/schemas/".length) : undefined);

export const schemaOf = (name: string) => (Object.hasOwn(SPEC.components.schemas, name) ? SPEC.components.schemas[name] : undefined);

/** A schema's kind in a few words, and the named schema it is or holds, to link. */
export function kind(s: Schema): { text: string; ref?: string } {
  const ref = refName(s.$ref);
  if (ref) return { text: ref, ref };
  if (s.type === "array" && s.items) {
    const k = kind(s.items);
    return { text: `array of ${k.text}`, ref: k.ref };
  }
  if (s.type === "object" && s.additionalProperties) return { text: `map of ${kind(s.additionalProperties).text}` };
  if (s.format === "date-time") return { text: "time (RFC 3339)" };
  if (s.type === "integer" && s.minimum === 0) return { text: "integer ≥ 0" };
  return { text: s.type ?? "any" };
}

/** A named schema's own fields, and the named schemas whose every field it also has. */
export function fieldsOf(name: string): { about?: string; includes: string[]; fields: { name: string; s: Schema; required: boolean }[] } {
  const s = schemaOf(name);
  if (!s) return { includes: [], fields: [] };
  const own = s.allOf ? s.allOf.find((p) => p.properties) : s;
  const includes = (s.allOf ?? []).flatMap((p) => (refName(p.$ref) ? [refName(p.$ref)!] : []));
  const req = new Set(own?.required ?? []);
  return {
    about: s.description,
    includes,
    fields: Object.entries(own?.properties ?? {}).map(([n, f]) => ({ name: n, s: f, required: req.has(n) })),
  };
}

/** What a 200 holds, for the line under an endpoint; and the events of a stream. */
export function answer(op: Operation): { media: string; schema?: Schema; events?: Record<string, Schema> } {
  const ok = op.responses["200"];
  const [media, body] = Object.entries(ok?.content ?? {})[0] ?? ["", {}];
  return { media, schema: body.schema, events: body["x-events"] };
}

/** The errors an endpoint may answer: their status and what each means. */
export function errorsOf(op: Operation): { status: string; name: string; about: string }[] {
  return Object.entries(op.responses).flatMap(([status, r]) => {
    const name = r.$ref?.split("/").pop();
    const known = name && Object.hasOwn(SPEC.components.responses, name) ? SPEC.components.responses[name] : undefined;
    return status === "200" || !name || !known ? [] : [{ status, name, about: known.description }];
  });
}

/** An endpoint's anchor on the reference page. */
export const opAnchor = (op: Operation) => `op-${op.operationId}`;
export const schemaAnchor = (name: string) => `schema-${name}`;
