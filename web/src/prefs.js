// The owner's choices: what opens each kind of file and links, and how the
// terminal behaves. They live in Mark's folder (window.json), not in the page.
import { PALETTES } from "./code.js";
import { esc } from "./editor.js";

export const TERM = {
  cursorStyle: "bar", cursorBlink: true, scrollback: 20000, copyOnSelect: false, rightClick: "menu",
  pasteWarn: true, keys: "program", links: "click", notify: true, bell: true,
  codeColors: "monokai", italics: true, brackets: true, guides: true,
};
export const P = { openers: {}, editor: "mark", browser: "system", custom: [], term: { ...TERM }, apps: [] };
let api = null, changed = () => {};

const take = (p) => { Object.assign(P, p); P.term = { ...TERM, ...(p.term || {}) }; };
let loaded = Promise.resolve();
export function loadPrefs(call, onChange) { api = call; changed = onChange; return loaded = load(); }
async function load() {
  try { const [p, apps] = await Promise.all([api("/api/prefs"), api("/api/apps")]); take(p); P.apps = apps; } catch (e) { /* the defaults */ }
}
let saves = Promise.resolve(), last = 0;
export async function savePrefs(change) {
  await loaded; // a change made while they load goes on top of them, not under
  const { apps, ...was } = P, now = { ...was, ...change }, me = ++last;
  take(now); // at once; back to how it was if Mark refuses it
  const sent = saves.then(() => api("/api/prefs", { method: "POST", body: JSON.stringify(now) })); // one at a time, in order
  saves = sent.catch(() => {});
  try { const r = await sent; if (me === last) take(r); } catch (e) { if (me === last) take(was); throw e; }
  if (change.custom) P.apps = await api("/api/apps").catch(() => P.apps);
  changed();
}

export const extOf = (p) => { const n = p.split(/[\\/]/).pop(), i = n.lastIndexOf("."); return i < 0 ? n.toLowerCase() : n.slice(i + 1).toLowerCase(); };
const set = (s) => new Set(s.split(" "));
export const PREVIEW = set("png jpg jpeg gif webp avif bmp ico svg pdf mp4 m4v webm mov mkv mp3 wav ogg opus flac m4a aac");
const OUTSIDE = set("zip 7z rar gz tgz tar xz bz2 doc docx xls xlsx xlsm ppt pptx odt ods odp psd ai fig sketch heic tif tiff avi wmv ttf otf woff woff2 exe msi dll db sqlite");

export const appName = (id) => id === "mark" ? "Mark's editor" : id === "preview" ? "Preview in Mark" : id === "system" ? "Default app in Windows" : (P.apps.find((a) => a.id === id) || {}).label || "";
// openerFor says what opens a file: your choice for its kind, else what fits it.
export function openerFor(path) {
  const ext = extOf(path), own = P.openers[ext];
  if (own && appName(own)) return own;
  if (PREVIEW.has(ext) && ext !== "svg") return "preview";
  if (OUTSIDE.has(ext)) return "system";
  return appName(P.editor) ? P.editor : "mark";
}
export const isOutside = (path) => OUTSIDE.has(extOf(path));

// ---------- the settings panel ----------
const X = `<svg class="li" viewBox="0 0 24 24" width="15" height="15" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round"><path d="M18 6 6 18M6 6l12 12"/></svg>`;
const GROUPS = [
  ["Images", "png jpg jpeg gif webp bmp"], ["SVG drawings", "svg"], ["PDF", "pdf"], ["Markdown", "md mdx"], ["Web pages", "html htm"],
  ["Video and audio", "mp4 mov webm mkv mp3 wav ogg flac m4a"], ["Documents", "docx xlsx pptx"], ["Archives", "zip 7z rar gz tar"],
];

