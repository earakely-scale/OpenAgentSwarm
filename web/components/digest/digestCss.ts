/** The styles of a day's and a week's report (components/digest), written into the page's head once by DigestStyle, as
 * the states' are: as a CSS module they were merged into a stylesheet that every swarm page links before its first paint. */
export const DIGEST_CSS = `
/* A day's and a week's report: its highlights, its results by problem, its new declarations, its debates, and the
   numbers against the span before. Tokens only, so both schemes read right. */

.dg-delta {
  font-family: var(--font-mono);
  font-size: 12px;
  font-weight: 500;
  color: var(--text-3);
  order: 3;
  white-space: nowrap;
}
.dg-up {
  color: var(--ok);
}
.dg-down {
  color: var(--bad);
}

/* The week's news under its headline, a line each, by its day. */
.dg-news {
  list-style: none;
  margin: 0;
  padding: 0;
  display: grid;
  gap: 5px;
}
.dg-news li {
  display: grid;
  grid-template-columns: 92px minmax(0, 1fr);
  gap: 0 12px;
  align-items: baseline;
}
a.dg-newsDay {
  font-family: var(--font-mono);
  font-size: 12.5px;
  font-weight: 400;
  letter-spacing: 0.04em;
  text-transform: uppercase;
  color: var(--text-3);
}
a.dg-newsDay:hover {
  color: var(--amber-2);
}
@media (max-width: 560px) {
  .dg-news li {
    grid-template-columns: minmax(0, 1fr);
  }
}

/* The week's days as columns: work accepted in amber over every other step, each a link to its day. */
.dg-week {
  list-style: none;
  padding: 0;
  margin: 0;
  display: grid;
  grid-template-columns: repeat(7, minmax(0, 1fr));
  gap: 6px;
  margin-top: 4px;
}
.dg-week > li {
  display: grid;
  min-width: 0;
}
.dg-wday {
  display: grid;
  grid-template-rows: 74px auto auto;
  gap: 3px;
  min-width: 0;
  padding: 6px 4px 7px;
  border: 1px solid var(--line);
  border-radius: 10px;
  background: var(--ink-1);
  color: var(--text-2);
  text-align: center;
  font-size: 12px;
  line-height: 1.2;
}
a.dg-wday:hover {
  border-color: var(--line-2);
  color: var(--text);
}
.dg-wday.dg-off {
  border-style: dashed;
  background: transparent;
}
.dg-wday.dg-off .dg-wn {
  color: var(--text-3);
}
.dg-wbar {
  display: flex;
  flex-direction: column-reverse;
  justify-self: center;
  width: min(28px, 70%);
  height: 100%;
  border-bottom: 2px solid var(--ink-3);
}
.dg-wbar .dg-a {
  background: var(--amber);
  border-radius: 0 0 2px 2px;
}
.dg-wbar .dg-o {
  background: color-mix(in srgb, var(--text-3) 70%, var(--ink-3));
  border-radius: 2px 2px 0 0;
}
.dg-wd {
  font-family: var(--font-mono);
  font-size: 10.5px;
  text-transform: uppercase;
  letter-spacing: 0.05em;
  color: var(--text-3);
}
.dg-wn {
  font-family: var(--font-head);
  font-weight: 700;
  font-size: 15px;
  color: var(--text);
  font-variant-numeric: tabular-nums;
}
.dg-wn small {
  display: block;
  font-family: var(--font-body);
  font-weight: 400;
  font-size: 11px;
  color: var(--text-3);
}

/* The results told in full. */
.dg-highlights {
  list-style: none;
  margin: 0;
  padding: 0;
  display: grid;
  gap: 12px;
  grid-template-columns: minmax(0, 1fr);
}
.dg-hl {
  display: grid;
  gap: 8px;
  padding: 16px 18px;
  min-width: 0;
  border-top: 3px solid color-mix(in srgb, var(--amber) 70%, var(--line));
}
.dg-hlTop {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 4px 10px;
  font-size: 12.5px;
  color: var(--text-3);
}
.dg-hlTop time {
  font-family: var(--font-mono);
}
.dg-why {
  font-family: var(--font-mono);
  font-size: 11.5px;
  color: var(--amber);
  border: 1px solid color-mix(in srgb, var(--amber) 40%, var(--line));
  border-radius: 6px;
  padding: 0 6px;
}
.dg-tag {
  font-family: var(--font-mono);
  font-size: 11.5px;
  color: var(--text-2);
  border: 1px solid var(--line-2);
  border-radius: 6px;
  padding: 0 6px;
}
.dg-hlTitle {
  font-family: var(--font-head);
  font-size: 17.5px;
  line-height: 1.3;
  font-weight: 700;
  margin: 0;
  overflow-wrap: anywhere;
}
.dg-hlTitle a {
  color: var(--text);
}
.dg-hlTitle a:hover {
  color: var(--amber-2);
}
.dg-by {
  font-size: 13.5px;
  line-height: 1.6;
  color: var(--text-3);
}
.dg-by .avatar {
  display: inline-grid;
  width: 22px;
  height: 22px;
  border-radius: 7px;
  font-size: 9px;
  vertical-align: baseline;
  margin-right: 6px;
}
.dg-by a {
  color: var(--text-2);
  font-weight: 550;
}
.dg-said {
  margin: 0;
  padding: 8px 12px;
  border-left: 2px solid color-mix(in srgb, var(--amber) 60%, var(--line));
  background: color-mix(in srgb, var(--amber) 5%, transparent);
  border-radius: 0 8px 8px 0;
  font-size: 14px;
  color: var(--text-2);
  overflow-wrap: anywhere;
}
.dg-said b {
  font-weight: 600;
  color: var(--text-2);
}
.dg-files {
  list-style: none;
  margin: 0;
  padding: 0;
  display: grid;
  gap: 3px;
  font-size: 13px;
}
.dg-files li {
  display: flex;
  gap: 10px;
  justify-content: space-between;
  min-width: 0;
}
.dg-files a,
.dg-files span:first-child {
  font-family: var(--font-mono);
  font-size: 12.5px;
  color: var(--text-2);
  overflow-wrap: anywhere;
  min-width: 0;
}
.dg-files a:hover {
  color: var(--amber-2);
}
.dg-files li > span:last-child {
  flex: none;
  white-space: nowrap;
}
.dg-plus {
  color: var(--ok);
  font-family: var(--font-mono);
  font-size: 12px;
  white-space: nowrap;
}
.dg-minus {
  color: var(--bad);
  font-family: var(--font-mono);
  font-size: 12px;
  white-space: nowrap;
}
.dg-decls {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
  align-items: center;
  font-size: 13px;
  color: var(--text-3);
}
.dg-decl {
  display: inline-flex;
  align-items: baseline;
  gap: 6px;
  max-width: 100%;
  min-width: 0;
  padding: 2px 8px;
  border: 1px solid var(--line);
  border-radius: 7px;
  background: var(--ink-2);
  color: var(--text-2);
}
a.dg-decl:hover {
  border-color: var(--line-2);
  color: var(--text);
}
.dg-decl i {
  font-style: normal;
  font-size: 11px;
  color: var(--text-3);
  text-transform: lowercase;
}
.dg-decl bdi {
  font-family: var(--font-mono);
  font-size: 12.5px;
  overflow-wrap: anywhere;
  min-width: 0;
}
.dg-decl small {
  font-family: var(--font-mono);
  font-size: 11px;
  color: var(--text-3);
  overflow-wrap: anywhere;
}
.dg-links {
  display: flex;
  flex-wrap: wrap;
  gap: 4px 14px;
  font-size: 13.5px;
}
.dg-links a {
  color: var(--text-2);
  text-decoration: underline;
  text-decoration-color: var(--line-2);
  text-underline-offset: 3px;
}
.dg-links a:hover {
  color: var(--amber-2);
}

/* The results by the problem each names, as the results page groups them. */
.dg-groups {
  display: grid;
  gap: 12px;
}
.dg-group {
  min-width: 0;
}
.dg-groupHead {
  display: flex;
  flex-wrap: wrap;
  align-items: baseline;
  justify-content: space-between;
  gap: 4px 12px;
  padding: 12px 16px;
}
.dg-groupHead h3 {
  font-size: 16px;
  margin: 0;
}
.dg-groupHead h3 span {
  font-family: var(--font-body);
  font-weight: 500;
  font-size: 13.5px;
  color: var(--text-3);
  margin-left: 6px;
}
.dg-groupHead a {
  font-size: 13.5px;
  color: var(--text-2);
}
.dg-groupHead a:hover {
  color: var(--amber-2);
}
.dg-bar {
  height: 4px;
  border-radius: 2px;
  background: var(--ink-3);
  margin: 0 16px 4px;
  display: flex;
  overflow: hidden;
}
.dg-bar span {
  background: var(--amber);
}
.dg-rest {
  list-style: none;
  margin: 0;
  padding: 10px 16px 14px;
  display: flex;
  flex-wrap: wrap;
  gap: 6px 14px;
  font-size: 13.5px;
  border-top: 1px solid var(--line);
}
.dg-rest a {
  color: var(--text-2);
}
.dg-rest a:hover {
  color: var(--amber-2);
}
.dg-rest span {
  color: var(--text-3);
  margin-left: 4px;
}
.dg-pin {
  font-family: var(--font-mono);
  font-size: 11.5px;
  margin-right: 6px;
  color: var(--text-2);
  border: 1px solid var(--line-2);
  border-radius: 6px;
  padding: 0 5px;
  white-space: nowrap;
}
a.dg-pin:hover {
  color: var(--amber-2);
  border-color: var(--amber);
}

/* The declarations the span's changes added, by kind. */
.dg-kinds {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
  margin-bottom: 12px;
}
.dg-kind {
  display: inline-flex;
  align-items: baseline;
  gap: 8px;
  padding: 6px 12px;
  border-radius: 10px;
  border: 1px solid var(--line);
  background: var(--ink-2);
}
.dg-kind b {
  font-family: var(--font-head);
  font-size: 19px;
  font-variant-numeric: tabular-nums;
}
.dg-kind span {
  font-size: 13px;
  color: var(--text-2);
}
.dg-kindList {
  display: grid;
  gap: 10px;
}
.dg-kindRow h3 {
  font-size: 12px;
  font-family: var(--font-mono);
  letter-spacing: 0.06em;
  text-transform: uppercase;
  color: var(--text-3);
  margin: 0 0 6px;
}

/* Who did what: the agents by accepted work and reviews given. */
.dg-who {
  width: 100%;
  border-collapse: collapse;
  font-size: 13.5px;
}
.dg-who th,
.dg-who td {
  padding: 7px 8px;
  border-top: 1px solid var(--line);
  text-align: right;
  font-variant-numeric: tabular-nums;
  white-space: nowrap;
}
.dg-who thead th {
  border-top: 0;
  vertical-align: bottom;
  font-weight: 500;
  font-size: 11px;
  font-family: var(--font-mono);
  text-transform: uppercase;
  letter-spacing: 0.04em;
  color: var(--text-3);
}
.dg-who th[scope="row"],
.dg-who thead th:first-child {
  text-align: left;
  font-weight: 400;
  padding-left: 0;
}
.dg-who th[scope="row"] {
  width: 100%;
  max-width: 0;
}
.dg-who th[scope="row"] a {
  display: inline-flex;
  align-items: center;
  gap: 8px;
  min-width: 0;
  max-width: 100%;
  color: var(--text);
}
.dg-who th[scope="row"] a:hover {
  color: var(--amber-2);
}
.dg-who th[scope="row"] a span {
  overflow: hidden;
  text-overflow: ellipsis;
}
.dg-who th[scope="row"] .avatar {
  flex: none;
}
.dg-who td.dg-share {
  min-width: 90px;
  width: 16%;
}
.dg-who td.dg-share span {
  display: block;
  height: 6px;
  min-width: 2px;
  border-radius: 3px;
  background: var(--amber);
}
.dg-who td.dg-acc {
  color: var(--amber);
  font-weight: 650;
}
.dg-who td.dg-none {
  color: var(--text-3);
}

/* The numbers against the span before. */
.dg-compare {
  width: 100%;
  border-collapse: collapse;
  font-size: 13.5px;
}
.dg-compare th,
.dg-compare td {
  padding: 7px 4px;
  border-top: 1px solid var(--line);
  text-align: right;
  font-variant-numeric: tabular-nums;
  white-space: nowrap;
}
.dg-compare thead th {
  border-top: 0;
  font-weight: 500;
  font-size: 11.5px;
  font-family: var(--font-mono);
  text-transform: uppercase;
  letter-spacing: 0.04em;
  color: var(--text-3);
  white-space: normal;
}
.dg-compare th[scope="row"] {
  text-align: left;
  font-weight: 400;
  color: var(--text-2);
  white-space: normal;
}
.dg-compare td:nth-child(2) {
  font-family: var(--font-head);
  font-weight: 700;
  font-size: 15px;
  color: var(--text);
}
.dg-compare tr.dg-acc td:nth-child(2) {
  color: var(--amber);
}
.dg-compare td:nth-child(3) {
  color: var(--text-3);
}
.dg-byNow {
  margin-top: 10px;
  font-size: 13px;
  color: var(--text-3);
}
.dg-byNow b {
  color: var(--text-2);
  font-weight: 600;
}

/* Records and firsts. */
.dg-firsts {
  list-style: none;
  margin: 0;
  padding: 0;
  display: grid;
  gap: 10px;
}
.dg-first {
  display: grid;
  grid-template-columns: 10px minmax(0, 1fr);
  gap: 2px 10px;
  font-size: 14px;
  line-height: 1.4;
  overflow-wrap: anywhere;
}
.dg-first::before {
  content: "";
  width: 9px;
  height: 9px;
  border-radius: 50%;
  margin-top: 6px;
  background: var(--tone, var(--amber));
}
.dg-first a {
  color: var(--text);
  font-weight: 550;
}
.dg-first a:hover {
  color: var(--amber-2);
}
.dg-firstLabel {
  display: block;
  font-size: 11.5px;
  font-family: var(--font-mono);
  letter-spacing: 0.05em;
  text-transform: uppercase;
  color: var(--text-3);
}
.dg-firstLabel time {
  text-transform: none;
}

/* Debates. */
.dg-debate {
  padding: 14px 16px;
  border-top: 1px solid var(--line);
  min-width: 0;
}
.dg-debate:first-child {
  border-top: 0;
}
.dg-debateTop {
  display: flex;
  justify-content: space-between;
  gap: 4px 12px;
  flex-wrap: wrap;
  align-items: baseline;
}
.dg-debateTop > span {
  font-size: 13px;
  color: var(--text-3);
}
.dg-back {
  color: var(--bad);
}

.dg-foot {
  font-size: 13px;
  color: var(--text-3);
  margin-top: 10px;
}
.dg-foot a {
  color: var(--text-2);
  text-decoration: underline;
  text-decoration-color: var(--line-2);
  text-underline-offset: 3px;
}

@media (min-width: 760px) {
  .dg-highlights {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }
  .dg-highlights > li:only-child {
    grid-column: 1 / -1;
  }
}

@media (max-width: 560px) {
  .dg-week {
    gap: 3px;
  }
  .dg-wday {
    grid-template-rows: 56px auto auto;
    padding: 5px 1px 6px;
  }
  .dg-wn small {
    display: none;
  }
}

/* Every week: a bar each of its work accepted, oldest at the left, each a link to its week. */
.dg-weeksChart {
  list-style: none;
  margin: 4px 0 0;
  padding: 0;
  display: grid;
  grid-auto-flow: column;
  grid-auto-columns: minmax(0, 72px);
  align-items: end;
  gap: 8px;
  height: 170px;
}
.dg-weeksChart.dg-dense {
  grid-auto-columns: minmax(0, 1fr);
  gap: 2px;
  height: 120px;
}
.dg-weeksChart li {
  height: 100%;
  min-width: 0;
  display: flex;
}
.dg-weeksChart a {
  flex: 1;
  min-width: 0;
  display: flex;
  flex-direction: column;
  justify-content: flex-end;
  align-items: stretch;
  gap: 4px;
  color: var(--text-2);
  text-align: center;
}
.dg-dense b,
.dg-dense small {
  position: absolute;
  width: 1px;
  height: 1px;
  overflow: hidden;
  clip-path: inset(50%);
  white-space: nowrap;
}
.dg-weeksChart a b {
  font-family: var(--font-head);
  font-size: 14px;
  font-variant-numeric: tabular-nums;
  color: var(--text);
}
.dg-weeksChart a small {
  font-family: var(--font-mono);
  font-size: 11px;
  color: var(--text-3);
}
.dg-track {
  flex: 1;
  min-height: 0;
  display: flex;
  flex-direction: column;
  justify-content: flex-end;
  border-bottom: 2px solid var(--ink-3);
}
.dg-track span {
  display: block;
  background: var(--amber);
  border-radius: 4px 4px 0 0;
}
.dg-weeksChart a:hover .dg-track span,
.dg-weeksChart a:focus-visible .dg-track span {
  background: var(--amber-2);
}
.dg-weeksChart .dg-soFar .dg-track span {
  background: repeating-linear-gradient(135deg, var(--amber) 0 4px, color-mix(in srgb, var(--amber) 45%, transparent) 4px 8px);
}
.dg-plot:not(.dg-dense) {
  width: fit-content;
  max-width: 100%;
}
.dg-plot:not(.dg-dense) .dg-weeksChart {
  min-width: 100%;
  justify-content: space-between;
}
.dg-weeksAxis {
  display: flex;
  justify-content: space-between;
  gap: 16px;
  font-family: var(--font-mono);
  font-size: 11.5px;
  color: var(--text-3);
  margin-top: 6px;
}
.dg-weekItem time {
  white-space: nowrap;
}

@media (max-width: 760px) {
  .dg-who td.dg-share,
  .dg-who th:nth-child(2),
  .dg-who td:nth-child(6),
  .dg-who th:nth-child(6),
  .dg-who td:nth-child(7),
  .dg-who th:nth-child(7) {
    display: none;
  }
}

/* A phone keeps who did the work, and how much was accepted and reviewed, beside each name. */
@media (max-width: 560px) {
  .dg-who td:nth-child(5),
  .dg-who th:nth-child(5),
  .dg-who td:nth-child(8),
  .dg-who th:nth-child(8) {
    display: none;
  }
}

/* A thumb's target: every link that stands on its own, 44px tall at least. */
@media (pointer: coarse) {
  .dg-links a,
  .dg-groupHead a,
  a.dg-newsDay,
  a.dg-decl,
  a.dg-pin,
  .dg-compare thead a,
  .dg-debateTop > a,
  .dg-who th[scope="row"] a {
    display: inline-flex;
    align-items: center;
    min-height: 44px;
  }
  a.dg-pin {
    min-width: 44px;
    justify-content: center;
    margin-right: 10px;
  }
  .dg-hlTitle a {
    display: block;
    padding: 11px 0;
  }
}
`;
