"use client";

import { useEffect } from "react";
import { swarmPath } from "@/lib/format";
import { listSaved } from "@/lib/pwa/saved";
import styles from "./Offline.module.css";

/** Goes on to Watch the swarm this device saved last, in place of this page in the history; to the directory if none. */
export function WatchLast() {
  useEffect(() => {
    let gone = false;
    void listSaved().then(([last]) => {
      if (!gone) location.replace(last ? `${swarmPath(last)}/watch` : "/swarms");
    });
    return () => {
      gone = true;
    };
  }, []);
  return (
    <section className={styles.going} aria-labelledby="watch-last-title">
      <h1 id="watch-last-title">Opening the swarm you watched last</h1>
      <p>
        If nothing happens, <a href="/swarms">pick one from the directory</a>.
      </p>
    </section>
  );
}
