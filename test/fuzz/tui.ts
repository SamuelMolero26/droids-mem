import { always } from "@antithesishq/bombadil";
import { extract, weighted } from "@antithesishq/bombadil/terminal";
import { CharSets, typeFromSet } from "@antithesishq/bombadil/terminal/defaults/actions";

// exitSuccess is what detects a crash: a panic's text is lost with the alternate screen.
export { exitSuccess, noReplacementChars } from "@antithesishq/bombadil/terminal/defaults";

type Obs = { headerGone: boolean; searchWrapped: boolean; footerWrapped: boolean; unconfirmedDrop: boolean };

let typed = "";
let lost = 0;
let lastTotal: number | null = null;
let headerless = 0;
let searchWraps = 0;
let footerWraps = 0;

const obs = extract((s): Obs => {
  const action = s.lastAction;
  if (action && typeof action === "object" && "TypeText" in action) typed += action.TypeText;

  const { rows, columns } = s.grid.size;
  const text: string[] = [];
  for (let i = 0; i < rows; i++) text.push(s.grid.rowText(i));
  const running = rows >= 30 && columns >= 90 && text.join("\n").includes("KINDS");

  const m = /(\d+) memories/.exec(text[0] ?? "");
  const total = running && m ? Number(m[1]) : null;
  if (total !== null && lastTotal !== null) lost += Math.max(0, lastTotal - total);
  // A small screen hides the count; do not compare across the gap.
  lastTotal = running ? (total ?? lastTotal) : null;

  // Every row lost needs its own ctrl+d, y. The prompt itself may never be
  // drawn when both keys arrive in one frame, so count keys, not prompts.
  const confirmed = (typed.match(/\x04[yY]/g) ?? []).length;
  // A state can be sampled mid-redraw, so only a lasting absence counts. A
  // time-bounded eventually() would be satisfied by the next resize instead.
  headerless = running && !(text[0] ?? "").includes("droids") ? headerless + 1 : 0;
  // Checked per row, not only through the header: the layout has one spare row,
  // so a single wrapped row does not push the header off.
  const divider = (row: string) => /^─{20}/.test(row);
  const below = text.slice(text.findLastIndex(divider) + 1).filter((row) => row.trim() !== "");
  const top = text.findIndex(divider);
  searchWraps = running && top > 2 ? searchWraps + 1 : 0;
  footerWraps = running && below.length > 1 ? footerWraps + 1 : 0;
  return {
    headerGone: headerless >= 20,
    searchWrapped: searchWraps >= 10,
    footerWrapped: footerWraps >= 10,
    unconfirmedDrop: lost > confirmed,
  };
});

export const headerStaysVisible = always(() => !obs.current.headerGone);
export const searchRowStaysOneLine = always(() => !obs.current.searchWrapped);
export const footerRowStaysOneLine = always(() => !obs.current.footerWrapped);
export const deleteRequiresConfirmation = always(() => !obs.current.unconfirmedDrop);

const key = (k: string) => ({ TypeText: { Regexp: k } });
export const keys = weighted([
  [2, typeFromSet(CharSets.UNICODE_SAFE)], // rare: text filters the list down to nothing
  [5, key("[a-z]{1,4}")],
  [8, key("\\x7f")],
  [8, key("\\t")],
  [10, key("\\x1b\\[[AB]")], // up/down
  [4, key("\\x1b\\[[56]~")], // pgup/pgdn
  [3, key("\\x1b\\[[HF]")], // home/end
  [8, key("\\r")],
  [4, key("\\x04")], // delete prompt
  [4, key("\\x04y")], // confirmed delete
  [4, key("\\x13")], // share dialog
  [3, key("\\x13\\r")], // confirmed share
  [2, key("\\x10")], // pull
  [3, key("\\x18")], // unshare
  [4, key(" ")],
  [3, key("s")],
  [1, key("\\x1b")],
  [1, key("q")],
  [1, { Resize: { rows: [1, 60], columns: [1, 200] } }], // rare: a resize resets headerless
]);
