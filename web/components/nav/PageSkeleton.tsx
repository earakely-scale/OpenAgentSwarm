"use client";

import { useEffect, useRef } from "react";
import type { Shape } from "./shapes";
import s from "./PageSkeleton.module.css";

const WORDS: Record<Shape, string> = { task: "Opening the task", agent: "Opening the agent's page", code: "Opening the code" };

/** The widths of a file's lines, in percent: a page of code's ragged edge, with a blank line here and there. */
const LINES = [62, 78, 54, 0, 70, 86, 46, 74, 0, 58, 82, 66, 38, 0, 72, 50];

const Bar = ({ w, className = "" }: { w: string; className?: string }) => <span className={`${s.bar} ${className}`} style={{ width: w }} />;

function Lines({ n, widths = ["96%", "88%", "64%"] }: { n: number; widths?: string[] }) {
  return (
    <div className={s.lines}>
      {Array.from({ length: n }, (_, i) => (
        <Bar key={i} w={widths[i % widths.length]} />
      ))}
    </div>
  );
}

function Side({ rows }: { rows: number }) {
  return (
    <div className="col-side">
      <div className={`card ${s.card}`}>
        <Bar w="42%" className={s.heading} />
        {Array.from({ length: rows }, (_, i) => (
          <div key={i} className={s.row}>
            <Bar w="3.2em" className={s.mono} />
            <Lines n={2} widths={["92%", "56%"]} />
          </div>
        ))}
      </div>
    </div>
  );
}

function Task() {
  return (
    <>
      <div className={s.tags}>
        <Bar w="5.6em" className={s.pill} />
        <Bar w="7.4em" className={s.pill} />
      </div>
      <div className={s.title}>
        <Bar w="88%" />
        <Bar w="52%" />
      </div>
      <Bar w="min(24em, 72%)" className={s.meta} />
      <div className={s.buttons}>
        <Bar w="10.5em" className={s.button} />
        <Bar w="5em" className={s.button} />
      </div>
      <div className="task-grid">
        <div className="col-main">
          <div className={`card ${s.card} ${s.first}`}>
            <div className={s.stats}>
              {["3em", "2em", "3.6em", "2.4em"].map((w, i) => (
                <div key={i}>
                  <Bar w={w} className={s.stat} />
                  <Bar w="6.5em" />
                </div>
              ))}
            </div>
            {[0, 1, 2].map((i) => (
              <div key={i} className={s.track}>
                <Bar w="7em" />
                <Bar w={["18%", "46%", "64%"][i]} className={s.span} />
              </div>
            ))}
          </div>
          <div className={`card ${s.card}`}>
            <Bar w="34%" className={s.heading} />
            <Lines n={5} />
          </div>
        </div>
        <Side rows={3} />
      </div>
    </>
  );
}

function Agent() {
  return (
    <>
      <div className={s.agent}>
        <span className={s.avatar} />
        <div>
          <Bar w="7.5em" className={s.name} />
          <Bar w="min(22em, 60vw)" className={s.meta} />
        </div>
      </div>
      <div className={`card ${s.card} ${s.first}`}>
        <div className={s.stats}>
          {["4.6em", "4em", "4.4em", "4.8em"].map((w, i) => (
            <div key={i}>
              <Bar w={w} className={s.stat} />
              <Bar w="8em" />
            </div>
          ))}
        </div>
      </div>
      <div className="task-grid">
        <div className="col-main">
          <div className={`card ${s.card} ${s.first}`}>
            <Bar w="30%" className={s.heading} />
            <Lines n={3} />
          </div>
          <div className={`card ${s.card}`}>
            <Bar w="38%" className={s.heading} />
            <Lines n={6} />
          </div>
        </div>
        <Side rows={2} />
      </div>
    </>
  );
}

function Code() {
  return (
    <div className="task-grid">
      <div className="col-main">
        <div className={`card ${s.card} ${s.first}`}>
          <div className={s.row}>
            <Bar w="3.6em" className={s.mono} />
            <Lines n={2} widths={["70%", "36%"]} />
          </div>
        </div>
        <div className={`card ${s.card}`}>
          <div className={s.fileHead}>
            <Bar w="7em" className={s.mono} />
            <Bar w="9em" className={s.button} />
          </div>
          <div className={s.code}>
            {LINES.map((w, i) => (w ? <Bar key={i} w={`${w}%`} className={s.mono} /> : <span key={i} className={s.blank} />))}
          </div>
        </div>
      </div>
      <Side rows={4} />
    </div>
  );
}

/**
 * The page a move is on its way to, drawn as its frame: the crumbs, the head and the cards it sits in, in the site's own
 * layout classes, so the page that comes takes the skeleton's place where it stood. It scrolls into view when the move
 * set off from further down a long list.
 */
export default function PageSkeleton({ shape }: { shape: Shape }) {
  const ref = useRef<HTMLDivElement>(null);
  useEffect(() => {
    const el = ref.current;
    if (el && el.getBoundingClientRect().top < 0) el.scrollIntoView({ block: "start" });
  }, []);
  return (
    <div ref={ref} className={s.page} data-skeleton={shape} aria-busy="true">
      <p className="sr-only" role="status">
        {WORDS[shape]}
      </p>
      <div className={s.frame} aria-hidden="true">
        <div className={`crumbs ${s.crumbs}`}>
          <Bar w="3.4em" />
          <Bar w={shape === "code" ? "11em" : "7em"} className={s.mono} />
        </div>
        {shape === "task" ? <Task /> : shape === "agent" ? <Agent /> : <Code />}
      </div>
    </div>
  );
}
