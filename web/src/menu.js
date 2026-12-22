// Mark's menus, in place of the browser's. A menu opens at a point,
// takes the keyboard (arrows, Enter, Esc, a letter) and may open others at its
// side; it gives the focus back when it goes.
let open = []; // the menu and the ones opened from it: {el, items, at}
let was = null;

export function closeMenu(refocus = true) {
  if (!open.length) return;
  for (const m of open) m.el.remove();
  open = [];
  removeEventListener("mousedown", outside, true);
  removeEventListener("keydown", key, true);
  removeEventListener("resize", drop);
  removeEventListener("blur", drop);
  if (refocus && was && was.isConnected) was.focus({ preventScroll: true });
  was = null;
}
const drop = () => closeMenu(false);
const outside = (e) => { if (!open.some((m) => m.el.contains(e.target))) closeMenu(false); };
const usable = (it) => it !== "-" && !it.html && !it.off;

// menu shows items at x, y: "-" is a line; {label, hint, run, sub, on, off,
// html}. label and hint are HTML. sub is a list, or a function that gives one.
// above keeps it over that height (a menu from the bottom bar); at is the item
// chosen from the start.
export function menu(x, y, items, { above, at = -1 } = {}) {
  closeMenu(false);
  was = document.activeElement;
  build(x, y, items, { above, at });
  addEventListener("mousedown", outside, true);
  addEventListener("keydown", key, true);
  addEventListener("resize", drop);
  addEventListener("blur", drop);
}

const CHEV = `<svg class="li mn-go" viewBox="0 0 24 24" width="13" height="13" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="m9 18 6-6-6-6"/></svg>`;
const CHECK = `<svg class="li" viewBox="0 0 24 24" width="13" height="13" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round"><path d="M20 6 9 17l-5-5"/></svg>`;

function build(x, y, items, { above, at = -1, from } = {}) {
  items = items.filter(Boolean).filter((it, i, a) => it !== "-" || (i && i < a.length - 1 && a[i - 1] !== "-"));
  const el = document.createElement("div"), checks = items.some((it) => "on" in Object(it));
  el.className = "tv-menu"; el.setAttribute("role", "menu"); el.tabIndex = -1;
  el.innerHTML = items.map((it, i) => it === "-" ? `<div class="tv-msep"></div>` : it.html ? `<div class="tv-mrow" data-mi="${i}">${it.html}</div>`
    : `<button type="button" tabindex="-1" role="menuitem" data-mi="${i}"${it.off ? " disabled" : ""}>${checks ? `<span class="mn-ck">${it.on ? CHECK : ""}</span>` : ""}<span class="mn-l">${it.label}</span>${it.hint ? `<span class="dim">${it.hint}</span>` : ""}${it.sub ? CHEV : ""}</button>`).join("");
  document.body.appendChild(el);
  const m = { el, items, at }, level = open.length;
  open.push(m);
  const r = el.getBoundingClientRect();
  let left = Math.min(x, innerWidth - r.width - 8), top = above != null ? above - r.height - 6 : Math.min(y, innerHeight - r.height - 8);
  if (from && x + r.width > innerWidth - 8) left = from.left - r.width + 4; // no room: to the other side
  el.style.left = Math.max(8, left) + "px"; el.style.top = Math.max(8, top) + "px";
  el.addEventListener("click", (e) => { const b = e.target.closest("[data-mi]"); if (b && !b.disabled) pick(m, +b.dataset.mi, e); });
  let t = 0;
  el.addEventListener("mousemove", (e) => {
    const b = e.target.closest("button[data-mi]"), i = b ? +b.dataset.mi : -1;
    if (i < 0 || i === m.at && open.length > level + 1 || i === m.at && !m.items[i].sub) return;
    if (i !== m.at) { mark(m, i); clearTimeout(t); t = setTimeout(() => { if (m.at !== i || open[level] !== m) return; trim(level); if (m.items[i].sub) side(m, i); }, 140); }
  });
  el.addEventListener("contextmenu", (e) => e.preventDefault());
  mark(m, at);
  el.focus({ preventScroll: true });
}
function trim(level) { while (open.length > level + 1) open.pop().el.remove(); }
function mark(m, i) {
  m.at = i;
  m.el.querySelectorAll(".on").forEach((b) => b.classList.remove("on"));
  const b = i >= 0 && m.el.querySelector(`button[data-mi="${i}"]`);
  if (b) { b.classList.add("on"); b.scrollIntoView({ block: "nearest" }); }
}
async function side(m, i, first) {
  const it = m.items[i], list = typeof it.sub === "function" ? await it.sub() : it.sub;
  if (open[open.length - 1] !== m || m.at !== i) return;
  const r = m.el.querySelector(`button[data-mi="${i}"]`).getBoundingClientRect(), box = m.el.getBoundingClientRect();
  build(box.right - 4, r.top - 5, list, { from: box, at: first ? list.findIndex(usable) : -1 });
}
function pick(m, i, e) {
  const it = m.items[i];
  if (!it || it === "-" || it.off) return;
  if (it.sub) { trim(open.indexOf(m)); mark(m, i); return side(m, i, true); }
  if (it.html && !it.run) return;
  closeMenu();
  if (it.run) it.run(e);
}
function key(e) {
  const m = open[open.length - 1], k = e.key;
  if (["Control", "Shift", "Alt", "Meta"].includes(k)) return;
  e.preventDefault(); e.stopPropagation();
  const go = (d) => { let i = m.at; for (let n = 0; n < m.items.length; n++) { i = (i + d + m.items.length) % m.items.length; if (usable(m.items[i])) return mark(m, i); } };
  if (k === "Escape") { if (open.length > 1) { open.pop().el.remove(); open[open.length - 1].el.focus(); } else closeMenu(); }
  else if (k === "ArrowDown" || k === "Tab" && !e.shiftKey) { if (m.at < 0) mark(m, m.items.findIndex(usable)); else go(1); }
  else if (k === "ArrowUp" || k === "Tab") { if (m.at < 0) m.at = 0; go(-1); }
  else if (k === "ArrowRight") { if (m.at >= 0 && m.items[m.at].sub) side(m, m.at, true); }
  else if (k === "ArrowLeft") { if (open.length > 1) { open.pop().el.remove(); open[open.length - 1].el.focus(); } }
  else if (k === "Enter" || k === " ") { if (m.at >= 0) pick(m, m.at, e); }
  else if (k.length === 1 && !e.ctrlKey && !e.altKey) {
    const n = m.items.length, names = [...Array(n).keys()].map((j) => (m.at + 1 + j + n) % n);
    const i = names.find((j) => usable(m.items[j]) && m.items[j].label.replace(/<[^>]*>/g, "").trim().toLowerCase().startsWith(k.toLowerCase()));
    if (i != null) mark(m, i);
  }
}
