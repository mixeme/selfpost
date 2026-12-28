// The polling of panel.js, run in node against a stand-in for the few parts
// of the DOM and htmx it uses, with a clock the test moves. Run by
// TestPanelJS (paneljs_test.go): node poll_test.js <panel.js>.
// Exits non-zero with what went wrong.
"use strict";
const fs = require("fs");
const vm = require("vm");

const failures = [];
function check(cond, what) {
  if (!cond) failures.push(what);
}

// --- the clock ------------------------------------------------------------
let now = 1000000;
let timers = [];
let nextTimer = 1;
function setTimeout(fn, ms) {
  const id = nextTimer++;
  timers.push({ id, at: now + ms, ms, fn });
  return id;
}
function clearTimeout(id) {
  timers = timers.filter((t) => t.id !== id);
}
function pendingDelays() {
  return timers.map((t) => t.ms);
}
function advance(ms) {
  now += ms;
  const due = timers.filter((t) => t.at <= now);
  timers = timers.filter((t) => t.at > now);
  due.forEach((t) => t.fn());
}
const FakeDate = { now: () => now };

// --- the page ---------------------------------------------------------------
function element(id, attrs, children) {
  return {
    id,
    attrs: Object.assign({}, attrs),
    children: children || [],
    hasAttribute(n) { return n in this.attrs; },
    getAttribute(n) { return n in this.attrs ? this.attrs[n] : null; },
    removeAttribute(n) { delete this.attrs[n]; },
    querySelectorAll(sel) {
      if (sel === "[data-poll]") return this.children.filter((e) => e.hasAttribute("data-poll"));
      if (sel === "[popover]") return this.popovers || [];
      return [];
    },
  };
}
const listeners = { document: {}, body: {}, window: {} };
function on(where) {
  return (type, fn) => {
    (listeners[where][type] = listeners[where][type] || []).push(fn);
  };
}
let inPage = {};
const document = {
  hidden: false,
  addEventListener: on("document"),
  body: { addEventListener: on("body") },
  getElementById: (id) => inPage[id] || null,
  querySelectorAll: (sel) => (sel === "[data-poll]" ? Object.values(inPage).filter((e) => e.hasAttribute("data-poll")) : []),
};
const window = { addEventListener: on("window"), confirm: () => true };
const requests = [];
const htmx = {
  config: {},
  ajax(verb, path, ctx) {
    requests.push({ verb, path, ctx });
  },
};
// The operator moved the mouse: the page counts as in use for 30 s.
function activity() {
  (listeners.document.mousemove || []).forEach((fn) => fn({}));
}
function fireBody(type, detail) {
  const ev = { type, detail, target: detail.elt, defaultPrevented: false };
  ev.preventDefault = () => { ev.defaultPrevented = true; };
  (listeners.body[type] || []).forEach((fn) => fn(ev));
  return ev;
}
function fireDocument(type, detail) {
  (listeners.document[type] || []).forEach((fn) => fn({ type, detail, target: detail.elt }));
}

// The page as it loads: one polled box, already holding a fresh reading.
const box = element("overview-stats", { "data-poll": "", "data-poll-get": "/overview/stats" });
inPage = { [box.id]: box };

vm.runInNewContext(fs.readFileSync(process.argv[2], "utf8"), {
  document, window, htmx, setTimeout, clearTimeout, Date: FakeDate,
  Object, Math, console,
});

// --- the cases --------------------------------------------------------------
// A request that never ends is ended: htmx's default is no timeout.
check(htmx.config.timeout === 30000, "htmx.config.timeout is " + htmx.config.timeout + ", want 30000");

// The first refresh waits its turn, 5 s: the page holds a fresh reading, and
// asking at once drew the same table twice within a second of every load
// (2026-10-28).
check(requests.length === 0, "a refresh was asked for as the page loaded");
check(pendingDelays().join() === "5000", "at load: waits " + pendingDelays() + ", want 5000");
advance(5000);
check(requests.length === 1, "no refresh was asked for after 5 s");
check(requests[0] && requests[0].ctx.source === box, "the refresh does not name the box as its source");
check(requests[0] && requests[0].ctx.target === "#overview-stats", "the refresh targets " + (requests[0] && requests[0].ctx.target));

// Failures in a row - an error answer, a dropped connection, a timeout -
// each double the wait, up to a minute; a refresh is always scheduled.
const waits = [];
for (let i = 0; i < 5; i++) {
  activity();
  fireBody("htmx:afterRequest", { target: box, elt: box, successful: i === 0 ? false : undefined });
  waits.push(pendingDelays().join());
  advance(Number(pendingDelays()[0] || 0));
}
check(waits.join(" ") === "10000 20000 40000 60000 60000", "the waits after failures in a row: " + waits.join(" ") + ", want 10000 20000 40000 60000 60000");
check(requests.length === 6, "refreshes asked for: " + requests.length + ", want one per wait");

