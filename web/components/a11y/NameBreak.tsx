/** The ", " said between a label and the count drawn beside it, so a name reads "Tasks, 1000", not "Tasks1000". It goes
 * just before the count's box, takes no room, and is cut to nothing but its words: never positioned, so a row that
 * scrolls keeps it inside, as a visually hidden box positioned outside the row would not be. Its style is its own,
 * which no rule for a count's spans overrides. Where the label and count are items of a flex box with a gap, it goes
 * first inside the count's box instead, so it adds no gap. */
export const NameBreak = () => <span style={STYLE}>, </span>;

const STYLE = {
  display: "inline-block",
  width: 1,
  height: 1,
  margin: "0 -1px 0 0",
  padding: 0,
  border: 0,
  overflow: "hidden",
  clipPath: "inset(50%)",
  whiteSpace: "nowrap",
  verticalAlign: "top",
} as const;
