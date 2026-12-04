import type { MonitorLatest, Tone } from "./model";

/** One UTC day of the production monitor's record. `runs` is missing for a day whose count isn't read yet. */
export type MonitorDay = {
  day: string;
  runs?: number;
  failed: number;
  /** Minutes of the day a monitor incident was open. */
  failingMin: number;
  tone: Tone | "unread";
  incidents: number[];
};

/** A monitor issue: opened by the first run that failed, closed by the first that passed again. */
export type Incident = {
  number: number;
  url: string;
  opened: string;
  closed?: string;
  minutes: number;
  /** "N of M checks fail", as the issue's last report says. */
  checks?: { failed: number; total: number };
  /** The checks that report names failing, the first few. */
  failed: { what: string; why: string }[];
  more: number;
  note?: string;
  /** Monitor runs that failed while it was open. */
  runs: number;
};

export type RunDot = { at: string; passed: boolean; event: "deploy" | "schedule" | "hand" | "other"; url: string };

export type MonitorHistory =
  | {
      ok: true;
      at: string;
      /** The first day the record covers, and every day from it to today. */
      since: string;
      days: MonitorDay[];
      incidents: Incident[];
      /** The newest runs that finished, oldest first. */
      latest: RunDot[];
      /** Runs in the window, and those that failed; `read` of them are the ones whose trigger is known. */
      total: number;
      failed: number;
      read: number;
      byEvent: Record<RunDot["event"], number>;
      /** The first run on record in the window. */
      first?: string;
      /** What is still missing from the record. */
      partial?: string;
      monitor: MonitorLatest;
      /** Why this is an earlier read: GitHub didn't give a newer one. */
      stale?: string;
    }
  | { ok: false; error: string };

/** What the monitor is and how often it runs, as the page says it. */
export const COVERAGE =
  "The production monitor is a GitHub Actions workflow in this site's repository. It opens the main pages, one swarm's tabs, one of its days, a task with its changes and an agent, and the JSON the pages poll, each up to three times, after every deploy and every five minutes when GitHub runs its schedule.";
