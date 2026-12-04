/**
 * Loaded into the visual mode's build and server (node --import): every Date made for the current time is
 * OAS_FIXED_NOW, so each page says the same "3 h ago", the same today and the same week on every run, as the browser,
 * whose clock the visual spec fixes to the same moment, does. Timers still run in real time.
 */
const now = Date.parse(process.env.OAS_FIXED_NOW ?? "");
if (Number.isNaN(now)) throw new Error(`OAS_FIXED_NOW isn't a time: ${process.env.OAS_FIXED_NOW}`);

const Real = Date;
function Fixed(...args) {
  if (!new.target) return new Real(now).toString();
  return Reflect.construct(Real, args.length ? args : [now], new.target);
}
Object.setPrototypeOf(Fixed, Real);
Fixed.prototype = Real.prototype;
// Own properties, not inherited ones: a sandbox that copies the global Date's own keys must find them.
Fixed.parse = Real.parse;
Fixed.UTC = Real.UTC;
Fixed.now = () => now;
globalThis.Date = Fixed;