// settings opens the panel; look holds what the page itself keeps (type size,
// background): {size, setSize, bg, setBg}.
export function settings(look, toast) {
  if (document.querySelector(".mk-set")) return;
  const back = document.createElement("div"), was = document.activeElement;
  back.className = "mk-set";
  const opt = (v, label, cur) => `<option value="${esc(v)}"${v === cur ? " selected" : ""}>${esc(label)}</option>`;
  const row = (name, note, control) => `<label class="ms-r"><span class="ms-n">${name}${note ? `<small>${note}</small>` : ""}</span>${control}</label>`;
  const sel = (k, list, cur) => `<span class="ms-sel"><select data-k="${k}">${list.map(([v, l]) => opt(v, l, cur)).join("")}</select></span>`;
  const sw = (k, on) => `<input type="checkbox" class="ms-sw" role="switch" data-k="${k}"${on ? " checked" : ""}>`;
  const draw = () => {
    const t = P.term, eds = P.apps.filter((a) => a.kind !== "browser").map((a) => [a.id, a.label]);
    const files = (exts) => { const e = exts.split(" ")[0]; return [["", `Automatic (${appName(auto(e))})`], ["mark", "Mark's editor"], ...(PREVIEW.has(e) || e === "md" ? [["preview", "Preview in Mark"]] : []), ["system", "Default app in Windows"], ...eds]; };
    const known = new Set(GROUPS.flatMap(([, e]) => e.split(" "))), extra = Object.keys(P.openers).filter((e) => !known.has(e)).sort();
    const top = back.querySelector(".ms-b") ? back.querySelector(".ms-b").scrollTop : 0;
    // What is half written in the boxes, and where the keyboard is, stay.
    const box = (i) => `[data-f="${i.form.dataset.f}"] [name="${i.name}"]`, on = document.activeElement;
    const typed = [...back.querySelectorAll(".ms-add input")].map((i) => [box(i), i.value]);
    const at = !back.contains(on) ? "" : on.dataset.k ? `[data-k="${on.dataset.k}"]` : on.form && on.name ? box(on) : "";
    back.innerHTML = `<div class="ms-box" role="dialog" aria-modal="true" aria-label="Settings"><div class="ms-h"><b>Settings</b><button type="button" class="tv-ib" data-x aria-label="Close">${X}</button></div><div class="ms-b">
      <h4>Open with</h4>
      ${row("Code and text", "Files with no choice of their own below", sel("editor", [["mark", "Mark's editor"], ["system", "Default app in Windows"], ...eds], P.editor))}
      ${row("Links", "Web addresses in the terminal", sel("browser", [["system", "Default browser"], ...P.apps.filter((a) => a.kind === "browser").map((a) => [a.id, a.label])], P.browser))}
      ${GROUPS.map(([n, e]) => row(n, e.split(" ").map((x) => "." + x).join(" "), sel("ext:" + e, files(e), P.openers[e.split(" ")[0]] || ""))).join("")}
      ${extra.map((e) => row("." + esc(e), "", sel("ext:" + e, files(e), P.openers[e]))).join("")}
      <form class="ms-add" data-f="ext"><input name="ext" placeholder="Another kind, like .log" spellcheck="false" aria-label="File extension"><button class="ms-btn">Add kind</button></form>
      ${P.custom.map((c) => `<div class="ms-r"><span class="ms-n">${esc(c.label)}<small>${esc(c.exe)}</small></span><button type="button" class="ms-btn" data-del="${esc(c.id)}">Remove</button></div>`).join("")}
      <form class="ms-add" data-f="app"><input name="label" placeholder="App name" spellcheck="false" aria-label="App name"><input name="exe" class="w" placeholder="C:\\…\\app.exe" spellcheck="false" aria-label="Path of its program"><button class="ms-btn">Add app</button></form>
      <h4>Keyboard and mouse</h4>
      ${row("While a program runs, Ctrl keys go to", "Ctrl+P, Ctrl+B, Ctrl+I, Ctrl+1…9 and Ctrl+arrows. Mark always keeps Ctrl+G, Ctrl+Tab, Ctrl+` and Ctrl+Shift+…", sel("t:keys", [["program", "The program"], ["mark", "Mark"]], t.keys))}
      ${row("Open links and files with", "", sel("t:links", [["click", "Click"], ["ctrl", "Ctrl+click"]], t.links))}
      ${row("Right click", "", sel("t:rightClick", [["menu", "Opens the menu"], ["paste", "Copies the selection, or pastes"]], t.rightClick))}
      ${row("Copy when you select", "", sw("t:copyOnSelect", t.copyOnSelect))}
      ${row("Ask before pasting several lines", "Only when the program would run each one as it arrives", sw("t:pasteWarn", t.pasteWarn))}
      <h4>Look</h4>
      ${row("Type size in terminals", "", `<input type="number" class="ms-num" data-k="size" min="9" max="26" value="${look.size()}">`)}
      ${row("Type size of code", "", `<input type="number" class="ms-num" data-k="codeSize" min="9" max="26" value="${look.codeSize()}">`)}
      ${row("Colors of code", "", sel("t:codeColors", Object.entries(PALETTES).map(([k, [name]]) => [k, name]), t.codeColors))}
      ${row("Italics in code", "Comments, types, parameters and keys", sw("t:italics", t.italics))}
      ${row("Brackets colored by depth", "", sw("t:brackets", t.brackets))}
      ${row("Indent guides", "", sw("t:guides", t.guides))}
      ${row("Cursor", "", sel("t:cursorStyle", [["bar", "Bar"], ["block", "Block"], ["underline", "Underline"]], t.cursorStyle))}
      ${row("Blinking cursor", "", sw("t:cursorBlink", t.cursorBlink))}
      ${row("Animated background", "", sw("bg", look.bg()))}
      ${row("Lines kept above", "", sel("t:scrollback", [["5000", "5,000"], ["20000", "20,000"], ["50000", "50,000"], ["100000", "100,000"]], String(t.scrollback)))}
      <h4>Notifications</h4>
      ${row("When a long command ends", "After 10 seconds or more, if you are looking at something else", sw("t:notify", t.notify))}
      ${row("When a program calls for you", "The bell, or a message from Claude Code", sw("t:bell", t.bell))}
    </div></div>`;
    for (const [q, v] of typed) back.querySelector(q).value = v;
    if (at && back.querySelector(at)) back.querySelector(at).focus({ preventScroll: true });
    back.querySelector(".ms-b").scrollTop = top;
  };
  const auto = (e) => (PREVIEW.has(e) && e !== "svg" ? "preview" : OUTSIDE.has(e) ? "system" : P.editor);
  const keep = (change) => savePrefs(change).then(draw, (e) => { toast(e.message); draw(); });
  back.addEventListener("change", (e) => {
    const k = e.target.dataset.k, v = e.target.type === "checkbox" ? e.target.checked : e.target.value;
    if (!k) return;
    if (k === "size") return look.setSize(+v || look.size());
    if (k === "codeSize") return look.setCodeSize(+v || look.codeSize());
    if (k === "bg") return look.setBg(v);
    if (k.startsWith("t:")) return keep({ term: { ...P.term, [k.slice(2)]: k === "t:scrollback" ? +v : v } });
    if (k.startsWith("ext:")) { const openers = { ...P.openers }; for (const x of k.slice(4).split(" ")) if (v) openers[x] = v; else delete openers[x]; return keep({ openers }); }
    keep({ [k]: v });
  });
  back.addEventListener("submit", (e) => {
    e.preventDefault();
    const f = e.target;
    if (f.dataset.f === "ext") { const x = f.ext.value.trim().replace(/^\*?\./, "").toLowerCase(); if (/^[\w+-]{1,20}$/.test(x)) keep({ openers: { ...P.openers, [x]: P.openers[x] || "mark" } }), (f.ext.value = ""); return; }
    const label = f.label.value.trim(), exe = f.exe.value.trim().replace(/^"|"$/g, "");
    if (!label || !exe) return toast("An app needs a name and the path of its program.");
    savePrefs({ custom: [...P.custom, { id: "custom:" + Date.now().toString(36), label, exe }] }).then(() => { for (const i of back.querySelectorAll('[data-f="app"] input')) i.value = ""; draw(); }, (err) => toast(err.message)); // a wrong path stays in the box
  });
  const close = () => { back.remove(); document.removeEventListener("keydown", key, true); if (was && was.isConnected) was.focus(); };
  const key = (e) => {
    if (e.key === "Escape") { e.preventDefault(); e.stopPropagation(); return close(); }
    if (e.key === "Tab") { const f = [...back.querySelectorAll("button,input,select")], i = f.indexOf(document.activeElement); if (i < 0 || i === (e.shiftKey ? 0 : f.length - 1)) { e.preventDefault(); f[e.shiftKey ? f.length - 1 : 0].focus(); } }
    if (!back.contains(e.target)) e.preventDefault();
    if (e.ctrlKey || e.altKey) e.stopPropagation(); // no shortcuts of the window under it
  };
  back.addEventListener("mousedown", (e) => { if (e.target === back) close(); });
  back.addEventListener("click", (e) => {
    if (e.target.closest("[data-x]")) return close();
    const d = e.target.closest("[data-del]");
    if (d) keep({ custom: P.custom.filter((c) => c.id !== d.dataset.del), openers: Object.fromEntries(Object.entries(P.openers).filter(([, v]) => v !== d.dataset.del)), editor: P.editor === d.dataset.del ? "mark" : P.editor });
  });
  document.addEventListener("keydown", key, true);
  draw();
  document.body.appendChild(back);
  back.querySelector("select").focus();
}
