/** A change as the review page reads it: the server parses the patch and colours its lines, the browser draws them. */

export type Hunk = {
  /** Where the hunk starts before (`o`) and after (`n`) the change, and how many lines it spans on each side. */
  o: number;
  oc: number;
  n: number;
  nc: number;
  /** The heading git writes after `@@`: the declaration or section the hunk sits in. */
  head?: string;
  /** The patch's own lines, each led by its mark: " " unchanged, "+" added, "-" removed, "\\" no newline at the end. */
  lines: string[];
  /** Each line's colours as runs of [length, palette index, length, palette index, ...]; 0 for a line left plain. */
  tok?: (number[] | 0)[];
};

export type FileStatus = "added" | "deleted" | "modified" | "renamed";

export type ReviewFile = {
  /** The anchor its section has on the page. */
  id: string;
  path: string;
  /** Its path before the change, when the change moved it. */
  from?: string;
  status: FileStatus;
  binary?: boolean;
  /** A change of mode, as "100644 → 100755". */
  mode?: string;
  /** Moved with every line as it was. */
  same?: boolean;
  added: number;
  removed: number;
  /** The patch's lines for it, as hunks; absent while they're still to load (`later`) or when the patch has none. */
  hunks?: Hunk[];
  /** Its lines are in the change but not in this page: the browser reads them when they're wanted. */
  later?: boolean;
  /** The index's patch leaves it out, or ends inside it: the change is longer than the index reads. */
  missing?: boolean;
  cut?: boolean;
  /** How many of the patch's lines it has, to keep its place before they're drawn. */
  size: number;
};

export type ReviewChange = {
  /** What the change is: its two commits, or a task's waiting submission. */
  key: string;
  from?: string;
  to: string;
  files: ReviewFile[];
  /** The colours the lines' runs index, each one of lib/codeColour.ts's pairs. */
  palette: string[];
  added: number;
  removed: number;
  /** The index sent only the start of the patch. */
  truncated?: boolean;
};

/** Where the browser reads a change in full, or an older file's lines: the site's own /api routes. */
export type ChangeSource = { swarm: string; repo: string; from?: string; to: string; task?: string };

/** A range of the task's history the page can show in place of its change: an attempt, or what one changed on another. */
export type RangeOption = { label: string; from?: string; to: string; note?: string };

/** A file's text at one commit, coloured, for showing the unchanged lines a patch leaves out. */
export type FileLines = { lines: string[]; tok?: (number[] | 0)[]; palette: string[]; truncated?: boolean };
