"use client";

import { useState } from "react";
import styles from "./Pill.module.css";

/** Said once a deploy lands while the page is open: the page still runs the build it came with until it's reloaded. */
export function UpdateNotice() {
  const [shown, setShown] = useState(true);
  if (!shown) return null;
  return (
    <div className={styles.pill} role="status">
      <span>The site was updated since this page opened.</span>
      <button type="button" className={styles.reload} onClick={() => location.reload()}>
        Reload
      </button>
      <button type="button" className={styles.close} onClick={() => setShown(false)} aria-label="Dismiss">
        <svg viewBox="0 0 24 24" width="14" height="14" aria-hidden="true" fill="currentColor">
          <path d="M6.4 5 12 10.6 17.6 5 19 6.4 13.4 12l5.6 5.6-1.4 1.4-5.6-5.6L6.4 19 5 17.6l5.6-5.6L5 6.4z" />
        </svg>
      </button>
    </div>
  );
}
