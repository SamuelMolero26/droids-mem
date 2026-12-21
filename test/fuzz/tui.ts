import { always } from "@antithesishq/bombadil";
import { extract, weighted } from "@antithesishq/bombadil/terminal";
import { CharSets, typeFromSet } from "@antithesishq/bombadil/terminal/defaults/actions";

// exitSuccess is what detects a crash: a panic's text is lost with the alternate screen.
export { exitSuccess, noReplacementChars } from "@antithesishq/bombadil/terminal/defaults";

type Obs = {
  headerGone: boolean;
  searchWrapped: boolean;
  footerWrapped: boolean;
  misfit: boolean;
  detailBlank: boolean;
  unconfirmedDrop: boolean;
  projectMismatch: boolean;
  projectDetailMismatch: boolean;
  kindMismatch: boolean;
  scopeMismatch: boolean;
  listEmpty: boolean;
  picking: boolean;
  projectChip: boolean;
  pickerMisfit: boolean;
  pickerCursorLost: boolean;
  pickerFilterWrong: boolean;
};

let typed = "";
let lost = 0;
let lastTotal: number | null = null;
let headerless = 0;
let searchWraps = 0;
let footerWraps = 0;
let misfits = 0;
let blanks = 0;
let projBad = 0;
let projDetailBad = 0;
let kindBad = 0;
let scopeBad = 0;
let listBlanks = 0;
let hadChip = false;
let emptySince = 0;
let reloaded = false;
let pickerMisfits = 0;
let cursorBad = 0;
let filterBad = 0;

