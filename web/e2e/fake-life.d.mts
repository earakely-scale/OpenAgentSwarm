/** Big's files whose lives the file view plays: a whole life, one change, a move from another path, and a history
 * longer than the index lists (e2e/fake-life.mjs). */
export const LIFE: { growth: string; once: string; moved: string; long: string };
/** Where Moved was before the change that moved it. */
export const LIFE_FROM: string;
export const MAX_FILE_LOG: number;
export function lifePaths(): string[];
export function lifeBetween(provSteps: object[], tasks: object[], path: string): { sha: string; step: number } | undefined;
export function lifeAnswer(op: "files" | "log" | "blame", provSteps: object[], tasks: object[], path: string, ref: string, top: { repo: string; ref: string; head: string }): [number, unknown] | undefined;
