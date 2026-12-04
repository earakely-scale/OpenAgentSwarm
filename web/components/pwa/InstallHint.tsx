"use client";

import { useEffect, useState } from "react";
import styles from "./Offline.module.css";

type InstallPrompt = Event & { prompt: () => Promise<void>; userChoice: Promise<{ outcome: "accepted" | "dismissed" }> };

/**
 * How to put the site on the home screen: the browser's own install, where it offers one, and the steps on an iPhone
 * or iPad, whose Safari offers none to a page. Inside the installed app, that it is one.
 */
export function InstallHint() {
  const [prompt, setPrompt] = useState<InstallPrompt | null>(null);
  const [mode, setMode] = useState<"app" | "ios" | null>(null);
  useEffect(() => {
    if (matchMedia("(display-mode: standalone)").matches || (navigator as Navigator & { standalone?: boolean }).standalone) {
      setMode("app");
      return;
    }
    if (/iPhone|iPad|iPod/.test(navigator.userAgent) || (/Macintosh/.test(navigator.userAgent) && navigator.maxTouchPoints > 1)) setMode("ios");
    const offer = (e: Event) => {
      e.preventDefault();
      setPrompt(e as InstallPrompt);
    };
    const installed = () => {
      setPrompt(null);
      setMode("app");
    };
    window.addEventListener("beforeinstallprompt", offer);
    window.addEventListener("appinstalled", installed);
    return () => {
      window.removeEventListener("beforeinstallprompt", offer);
      window.removeEventListener("appinstalled", installed);
    };
  }, []);

  if (mode === "app") return <span className={styles.hint}>You&apos;re in the app: it opens from your home screen, offline too.</span>;
  if (prompt)
    return (
      <button
        type="button"
        className="btn"
        onClick={async () => {
          await prompt.prompt();
          if ((await prompt.userChoice).outcome === "accepted") setMode("app");
          setPrompt(null);
        }}
      >
        Install the app
      </button>
    );
  if (mode === "ios") return <span className={styles.hint}>To keep it on your home screen: Share, then Add to Home Screen.</span>;
  return null;
}
