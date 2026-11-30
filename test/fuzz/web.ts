import { always, now } from "@antithesishq/bombadil";
import { extract, registerCustomAction, weighted } from "@antithesishq/bombadil/browser";
import { back, clicks, forward, inputs, reload, scroll } from "@antithesishq/bombadil/browser/defaults/actions";

export { noUncaughtExceptions, noUnhandledPromiseRejections } from "@antithesishq/bombadil/browser/defaults";

const page = extract((s) => ({
  stuck: "__stuck" in (s.window as any),
  injected:
    s.document.querySelector("#view img, #trail img, #view script, #trail script") !== null ||
    "__xss" in (s.window as any),
  key: s.window.location.href.includes("k=v1."),
  shell: s.document.getElementById("q") !== null && s.document.getElementById("view") !== null,
  overflow: s.document.documentElement.scrollWidth > s.window.innerWidth + 1,
  searchCut: (() => {
    const r = s.document.getElementById("q")?.getBoundingClientRect();
    return r !== undefined && (r.width < 40 || r.left < 0 || r.right > s.window.innerWidth + 1);
  })(),
  empty: s.document.getElementById("view")?.childElementCount === 0,
  broken: /\[object |undefined|NaN/.test(s.document.getElementById("view")?.textContent ?? ""),
}));

export const loadingResolves = always(() => !page.current.stuck);
export const noMarkupInjection = always(() => !page.current.injected);
export const keyLeavesAddressBar = always(now(() => page.current.shell).implies(() => !page.current.key));
export const pageFitsViewport = always(() => !page.current.overflow);
export const searchStaysUsable = always(() => !page.current.searchCut);
export const viewNeverBlank = always(() => !page.current.empty);
export const noBrokenValues = always(() => !page.current.broken);

// The wait lives in the action: an eventually() property would be satisfied as
// soon as the fuzzer clicked away from the stuck page.
const goto = registerCustomAction("goto", async (doc, win, hash: string) => {
  win.location.hash = hash;
  const loading = () => doc.getElementById("view")?.textContent === "Loading…";
  for (let i = 0; i < 100; i++) {
    await new Promise((r) => win.setTimeout(r, 50));
    if (!loading()) return;
  }
  (win as any).__stuck = true;
});
const hashes = [
  "#/", "#/sym/", "#/flow/", "#/entry/", "#/nope/", "#/pkg/nope", "#/sym/nope",
  "#/search/a", "#/search/hub", "#/flow/example.com/fuzz.Hub", "#/sym/example.com/fuzz.Hub",
  "#/pkg/example.com/fuzz", "#/search/" + encodeURIComponent("<img src=x onerror=__xss=1>"),
  "#/pkg/%", "#/sym/%E0%A4%A", "#/constructor/", "#/toString/", "#/__proto__/", "#/sym/constructor",
];

export const explore = weighted([
  [40, clicks],
  [15, inputs],
  [8, scroll],
  [6, back],
  [4, forward],
  [2, reload],
  [8, { SetViewport: { width: [320, 1920], height: [240, 1080] } }],
  ...hashes.map((h): [number, any] => [1, goto(h)]),
]);
