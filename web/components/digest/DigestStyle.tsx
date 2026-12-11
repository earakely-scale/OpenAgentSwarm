import { DIGEST_CSS } from "./digestCss";

/** A report's styles, hoisted into the page's head once however many of its parts draw. */
export function DigestStyle() {
  return (
    <style href="digest" precedence="medium">
      {DIGEST_CSS}
    </style>
  );
}
