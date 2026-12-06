/** The cite sheet's marks: a quotation for Cite, angle brackets for Embed. */
export function QuoteIcon() {
  return (
    <svg width="15" height="15" viewBox="0 0 16 16" aria-hidden="true" fill="currentColor" style={{ flex: "none", color: "var(--amber)" }}>
      <path d="M2.5 9.6C2.5 6.7 4 4.6 6.6 3.5l.6 1.1C5.6 5.4 4.9 6.5 4.8 7.7h2.1V12H2.5V9.6Zm6.6 0c0-2.9 1.5-5 4.1-6.1l.6 1.1c-1.6.8-2.3 1.9-2.4 3.1h2.1V12H9.1V9.6Z" />
    </svg>
  );
}

export function EmbedIcon() {
  return (
    <svg width="15" height="15" viewBox="0 0 16 16" aria-hidden="true" fill="none" stroke="currentColor" strokeWidth="1.6" strokeLinecap="round" strokeLinejoin="round" style={{ flex: "none", color: "var(--amber)" }}>
      <path d="M5.5 4.5 2 8l3.5 3.5M10.5 4.5 14 8l-3.5 3.5M9.2 3 6.8 13" />
    </svg>
  );
}