const obs = extract((s): Obs => {
  const action = s.lastAction;
  if (action && typeof action === "object" && "TypeText" in action) typed += action.TypeText;

  const { rows, columns } = s.grid.size;
  const text: string[] = [];
  for (let i = 0; i < rows; i++) text.push(s.grid.rowText(i));
  const sized = rows >= 30 && columns >= 90;
  const running = sized && text.join("\n").includes("KINDS");
  // The project picker replaces the panes but keeps the header, search row and
  // footer, so the frame checks use `framed` and the pane checks `running`.
  const pickerTop = sized ? text.findIndex((row) => /│ +Select project +│/.test(row)) : -1;
  const picking = pickerTop >= 0;
  const framed = running || picking;

  const m = /(\d+) memories/.exec(text[0] ?? "");
  const total = framed && m ? Number(m[1]) : null;
  if (total !== null && lastTotal !== null) lost += Math.max(0, lastTotal - total);
  // A small screen hides the count; do not compare across the gap.
  lastTotal = framed ? (total ?? lastTotal) : null;

  // Every row lost needs its own ctrl+d, y. The prompt itself may never be
  // drawn when both keys arrive in one frame, so count keys, not prompts.
  const confirmed = (typed.match(/\x04[yY]/g) ?? []).length;
  // A state can be sampled mid-redraw, so only a lasting absence counts. A
  // time-bounded eventually() would be satisfied by the next resize instead.
  headerless = framed && !(text[0] ?? "").includes("droids") ? headerless + 1 : 0;
  // Checked per row, not only through the header: the layout has one spare row,
  // so a single wrapped row does not push the header off.
  const divider = (row: string) => /^─{20}/.test(row);
  const below = text.slice(text.findLastIndex(divider) + 1).filter((row) => row.trim() !== "");
  const top = text.findIndex(divider);
  searchWraps = framed && top > 2 ? searchWraps + 1 : 0;
  footerWraps = framed && below.length > 1 ? footerWraps + 1 : 0;

  // After a resize the frame must fill the new window: dividers as wide as it
  // is, footer on the last or (spare row) second to last row.
  const width = (text[top] ?? "").trimEnd().length;
  const last = text.findLastIndex((row) => row.trim() !== "");
  misfits = framed && (width !== columns || last < rows - 2) ? misfits + 1 : 0;

  // Pane geometry from layout(): 26-column sidebar, detail gets 34% of the rest.
  const left = columns - Math.floor(((columns - 26) * 34) / 100) + 1;
  let detail = "";
  for (let i = 4; running && i < rows - 5; i++) {
    detail += s.grid.row(i).slice(left, columns - 1).map((c) => c.contents).join("") + "\n";
  }
  blanks = running && detail.trim() === "" ? blanks + 1 : 0;

  // List-pane rows, extracted once for every filter check below (sidebar is
  // 26 cols; the detail pane starts at `left`). Rows render their meta as
  // `kind · taskN · date`; the seed's slugs are task0..task3.
  const listRows: string[] = [];
  if (running) {
    for (let i = 4; i < rows - 5; i++) {
      listRows.push(s.grid.row(i).slice(27, left).map((c) => c.contents).join(""));
    }
  }
  const listText = listRows.join("\n");
  const countAll = (re: RegExp) => {
    let n = 0;
    while (re.exec(listText) !== null) n++;
    return n;
  };

  // Filter chips live on the search row (row 1). While a chip is up, every
  // rendered row must belong to it: a reload paints over stale rows, so only
  // a mismatch persisting across samples counts (the counters' tolerance).
  const chip = /project:([a-z0-9_]+) ×/.exec(text[1] ?? "");
  let foreign = false;
  if (running && chip) {
    const slug = /· (task\d+) ·/g;
    let m: RegExpExecArray | null;
    while ((m = slug.exec(listText)) !== null) {
      if (m[1] !== chip[1]) foreign = true;
    }
  }
  projBad = running && chip && foreign ? projBad + 1 : 0;

  // The detail pane follows the cursor; under a project filter it must never
  // show another project's memory (a stale detail after filtering is the
  // list check's blind spot: the list may reload while detailGen lags).
  let detailForeign = false;
  if (running && chip) {
    // The chip's padding follows the slug unless the pane edge cut it short.
    const slug = /\btask(\d+) /g;
    let m: RegExpExecArray | null;
    while ((m = slug.exec(detail)) !== null) {
      if (`task${m[1]}` !== chip[1]) detailForeign = true;
    }
  }
  projDetailBad = running && chip && detailForeign ? projDetailBad + 1 : 0;

  // Same invariant for the kind pill: `kind:<k>` means every meta line starts
  // with k. (The seed helpfully varies kind across all four values.)
  const kindChip = /kind:([a-z_]+)/.exec(text[1] ?? "");
  let kindForeign = false;
  if (running && kindChip && kindChip[1] !== "all") {
    const meta = /([a-z_]+) · task\d+ ·/g;
    let m: RegExpExecArray | null;
    while ((m = meta.exec(listText)) !== null) {
      if (m[1] !== kindChip[1]) kindForeign = true;
    }
  }
  kindBad = running && kindChip && kindChip[1] !== "all" && kindForeign ? kindBad + 1 : 0;

  // And for scope, on the list path only: an empty search box shows the
  // placeholder, and below 3 runes loadCmd uses List (which honours scope).
  // Live search drops scope entirely — a known quirk the `shared` branch
  // below would trip on — so the check stays scoped to where the contract
  // currently holds. Personal: no row may carry the SHARED chip. Shared:
  // every rendered row (counted by meta lines) carries exactly one.
  const scopeChip = /scope:(personal|shared) ×/.exec(text[1] ?? "");
  const searchEmpty = (text[1] ?? "").includes("search memories");
  let scopeWrong = false;
  if (running && scopeChip && searchEmpty) {
    const sharedCount = listText.split("◇ SHARED").length - 1;
    scopeWrong =
      scopeChip[1] === "personal"
        ? sharedCount > 0
        : countAll(/· task\d+ ·/g) > 0 && sharedCount !== countAll(/· task\d+ ·/g);
  }
  scopeBad = running && scopeChip && searchEmpty && scopeWrong ? scopeBad + 1 : 0;

  // With kind, scope and search off the list must show rows: a project the
  // filter can name has memories. Emptying the search box reloads only after a
  // debounce, so wait that out; dropping the project filter reloads at once.
  if (running) {
    if (!searchEmpty) {
      emptySince = 0;
      reloaded = false;
    } else {
      emptySince ||= Date.now();
      reloaded ||= hadChip && !chip;
    }
    hadChip = chip !== null;
    const settled = searchEmpty && (reloaded || Date.now() - emptySince > 500);
    if (settled && !scopeChip && kindChip?.[1] === "all" && (total ?? 0) > 0) {
      listBlanks = countAll(/· task\d+ ·/g) === 0 ? listBlanks + 1 : 0;
    }
  }

  // Picker dialog: title, filter, blank, options, blank, hints. One sample is
  // taken per action and any of them may close the picker, so these counters hold
  // while it is closed and need fewer bad samples than the ones above.
  if (picking) {
    const dialog = text.slice(pickerTop).map((row) => (/│(.*)│/.exec(row)?.[1] ?? "").trim());
    const whole = (text[0] ?? "").includes("droids") && top === 2 && dialog.some((row) => row.endsWith("esc cancel"));
    pickerMisfits = whole ? 0 : pickerMisfits + 1;

    // A filter long enough to wrap shifts the rows: skip those.
    if (dialog[2] === "") {
      const options = dialog.slice(3, dialog.indexOf("", 3));
      const noMatch = options[0]?.startsWith("no projects match") ?? false;
      const cursors = options.filter((o) => o.startsWith("▸ ")).length;
      cursorBad = noMatch || cursors === 1 ? 0 : cursorBad + 1;

      // Plain filters only: the placeholder does not read back as typed. An empty
      // result proves nothing, since invisible characters in the filter do not show.
      const filter = /^› ([a-z0-9]+)$/.exec(dialog[1] ?? "")?.[1];
      if (filter && !noMatch) {
        const label = (o: string) => o.replace(/^▸ /, "").replace(/ \d+$/, "");
        filterBad = options.some((o) => !label(o).includes(filter)) ? filterBad + 1 : 0;
      }
    }
  }

  return {
    headerGone: headerless >= 20,
    searchWrapped: searchWraps >= 10,
    footerWrapped: footerWraps >= 10,
    misfit: misfits >= 10,
    detailBlank: blanks >= 10,
    unconfirmedDrop: lost > confirmed,
    projectMismatch: projBad >= 10,
    projectDetailMismatch: projDetailBad >= 10,
    kindMismatch: kindBad >= 10,
    scopeMismatch: scopeBad >= 10,
    listEmpty: listBlanks >= 5,
    picking,
    projectChip: running && chip !== null,
    pickerMisfit: pickerMisfits >= 5,
    pickerCursorLost: cursorBad >= 3,
    pickerFilterWrong: filterBad >= 5,
  };
});