// One that works puts the wait back.
activity();
fireBody("htmx:afterRequest", { target: box, elt: box, successful: true });
check(pendingDelays().join() === "5000", "after failures and a success: waits " + pendingDelays() + ", want 5000");

// A swap replaced the box: the event that reaches the body comes from a
// parent and names the old box as its target; the new one is scheduled.
timers = [];
const fresh = element("overview-stats", { "data-poll": "", "data-poll-get": "/overview/stats" });
inPage = { [fresh.id]: fresh };
activity();
fireBody("htmx:afterRequest", { target: box, elt: { id: "main" }, successful: true });
check(pendingDelays().join() === "5000", "after a swap: waits " + pendingDelays() + ", want 5000");
advance(5000);
check(requests[requests.length - 1].ctx.source === fresh, "the refresh after a swap is not the new box's");

// Idle for longer than 30 s: 30 s between refreshes, doubled from there.
timers = [];
now += 31000;
fireBody("htmx:afterRequest", { target: fresh, elt: fresh, successful: true });
check(pendingDelays().join() === "30000", "idle: waits " + pendingDelays() + ", want 30000");
fireBody("htmx:afterRequest", { target: fresh, elt: fresh, successful: false });
check(pendingDelays().join() === "60000", "idle, one failure: waits " + pendingDelays() + ", want 60000");

// A hidden tab schedules nothing.
timers = [];
document.hidden = true;
fireBody("htmx:afterRequest", { target: fresh, elt: fresh, successful: true });
check(timers.length === 0, "a hidden tab scheduled a refresh");
document.hidden = false;

// A request of something that is not a polled box is not its business.
timers = [];
inPage.other = element("other", {});
fireBody("htmx:afterRequest", { target: inPage.other, elt: inPage.other, successful: true });
check(timers.length === 0, "a request of a box that does not poll scheduled a refresh");

// A polled box first inserted by another HTMX request gets its own schedule,
// whether it is the inserted root or a descendant of it.
timers = [];
activity();
const inserted = element("inserted-poll", { "data-poll": "", "data-poll-get": "/inserted" });
inPage[inserted.id] = inserted;
fireDocument("htmx:load", { elt: inserted });
check(pendingDelays().join() === "5000", "an inserted polled root: waits " + pendingDelays() + ", want 5000");

timers = [];
const nested = element("nested-poll", { "data-poll": "", "data-poll-get": "/nested" });
inPage[nested.id] = nested;
fireDocument("htmx:load", { elt: element("inserted-parent", {}, [nested]) });
check(pendingDelays().join() === "5000", "an inserted polled descendant: waits " + pendingDelays() + ", want 5000");
advance(5000);
check(requests[requests.length - 1].ctx.source === nested, "the inserted descendant's refresh is not its own");

// A sheet popover inside a polled box holds the refresh off: replacing the
// box would remove the open popover from the DOM. Once it closes, the next
// turn asks again (owner's phone recording, 2026-12-28).
timers = [];
activity();
const sheet = { open: true, matches: (sel) => sel === ":popover-open" && sheet.open };
const withSheet = element("in-log-rows", { "data-poll": "", "data-poll-get": "/inbound/log/fragment" });
withSheet.popovers = [sheet];
inPage[withSheet.id] = withSheet;
fireDocument("htmx:load", { elt: withSheet });
const beforeOpen = requests.length;
advance(5000);
check(requests.length === beforeOpen, "a refresh was sent while a sheet inside the box is open");
check(pendingDelays().join() === "5000", "after holding a refresh for an open sheet: waits " + pendingDelays() + ", want 5000");
sheet.open = false;
advance(5000);
check(requests.length === beforeOpen + 1, "no refresh after the sheet closed");
check(requests[requests.length - 1].path === "/inbound/log/fragment", "refresh URL read from data-poll-get: " + requests[requests.length - 1].path);

// A request already in flight is not allowed to swap over an open sheet.
sheet.open = true;
timers = [];
const xhr = {};
let beforeSwapEv = fireBody("htmx:beforeSwap", { target: withSheet, elt: withSheet, xhr });
check(beforeSwapEv.defaultPrevented === true, "htmx:beforeSwap on a box with an open sheet was not cancelled");
// htmx returns before setting detail.successful; afterRequest still fires and
// must schedule 5 s (active), not double the failure backoff to 10 s.
fireBody("htmx:afterRequest", { target: withSheet, elt: withSheet, xhr });
check(pendingDelays().join() === "5000", "after a held swap: waits " + pendingDelays() + ", want 5000");
sheet.open = false;
beforeSwapEv = fireBody("htmx:beforeSwap", { target: withSheet, elt: withSheet, xhr: {} });
check(beforeSwapEv.defaultPrevented === false, "htmx:beforeSwap cancelled with no open sheet");

if (failures.length) {
  console.log(failures.join("\n"));
  process.exit(1);
}
console.log("ok");
