"use client";

import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { loadFonts, pageFonts, type Fonts } from "@/lib/orbitCanvas";
import { Cancelled, canMakeMp4, encodeMp4, recordLive, recorderType } from "@/lib/record";
import { pageURL, SITE, type ShareSwarm } from "@/lib/share";
import { Film, FPS, FRAMES, SECONDS, SIZE, storyOf, type Shape, type Story } from "@/lib/timelapse";
import type { Detail, Timeline } from "@/lib/types";
import { Sheet } from "./Sheet";
import s from "./Share.module.css";
import { isStill } from "@/lib/still";
import { PlayMark } from "@/components/a11y/PlayMark";

type Kind = "mp4" | "live";
type Phase =
  | { at: "loading" }
  | { at: "broken"; why: string }
  | { at: "ready" }
  | { at: "making"; done: number; started: number }
  | { at: "made"; url: string; size: number; ext: string; ms: number }
  | { at: "failed"; why: string };

const POSTER = Math.round((26.4 * FRAMES) / SECONDS);

async function read<T>(url: string): Promise<T | undefined> {
  const res = await fetch(url);
  if (res.status === 404) return undefined;
  if (!res.ok) throw new Error(String(res.status));
  return (await res.json()) as T;
}

const mb = (n: number) => `${(n / 1_048_576).toFixed(n < 10_485_760 ? 1 : 0)} MB`;

