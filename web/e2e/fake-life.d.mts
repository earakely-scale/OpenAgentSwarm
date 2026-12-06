/** Big's files whose lives the file view plays: a whole life, one change, a move from another path, a history longer
 * than the index lists, a file deleted and written again, and a root module whose earliest listed change adds one line
 * past its 200th (e2e/fake-life.mjs). */
export const LIFE: { growth: string; once: string; moved: string; long: string; again: string; root: string };
/** Where Moved was before the change that moved it. */
export const LIFE_FROM: string;
export const MAX_FILE_LOG: number;
/** Which of Again's changes deleted it, from 0. */
export const LIFE_GONE: number;
export function lifePaths(): string[];
export function lifeBetween(provSteps: object[], tasks: object[], path: string): { sha: string; step: number } | undefined;
export function lifeAnswer(op: "files" | "log" | "blame", provSteps: object[], tasks: object[], path: string, ref: string, top: { repo: string; ref: string; head: string }): [number, unknown] | undefined;
