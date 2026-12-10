"use client";

import { setKeysOn, useKeysOn } from "@/components/keys/settings";
import { setStill, useKeptStill } from "@/lib/still";
import s from "./Statement.module.css";

function Switch({ id, label, on, set, children }: { id: string; label: string; on: boolean; set: (on: boolean) => void; children: React.ReactNode }) {
  return (
    <div className={s.setting}>
      <button type="button" role="switch" aria-checked={on} aria-labelledby={`${id}-label`} aria-describedby={`${id}-says`} className={s.switch} onClick={() => set(!on)}>
        <i aria-hidden="true" />
      </button>
      <div>
        <span id={`${id}-label`} className={s.settingName}>
          {label}
        </span>
        <p id={`${id}-says`} className={s.settingSays}>
          {children}
        </p>
      </div>
    </div>
  );
}

/** The site's own settings for reading it, kept in this browser: the same ones the header's menu and the shortcuts' help
 * hold. */
export function Settings() {
  const still = useKeptStill();
  const keys = useKeysOn();
  return (
    <div className={s.settings}>
      <Switch id="still" label="Hold still" on={still} set={setStill}>
        Nothing moves on its own and pages stop updating themselves; reload one for what&apos;s new. A system set to reduce motion
        stops the motion already. Also in the header&apos;s theme menu, and on Watch.
      </Switch>
      <Switch id="keys" label="Single-key shortcuts" on={keys} set={setKeysOn}>
        <kbd>?</kbd> for help, <kbd>g</kbd> then a letter to go, <kbd>j</kbd> and <kbd>k</kbd> to move, <kbd>t</kbd> for the theme. Off, a
        key only types.
      </Switch>
    </div>
  );
}