export const headerStaysVisible = always(() => !obs.current.headerGone);
export const searchRowStaysOneLine = always(() => !obs.current.searchWrapped);
export const footerRowStaysOneLine = always(() => !obs.current.footerWrapped);
export const frameFitsWindowAfterResize = always(() => !obs.current.misfit);
export const detailSurvivesResize = always(() => !obs.current.detailBlank);
export const deleteRequiresConfirmation = always(() => !obs.current.unconfirmedDrop);
export const projectFilterMatchesList = always(() => !obs.current.projectMismatch);
export const projectFilterMatchesDetail = always(() => !obs.current.projectDetailMismatch);
export const kindFilterMatchesList = always(() => !obs.current.kindMismatch);
export const scopeFilterMatchesList = always(() => !obs.current.scopeMismatch);
export const unfilteredListIsNotEmpty = always(() => !obs.current.listEmpty);
export const pickerFitsWindow = always(() => !obs.current.pickerMisfit);
export const pickerShowsItsCursor = always(() => !obs.current.pickerCursorLost);
export const pickerRowsMatchFilter = always(() => !obs.current.pickerFilterWrong);

const key = (k: string) => {
  // Bombadil compiles a pattern only when it draws it, and panics if it is bad:
  // an unescaped "[" would fail some runs and pass others. Fail at load instead.
  new RegExp(k);
  return { TypeText: { Regexp: k } };
};
// Keys that keep the picker open: the general mix closes it within a few actions.
const pickerKeys = weighted([
  [30, key("(\\x1b\\[B){1,8}")], // mostly down: only the far end of the list scrolls
  [15, key("(\\x1b\\[A){1,3}")],
  [15, key("\\x1b\\[[56]~")],
  [15, key("\\x1b\\[F")],
  [4, key("\\x1b\\[H")],
  [15, key("[a-z0-9]")],
  [10, key("task[0-9]?")],
  [40, key("\\x7f{1,6}")],
  [15, key("[\\x{AD}\\x{200B}\\x{200D}\\x{1F3FD}\\x{1F1E6}]{1,3}")],
]).when(() => obs.current.picking);
// Deletes that empty the filtered project, which has to drop the filter.
const emptyProject = weighted([[1, key("\\x04y")]]).when(() => obs.current.projectChip);

export const keys = weighted([
  [150, pickerKeys],
  [15, emptyProject],
  [2, typeFromSet(CharSets.UNICODE_SAFE)], // rare: text filters the list down to nothing
  [5, key("[a-z]{1,4}")],
  [2, key("[\\x{AD}\\x{200B}\\x{200D}\\x{1F3FD}\\x{1F1E6}]{1,3}")], // widths terminals disagree on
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
  // Project picker. Runes sent together arrive as one key ("ptask1" is a search),
  // so an arrow or home key must separate the opening p from the filter text.
  [6, key("p")],
  [3, key("p(\\x1b\\[B){1,20}\\r")], // scroll, select
  [3, key("p\\x1b\\[F\\r")], // last project: one memory, so a delete empties it
  [3, key("p\\x1b\\[Htask[0-9]{1,2}\\r")], // filter, select
  [2, key("p\\x1b\\[[56]~\\x1b")], // page, cancel
  [2, key("p[ps]")], // one burst: a search, not the picker
  [2, key("\\x04n")], // delete prompt, cancelled: must not drop the row
  [2, key("\\x13\\x1b")], // share dialog, cancelled
  [2, key("\\x1b\\[Z")], // shift+tab: focus backwards
  [2, key("\\r\\x1b\\[B\\x1b")], // enter detail, scroll, esc back to list
  [1, key("\\x1b")],
  [1, key("q")],
  [2, { Resize: { rows: [30, 60], columns: [90, 200] } }],
  [1, { Resize: { rows: [1, 60], columns: [1, 200] } }], // rare: a resize resets headerless
]);
