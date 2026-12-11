/** A state part's styles (styles.ts), hoisted into the page's head once however many times the part is drawn. */
export function StateStyle({ name, css }: { name: string; css: string }) {
  return (
    <style href={`state-${name}`} precedence="medium">
      {css}
    </style>
  );
}
