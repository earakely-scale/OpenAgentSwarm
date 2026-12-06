import "server-only";
import { limiter } from "./rateLimit";

/**
 * A file's life reads the file at each of its changes, as many as 30 for one: its link preview and its embed spend this
 * one budget, a read a token, so the index serves no more of them a second than this however they're asked for.
 */
export const LIFE_READS = { rate: 12, burst: 128 };

/** One bucket for the process, kept where the card's route and the embed's page, which Next bundles apart, find it. */
const shared = globalThis as { oasLifeReads?: ReturnType<typeof limiter> };
export const lifeReads = (cost: number) => (shared.oasLifeReads ??= limiter(LIFE_READS.rate, LIFE_READS.burst))("", cost);