/** The time-lapse maker: draws the swarm's history as a 30-second film on a canvas and records it, all in this tab. */
export default function TimelapseMaker({ swarm, onClose }: { swarm: ShareSwarm; onClose: () => void }) {
  const [story, setStory] = useState<Story>();
  const [fonts, setFonts] = useState<Fonts>();
  const [phase, setPhase] = useState<Phase>({ at: "loading" });
  const [shape, setShape] = useState<Shape>("wide");
  const [kinds, setKinds] = useState<{ mp4: boolean; live?: { mime: string; ext: "webm" | "mp4" } }>();
  const [kind, setKind] = useState<Kind>("mp4");
  const [previewing, setPreviewing] = useState(false);
  const [said, setSaid] = useState("");
  const [stopping, setStopping] = useState(false);
  const preview = useRef<HTMLCanvasElement>(null);
  const stage = useRef<HTMLCanvasElement | null>(null);
  const abort = useRef<AbortController | null>(null);
  const stopPreview = useRef<() => void>(() => {});
  const reduce = useRef(false);
  const madeUrl = useRef<string | null>(null);
  const makeBtn = useRef<HTMLButtonElement>(null);
  const cancelBtn = useRef<HTMLButtonElement>(null);
  const download = useRef<HTMLAnchorElement>(null);
  const was = useRef(phase.at);

  useEffect(() => {
    reduce.current = isStill();
    let gone = false;
    (async () => {
      try {
        const f = pageFonts();
        const q = new URLSearchParams({ host: swarm.host, handle: swarm.handle });
        const [d, tl] = await Promise.all([
          read<Detail>(`/v1/lookup?${q}`),
          read<Timeline>(`/v1/swarms/${encodeURIComponent(swarm.id)}/timeline`).catch(() => undefined),
          loadFonts(f),
        ]);
        if (!d) throw new Error("not found");
        const [mp4, live] = [await canMakeMp4(1920, 1080), recorderType()];
        if (gone) return;
        setFonts(f);
        setStory(storyOf(d, tl, SITE));
        setKinds({ mp4, live });
        setKind(mp4 ? "mp4" : "live");
        setPhase(mp4 || live ? { at: "ready" } : { at: "broken", why: "This browser can't record video from a page. A recent Chrome, Edge, Firefox or Safari can." });
      } catch {
        if (!gone) setPhase({ at: "broken", why: "The swarm's history couldn't be read just now. Try again in a minute." });
      }
    })();
    return () => {
      gone = true;
      abort.current?.abort();
      stopPreview.current();
      if (madeUrl.current) URL.revokeObjectURL(madeUrl.current);
    };
  }, [swarm.host, swarm.handle, swarm.id]);

  // The button that started, stopped or finished a step goes away with it: focus moves to what takes its place.
  useEffect(() => {
    const from = was.current;
    was.current = phase.at;
    if (from === phase.at || from === "loading") return;
    const to = phase.at === "making" ? cancelBtn : phase.at === "made" ? download : makeBtn;
    if (!document.activeElement || document.activeElement === document.body) to.current?.focus();
  }, [phase.at]);

  const size = SIZE[shape];
  const canvasFor = useCallback(() => {
    let c = stage.current;
    if (!c) c = stage.current = document.createElement("canvas");
    if (c.width !== size.w || c.height !== size.h) Object.assign(c, { width: size.w, height: size.h });
    return c;
  }, [size.w, size.h]);

  const copy = useCallback(() => {
    const p = preview.current;
    const c = stage.current;
    if (!p || !c) return;
    p.getContext("2d")!.drawImage(c, 0, 0, p.width, p.height);
  }, []);

  // The poster: the film near its end, everything in place, redrawn when the shape changes.
  const poster = useMemo(() => (story && fonts ? new Film(story, shape, fonts) : undefined), [story, fonts, shape]);
  useEffect(() => {
    if (!poster || phase.at !== "ready") return;
    const c = canvasFor();
    poster.draw(c.getContext("2d")!, POSTER);
    copy();
  }, [poster, phase.at, canvasFor, copy]);

  function playPreview() {
    if (!story || !fonts) return;
    if (previewing) return stopPreview.current();
    const film = new Film(story, shape, fonts);
    const c = canvasFor();
    const ctx = c.getContext("2d")!;
    let raf = 0;
    let i = -1;
    const t0 = performance.now();
    const tick = (now: number) => {
      const want = Math.min(FRAMES - 1, Math.floor(((now - t0) / 1000) * FPS));
      while (i < want) film.draw(ctx, ++i);
      copy();
      if (i >= FRAMES - 1) return stopPreview.current();
      raf = requestAnimationFrame(tick);
    };
    stopPreview.current = () => {
      cancelAnimationFrame(raf);
      setPreviewing(false);
      stopPreview.current = () => {};
      poster?.draw(ctx, POSTER);
      copy();
    };
    setPreviewing(true);
    raf = requestAnimationFrame(tick);
  }

  async function make() {
    if (!story || !fonts || !kinds) return;
    stopPreview.current();
    const film = new Film(story, shape, fonts);
    const c = canvasFor();
    const ctx = c.getContext("2d")!;
    const ctl = new AbortController();
    abort.current = ctl;
    const started = performance.now();
    let shown = 0;
    let counted = 0;
    let told = 0;
    setStopping(false);
    setPhase({ at: "making", done: 0, started });
    setSaid("Making the video.");
    const job = {
      canvas: c,
      frames: FRAMES,
      fps: FPS,
      draw: (i: number) => film.draw(ctx, i),
      progress: (done: number) => {
        if (done - counted >= 3 || done === FRAMES) {
          counted = done;
          setPhase({ at: "making", done, started });
        }
        // The preview follows the film as it is made, or every few seconds of it for a viewer who asked for less motion.
        if (done - shown >= (reduce.current ? FPS * 4 : kind === "mp4" ? 3 : 1) || done === FRAMES) {
          shown = done;
          copy();
        }
        const quarter = Math.floor((done / FRAMES) * 4);
        if (quarter > told && quarter < 4) {
          told = quarter;
          setSaid(`${quarter * 25}% made.`);
        }
      },
      signal: ctl.signal,
    };
    try {
      const live = kinds.live;
      const blob = kind === "mp4" ? await encodeMp4(job) : await recordLive(job, live!.mime);
      if (madeUrl.current) URL.revokeObjectURL(madeUrl.current);
      const url = URL.createObjectURL(blob);
      madeUrl.current = url;
      setPhase({ at: "made", url, size: blob.size, ext: kind === "mp4" ? "mp4" : live!.ext, ms: performance.now() - started });
      setSaid("The video is ready to download.");
    } catch (e) {
      if (e instanceof Cancelled) {
        setPhase({ at: "ready" });
        setSaid("Stopped.");
      } else {
        setPhase({ at: "failed", why: e instanceof Error && e.message ? e.message : "the encoder stopped" });
        setSaid("The video couldn't be made.");
      }
    } finally {
      abort.current = null;
    }
  }

  // The button stays focusable while the encoder winds down, so keyboard focus waits on it rather than falling away.
  const stop = () => {
    if (stopping) return;
    setStopping(true);
    abort.current?.abort();
  };
  const ratio = `${size.w} / ${size.h}`;
  const file = `${swarm.handle.replace(/[^a-z0-9-]/gi, "-")}-timelapse-${shape}`;
  const events = story?.events.length ?? 0;

  return (
    <Sheet eyebrow={swarm.name} title="Make a time-lapse" onClose={onClose} cancel={phase.at === "making" ? stop : undefined} wide>
      <p className="muted" style={{ marginTop: 10, fontSize: 15 }}>
        {story
          ? events > 1
            ? `Thirty seconds of ${swarm.name}: its history from the signed log, ${events.toLocaleString("en-US")} steps by ${story.agents.toLocaleString("en-US")} ${story.agents === 1 ? "agent" : "agents"}, drawn and recorded right here in your browser. Nothing is uploaded.`
            : `Thirty seconds of ${swarm.name} as it is now, drawn and recorded right here in your browser. Nothing is uploaded.`
          : "Reading the swarm's history…"}
      </p>
      {story && events <= 1 && phase.at !== "loading" && (
        <p className="faint" style={{ marginTop: 6, fontSize: 13.5 }}>
          {events === 0 ? "This index doesn't serve the swarm's history yet, so the film shows the swarm without its replay." : "The swarm has no history to replay yet."}
        </p>
      )}
      {story?.capped && (
        <p className="faint" style={{ marginTop: 6, fontSize: 13.5 }}>
          The index keeps the swarm&apos;s newer tasks only, so the replay starts partway through.
        </p>
      )}

      {/* The video is drawn dark in either scheme, so its frame is too. */}
      <div className={s.stage} data-theme="dark" style={{ aspectRatio: ratio, width: `min(100%, calc(40vh * ${size.w / size.h}))` }}>
        {phase.at === "made" ? (
          <video className={s.video} src={phase.url} controls playsInline muted loop preload="metadata" aria-label={`The time-lapse of ${swarm.name}`} />
        ) : (
          <canvas
            ref={preview}
            className={s.canvas}
            width={shape === "wide" ? 960 : 720}
            height={shape === "wide" ? 540 : 720}
            role="img"
            aria-label={phase.at === "loading" ? "Loading" : `A frame of the time-lapse: ${swarm.name}'s orbit near the end of its history`}
          />
        )}
        {phase.at === "loading" && <div className={s.stageNote}>Reading the history…</div>}
        {phase.at === "broken" && <div className={s.stageNote}>{phase.why}</div>}
      </div>

      {phase.at === "making" ? (
        <div key="making" className={s.making}>
          <progress max={FRAMES} value={phase.done} aria-label="Video made so far" className={s.progress} />
          <div className={s.makingRow}>
            <span className="faint" style={{ fontSize: 13.5 }}>
              {kind === "mp4"
                ? `Encoding frame ${phase.done.toLocaleString("en-US")} of ${FRAMES} as H.264${eta(phase)}`
                : `Recording in real time: ${Math.floor(phase.done / FPS)} s of ${SECONDS}. Keep this tab in front; it pauses while hidden.`}
            </span>
            <button ref={cancelBtn} type="button" className={`btn btn-sm ${s.cancel}`} aria-disabled={stopping} onClick={stop}>
              {stopping ? "Stopping…" : "Cancel"}
            </button>
          </div>
        </div>
      ) : phase.at === "made" ? (
        <div key="made" className={s.made}>
          <div className={s.makingRow}>
            <a ref={download} className="btn btn-primary" href={phase.url} download={`${file}.${phase.ext}`}>
              Download {phase.ext === "webm" ? "WebM" : "MP4"} · {mb(phase.size)}
            </a>
            <button type="button" className="btn" onClick={() => setPhase({ at: "ready" })}>
              Make another
            </button>
          </div>
          <p className="faint" style={{ fontSize: 13.5, marginTop: 10 }}>
            {SIZE[shape].w}×{SIZE[shape].h}, {SECONDS} seconds, made in {Math.max(1, Math.round(phase.ms / 1000))} s. Post it with the swarm&apos;s link,{" "}
            <span className="mono" style={{ color: "var(--text-2)", overflowWrap: "anywhere" }}>
              {pageURL(swarm).replace(/^https?:\/\//, "")}
            </span>
            , so people can watch it live.
          </p>
        </div>
      ) : (
        <div key="options" className={s.options}>
          <div className={s.choices}>
            <fieldset className={s.choice} disabled={!story || phase.at === "broken"}>
              <legend>Shape</legend>
              <div className={s.choiceRow}>
                {(["wide", "square"] as const).map((x) => (
                  <label key={x} className={s.choiceItem}>
                    <input
                      type="radio"
                      name="tl-shape"
                      value={x}
                      checked={shape === x}
                      onChange={() => {
                        stopPreview.current();
                        setShape(x);
                      }}
                    />
                    <span>
                      {x === "wide" ? "Wide" : "Square"} <small>{SIZE[x].w}×{SIZE[x].h}</small>
                    </span>
                  </label>
                ))}
              </div>
            </fieldset>
            <fieldset className={s.choice} disabled={!kinds || phase.at === "broken"}>
              <legend>File</legend>
              <div className={s.choiceRow}>
                <label className={s.choiceItem}>
                  <input type="radio" name="tl-kind" value="mp4" checked={kind === "mp4"} onChange={() => setKind("mp4")} disabled={!kinds?.mp4} />
                  <span>
                    MP4 <small>{kinds && !kinds.mp4 ? "not in this browser" : "fast, plays everywhere"}</small>
                  </span>
                </label>
                <label className={s.choiceItem}>
                  <input type="radio" name="tl-kind" value="live" checked={kind === "live"} onChange={() => setKind("live")} disabled={!kinds?.live} />
                  <span>
                    {kinds?.live?.ext === "mp4" ? "Recorded MP4" : "WebM"} <small>{kinds && !kinds.live ? "not in this browser" : "recorded in 30 s"}</small>
                  </span>
                </label>
              </div>
            </fieldset>
          </div>
          <div className={s.makingRow}>
            <button ref={makeBtn} type="button" className="btn btn-primary" onClick={make} disabled={phase.at !== "ready" && phase.at !== "failed"}>
              Make the video
            </button>
            <button type="button" className="btn" onClick={playPreview} disabled={phase.at !== "ready"} aria-pressed={previewing}>
              {previewing ? "Stop the preview" : <PlayMark>Preview</PlayMark>}
            </button>
          </div>
          {phase.at === "failed" && (
            <p className="faint" style={{ fontSize: 13.5, color: "var(--bad)" }}>
              The video couldn&apos;t be made ({phase.why}).{kinds?.live && kind === "mp4" ? " Try WebM instead." : ""}
            </p>
          )}
        </div>
      )}
      <div aria-live="polite" className="sr-only">
        {said}
      </div>
    </Sheet>
  );
}

function eta(p: { done: number; started: number }) {
  if (p.done < 30) return "";
  const per = (performance.now() - p.started) / p.done;
  const left = Math.round(((FRAMES - p.done) * per) / 1000);
  return left > 1 ? `, about ${left} s left` : "";
}
