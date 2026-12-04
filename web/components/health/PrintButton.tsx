"use client";

/** Prints the page; the page's print styles leave out the site's chrome. */
export function PrintButton({ className }: { className?: string }) {
  return (
    <button type="button" className={`btn btn-sm ${className ?? ""}`} onClick={() => window.print()}>
      Print
    </button>
  );
}
