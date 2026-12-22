// The file editor, VS Code-like: each open file is a tab of its own in the
// window's tab list; the editor shows the one active with its path on top
// and a status bar; code.js colors it. Ctrl+S saves; a file changed on disk (Claude,
// git, a formatter) reloads, or warns when it has unsaved edits.
import { EditorView, basicSetup } from "codemirror";
import { EditorState, Compartment } from "@codemirror/state";
import { keymap } from "@codemirror/view";
import { indentWithTab } from "@codemirror/commands";
import { gotoLine, openSearchPanel } from "@codemirror/search";
import { indentUnit } from "@codemirror/language";
import { codeLook } from "./code.js";
import { fileLang } from "./langs.js";
import { view as preview, isMarkdown, pageTop, pageLine } from "./viewer.js";
import { PREVIEW } from "./prefs.js";

const theme = EditorView.theme({
  "&": { height: "100%", backgroundColor: "#2d2a2e", color: "var(--c-text, #fcfcfa)", fontSize: "var(--code-size, 16px)" },
  ".cm-scroller": { fontFamily: "var(--term-font)", lineHeight: "1.5" },
  ".cm-content": { caretColor: "#ffd866", padding: "6px 0" },
  ".cm-cursor, .cm-dropCursor": { borderLeftColor: "#ffd866", borderLeftWidth: "2px" },
  "&.cm-focused > .cm-scroller > .cm-selectionLayer .cm-selectionBackground, .cm-selectionBackground, .cm-content ::selection": { backgroundColor: "#5b5a5e !important" },
  ".cm-gutters": { backgroundColor: "#2d2a2e", color: "#7d7a7e", border: "none", paddingLeft: "12px" },
  ".cm-lineNumbers .cm-gutterElement": { padding: "0 14px 0 8px", minWidth: "40px" },
  ".cm-activeLineGutter": { backgroundColor: "transparent", color: "#d8d7d7" },
  ".cm-activeLine": { backgroundColor: "rgba(252,252,250,.045)" },
  ".cm-foldGutter .cm-gutterElement": { color: "#8a878b" },
  ".cm-foldPlaceholder": { backgroundColor: "#403e41", border: "none", color: "#bbb" },
  ".cm-matchingBracket": { backgroundColor: "rgba(252,252,250,.1)", outline: "1px solid #939293" },
  ".cm-selectionMatch": { backgroundColor: "rgba(252,252,250,.12)" },
  ".cm-panels": { backgroundColor: "#221f22", color: "#ccc", borderTop: "1px solid #403e41" },
  ".cm-searchMatch": { backgroundColor: "rgba(255,216,102,.25)" },
  ".cm-searchMatch.cm-searchMatch-selected": { backgroundColor: "#8a6f2a" },
  ".cm-tooltip": { backgroundColor: "#221f22", border: "1px solid #5b595c", color: "#ccc" },
  ".cm-tooltip-autocomplete > ul > li[aria-selected]": { backgroundColor: "#403e41", color: "#ffd866" },
  ".cm-panel input, .cm-panel button": { fontFamily: "var(--term-font)" },
}, { dark: true });

const extOf = (p) => (p.split(/[\\/]/).pop().split(".").pop() || "").toLowerCase();
const base = (p) => p.split(/[\\/]/).pop();
// A page open in two with a magnifier on it, as editors draw "preview to the side".
const PREVIEW_ICON = '<path d="M3 10.5V5.5A1.5 1.5 0 0 1 4.5 4h15A1.5 1.5 0 0 1 21 5.5v13a1.5 1.5 0 0 1-1.5 1.5H12V4"/><circle cx="6.8" cy="15.7" r="3.2"/><path d="m4.5 18-2.3 2.3"/>';
export const hasSide = (p) => isMarkdown(p) || extOf(p) === "svg"; // text with a look of its own
const canPreview = (p) => isMarkdown(p) || PREVIEW.has(extOf(p));

// indentOf reads how a file indents, from the file: {tabs, size}.
function indentOf(text) {
  let tabs = 0, spaces = 0, last = 0;
  const steps = {};
  for (const line of text.split("\n", 2000)) {
    const m = /^([ \t]*)\S/.exec(line);
    if (!m) continue;
    if (m[1][0] === "\t") { tabs++; continue; }
    const n = m[1].length, d = Math.abs(n - last);
    if (n) spaces++;
    if (d > 1 && d <= 8) steps[d] = (steps[d] || 0) + 1;
    last = n;
  }
  if (tabs > spaces) return { tabs: true, size: 4 };
  const best = Object.entries(steps).sort((a, b) => b[1] - a[1])[0];
  return { tabs: false, size: best ? +best[0] : 2 };
}

export class Editor {
  // onChange: the open files or their state changed (dirty, opened, closed).
  constructor(root, api, { onChange, onFocusTerminal, onLink, onMenu, onPreview } = {}) {
    this.root = root;
    this.api = api;
    this.onChange = onChange || (() => {});
    this.files = []; // {kind:"file", id, path, state, mtime, saved, eol, banner}
    this.cur = null;
    this.home = "";
    this.lang = new Compartment();
    this.wrap = new Compartment();
    this.wrapped = !!localStorage.getItem("mark.wrap");
    this.onLink = onLink || (() => {});
    root.innerHTML = `<div class="ed-body"><div class="ed-text"><div class="ed-crumbs"></div><div class="ed-banner" hidden></div><div class="ed-host"></div></div><div class="ed-split" hidden></div><div class="ed-side" hidden><div class="ed-sh"></div><div class="ed-view"></div></div></div><div class="ed-status"></div>`;
    this.hostEl = root.querySelector(".ed-host");
    this.viewEl = root.querySelector(".ed-view");
    this.sideEl = root.querySelector(".ed-side");
    this.sideHead = root.querySelector(".ed-sh");
    this.sideHead.addEventListener("click", (e) => { if (e.target.closest("[data-e=close]")) this.toggleSide(); });
    this.bodyEl = root.querySelector(".ed-body");
    this.splitEl = root.querySelector(".ed-split");
    this.crumbsEl = root.querySelector(".ed-crumbs");
    this.bannerEl = root.querySelector(".ed-banner");
    this.statusEl = root.querySelector(".ed-status");
    this.extensions = [
      basicSetup,
      keymap.of([
        indentWithTab,
        { key: "Ctrl-g", preventDefault: true, run: gotoLine },
        { key: "Ctrl-h", preventDefault: true, run: openSearchPanel },
        { key: "Alt-z", preventDefault: true, run: () => (this.toggleWrap(), true) },
        { key: "Ctrl-Shift-v", preventDefault: true, run: () => { if (!this.cur || !canPreview(this.cur.path)) return false; if (hasSide(this.cur.path)) this.toggleSide(); else onPreview(this.cur); return true; } },
        { key: "Mod-s", preventDefault: true, run: () => (this.save(), true) },
        { key: "Mod-w", preventDefault: true, run: () => (this.close(this.cur), true) },
        { key: "Mod-`", preventDefault: true, run: () => (onFocusTerminal && onFocusTerminal(), true) },
      ]),
      codeLook,
      theme,
      EditorView.updateListener.of((u) => {
        if (u.docChanged) { this.onChange(); this.sideSoon(); }
        if (u.docChanged || u.selectionSet) this.renderStatus();
      }),
    ];
    this.view = new EditorView({ parent: root.querySelector(".ed-host"), state: EditorState.create({ doc: "", extensions: this.extensions }) });
    this.crumbsEl.addEventListener("click", (e) => {
      const b = e.target.closest("[data-e]");
      if (!b || !this.cur) return;
      if (b.dataset.e === "preview") this.toggleSide();
      if (b.dataset.e === "menu") { const r = b.getBoundingClientRect(); onMenu(this.cur, r.right, r.bottom + 4); }
    });
    this.statusEl.addEventListener("click", (e) => {
      const b = e.target.closest("[data-e]");
      if (!b || !this.cur) return;
      if (b.dataset.e === "line") { gotoLine(this.view); }
      if (b.dataset.e === "wrap") this.toggleWrap();
    });
    this.bannerEl.addEventListener("click", (e) => {
      const b = e.target.closest("[data-b]");
      if (!b || !this.cur) return;
      if (b.dataset.b === "reload") this.reload(this.cur);
      if (b.dataset.b === "overwrite") this.save(true);
      if (b.dataset.b === "dismiss") { this.cur.banner = null; this.renderBanner(); }
    });
    this.view.scrollDOM.addEventListener("scroll", () => this.follow("text"));
    this.splitEl.addEventListener("pointerdown", (e) => {
      if (e.button) return;
      e.preventDefault();
      const r = this.bodyEl.getBoundingClientRect(), down = this.bodyEl.classList.contains("stacked");
      this.splitEl.setPointerCapture(e.pointerId);
      this.bodyEl.classList.add("drag"); // the page would take the pointer
      this.splitEl.onpointermove = (m) => this.sideSize(down ? (m.clientY - r.top) / r.height : (m.clientX - r.left) / r.width);
      this.splitEl.onpointerup = this.splitEl.onpointercancel = () => { this.splitEl.onpointermove = null; this.bodyEl.classList.remove("drag"); localStorage.setItem("mark.side", this.sideAt); };
    });
    this.splitEl.addEventListener("dblclick", () => { this.sideSize(0.5); localStorage.setItem("mark.side", 0.5); });
    this.sideSize(+localStorage.getItem("mark.side") || 0.5);
    new ResizeObserver(() => { if (this.bodyEl.clientWidth) this.bodyEl.classList.toggle("stacked", this.bodyEl.clientWidth < 520); }).observe(this.bodyEl);
    this.poll = setInterval(() => this.checkDisk(), 2000);
  }

  dirty(f) { return !!f && !f.preview && !(f === this.cur ? this.view.state : f.state).doc.eq(f.saved); }

  toggleWrap() {
    this.wrapped = !this.wrapped;
    localStorage.setItem("mark.wrap", this.wrapped ? "1" : "");
    if (this.cur && !this.cur.preview) this.view.dispatch({ effects: this.wrap.reconfigure(this.wrapped ? EditorView.lineWrapping : []) });
    this.renderStatus();
  }

  // The preview beside the text: it follows what you type and where you are.
  toggleSide() {
    const f = this.cur;
    if (!f || f.preview || !hasSide(f.path)) return;
    f.side = !f.side;
    this.layout(f);
    if (f.side) this.drawPreview(f); else this.viewEl.replaceChildren();
    this.renderCrumbs();
    this.view.focus();
  }
  sideSize(at) { this.sideAt = Math.max(0.2, Math.min(0.8, at)); this.bodyEl.style.setProperty("--side", this.sideAt * 100 + "%"); }
  layout(f) {
    this.hostEl.hidden = !!f.preview; this.sideEl.hidden = !f.preview && !f.side; this.splitEl.hidden = this.sideHead.hidden = !f.side;
    this.bodyEl.classList.toggle("solo", !!f.preview);
    if (f.side) this.sideHead.innerHTML = `${svg(PREVIEW_ICON, 15)}<span class="ed-sn">Preview ${esc(f.path.split(/[\\/]/).pop())}</span><button type="button" class="tv-ib" data-e="close" title="Close the preview" aria-label="Close the preview">${svg('<path d="M18 6 6 18M6 6l12 12"/>')}</button>`;
    this.bodyEl.classList.toggle("sided", !!f.side);
  }
  sideSoon() {
    clearTimeout(this.sideTimer);
    const f = this.cur;
    if (f && f.side && isMarkdown(f.path)) this.sideTimer = setTimeout(() => { if (this.cur === f && f.side) this.drawPreview(f); }, 150);
  }
  // follow scrolls the other half to the same place. The scroll that causes
  // there is not answered back.
  follow(who) {
    const f = this.cur, el = this.viewEl.querySelector("iframe.vw-md"), now = performance.now();
    if (!f || !f.side || !el || !el.ready || (this.led && this.led !== who && now - this.ledAt < 150)) return;
    this.led = who; this.ledAt = now;
    const s = this.view.scrollDOM, w = el.contentWindow, page = el.contentDocument.documentElement;
    if (who === "text") {
      const b = this.view.lineBlockAtHeight(s.scrollTop), n = this.view.state.doc.lineAt(b.from).number;
      const end = s.scrollTop > 0 && s.scrollTop + s.clientHeight >= s.scrollHeight - 2;
      w.scrollTo(0, end ? page.scrollHeight : s.scrollTop < 8 ? 0 : pageTop(el, n + (s.scrollTop - b.top) / (b.height || 1)));
    } else {
      const doc = this.view.state.doc, at = pageLine(el, w.scrollY), n = Math.max(1, Math.min(doc.lines, Math.floor(at)));
      const b = this.view.lineBlockAt(doc.line(n).from), end = w.scrollY > 0 && w.scrollY + w.innerHeight >= page.scrollHeight - 2;
      s.scrollTop = end ? s.scrollHeight : w.scrollY < 8 ? 0 : b.top + (at - n) * b.height;
    }
  }

  // beside opens a text with its preview next to it.
  async beside(path) { const f = await this.open(path); if (f !== this.cur) f.side = true; else if (!f.side) this.toggleSide(); return f; }

  // preview shows what is not text (a picture, a PDF, a video).
  async preview(path) {
    const r = await this.api("/api/fs/stat?path=" + encodeURIComponent(path));
    if (!r.exists) throw new Error("no such file");
    let f = this.files.find((x) => x.preview && x.path.toLowerCase() === path.toLowerCase());
    if (!f) { f = { kind: "file", preview: true, id: "v:" + path, path, mtime: r.mtime, size: r.size, banner: null }; this.files.push(f); this.onChange(); }
    return f;
  }
  drawPreview(f) {
    f.info = [];
    preview(this.viewEl, f, {
      side: !!f.side,
      live: () => this.cur === f && (f.preview || f.side),
      drawn: () => { this.led = ""; if (f.side) this.follow("text"); },
      scroll: () => { if (f.side) this.follow("page"); },
      status: (...info) => { f.info = info.filter(Boolean); if (f === this.cur) this.renderStatus(); },
      link: (href) => this.onLink(href, f),
      read: async () => {
        const open = this.files.find((x) => !x.preview && x.path.toLowerCase() === f.path.toLowerCase());
        return open ? (open === this.cur ? this.view.state : open.state).sliceDoc() : (await this.api("/api/fs/read?path=" + encodeURIComponent(f.path))).content;
      },
    }).catch((e) => { this.viewEl.innerHTML = `<div class="vw-no">${esc(e.message)}</div>`; });
  }
  hasDirty() { return this.files.some((f) => this.dirty(f)); }

  // open loads a file (or finds it open) and returns it; show it with show().
  async open(path) {
    const have = () => this.files.find((x) => !x.preview && x.path.toLowerCase() === path.toLowerCase());
    if (have()) return have();
    const r = await this.api("/api/fs/read?path=" + encodeURIComponent(path));
    // Keep the file's own line endings: a CRLF file saves as CRLF.
    path = r.path;
    if (have()) return have(); // opened twice at once
    const crlf = r.content.includes("\r\n"), ind = indentOf(r.content);
    const state = EditorState.create({ doc: r.content, extensions: [...this.extensions, ...(crlf ? [EditorState.lineSeparator.of("\r\n")] : []), this.lang.of(fileLang(r.path).extension()),
      this.wrap.of(this.wrapped ? EditorView.lineWrapping : []), indentUnit.of(ind.tabs ? "\t" : " ".repeat(ind.size)), EditorState.tabSize.of(ind.size)] });
    const f = { kind: "file", id: "f:" + r.path, path: r.path, mtime: r.mtime, saved: state.doc, banner: null, eol: crlf ? "CRLF" : "LF", ind, state };
    this.files.push(f);
    this.onChange();
    return f;
  }

  show(f, line = 0, col = 0) {
    if (this.cur && this.cur !== f && !this.cur.preview) this.cur.top = this.view.scrollDOM.scrollTop;
    if (this.cur && !this.cur.preview) this.cur.state = this.view.state;
    const same = this.cur === f;
    this.cur = f;
    this.layout(f);
    if (f.preview) {
      this.drawPreview(f);
      this.renderCrumbs(); this.renderBanner(); this.renderStatus();
      return;
    }
    if (!same || !f.side) this.viewEl.replaceChildren(); // a video stops
    if (!same) {
      this.view.setState(f.state);
      if (f.side) this.drawPreview(f);
      this.view.dispatch({ effects: this.wrap.reconfigure(this.wrapped ? EditorView.lineWrapping : []) });
      const top = f.top || 0;
      if (!line) requestAnimationFrame(() => { if (this.cur === f) this.view.scrollDOM.scrollTop = top; });
    }
    if (line > 0) {
      const doc = this.view.state.doc, ln = doc.line(Math.min(line, doc.lines));
      const pos = Math.min(ln.from + Math.max(col - 1, 0), ln.to);
      this.view.dispatch({ selection: { anchor: pos }, effects: EditorView.scrollIntoView(pos, { y: "center" }) });
    }
    this.renderCrumbs(); this.renderBanner(); this.renderStatus();
    requestAnimationFrame(() => { if (this.cur === f && !document.querySelector(".mk-ask,.tv-menu")) this.view.focus(); });
  }

  // close forgets a file; false when the owner kept it to save first.
  close(f, force = false) { // force: the file is gone (deleted), its changes with it
    if (!f) return false;
    if (!force && this.dirty(f)) {
      ask({ title: `Close ${base(f.path)}?`, text: "It has unsaved changes. Closing it loses them.", ok: "Close without saving", danger: true })
        .then((yes) => { if (yes && this.files.includes(f)) this.close(f, true); });
      return false;
    }
    if (f === this.cur) { this.cur = null; this.viewEl.replaceChildren(); this.view.setState(EditorState.create({ doc: "", extensions: this.extensions })); }
    this.files.splice(this.files.indexOf(f), 1);
    this.onChange(f);
    return true;
  }

  async save(force = false) {
    const f = this.cur;
    if (!f || f.preview || f.saving) return;
    f.saving = true;
    const doc = this.view.state.doc, content = this.view.state.sliceDoc(); // with the file's own line endings (doc.toString() joins with \n)
    try {
      const r = await this.api("/api/fs/write", { method: "POST", body: JSON.stringify({ path: f.path, content, mtime: f.mtime, force }) });
      f.mtime = r.mtime; f.saved = doc; f.banner = null;
      this.onChange(); this.renderBanner(); this.renderStatus();
      if (f.side && f === this.cur) this.drawPreview(f);
    } catch (e) {
      f.banner = /changed on disk/.test(e.message)
        ? { kind: "conflict", text: "This file changed on disk since you opened it." }
        : { kind: "error", text: "Could not save: " + e.message };
      this.renderBanner();
    } finally { f.saving = false; }
  }

  async reload(f) {
    const r = await this.api("/api/fs/read?path=" + encodeURIComponent(f.path));
    f.mtime = r.mtime; f.banner = null;
    const st = f === this.cur ? this.view.state : f.state, text = st.toText(r.content);
    // Only what differs changes, so the cursor, the folds and the scroll stay.
    const a = st.sliceDoc(), b = st.lineBreak === "\n" ? text.toString() : r.content.replace(/\r?\n/g, st.lineBreak);
    let from = 0, end = 0;
    if (st.lineBreak === "\n") {
      while (from < a.length && from < b.length && a[from] === b[from]) from++;
      while (end < a.length - from && end < b.length - from && a[a.length - 1 - end] === b[b.length - 1 - end]) end++;
    }
    const head = Math.min(st.selection.main.head, text.length);
    const change = st.lineBreak === "\n" ? { changes: { from, to: a.length - end, insert: b.slice(from, b.length - end) } } : { changes: { from: 0, to: st.doc.length, insert: text }, selection: { anchor: head } };
    if (f === this.cur) {
      const top = this.view.scrollDOM.scrollTop;
      this.view.dispatch(change);
      this.view.scrollDOM.scrollTop = top;
      f.saved = this.view.state.doc;
    } else { f.state = st.update(change).state; f.saved = f.state.doc; }
    this.onChange(); this.renderBanner(); this.renderStatus();
  }

  async checkDisk() {
    if (document.hidden || !this.files.length) return;
    for (const f of [...this.files]) {
      let r;
      try { r = await this.api("/api/fs/stat?path=" + encodeURIComponent(f.path)); } catch (e) { continue; }
      if (!r.exists) { if (!f.banner) { f.banner = { kind: "gone", text: "This file no longer exists on disk." }; this.renderBanner(); } continue; }
      if (f.banner && f.banner.kind === "gone") { f.banner = null; this.renderBanner(); }
      if (r.mtime === f.mtime || f.saving) continue;
      if (f.preview) { f.mtime = r.mtime; f.size = r.size; if (f === this.cur) this.drawPreview(f); continue; }
      if (this.dirty(f)) {
        if (!f.banner || f.banner.kind !== "conflict") { f.banner = { kind: "conflict", text: "This file changed on disk and you have unsaved changes." }; this.renderBanner(); }
      } else {
        try { await this.reload(f); } catch (e) {}
      }
    }
  }

  renderCrumbs() {
    const f = this.cur;
    if (!f) { this.crumbsEl.innerHTML = ""; return; }
    let p = f.path;
    if (this.home && p.toLowerCase().startsWith(this.home.toLowerCase())) p = "~" + p.slice(this.home.length);
    const parts = p.split(/[\\/]/).filter(Boolean);
    this.crumbsEl.innerHTML = `<span class="ed-path">` + parts.map((s, i) => i === parts.length - 1
      ? `${fileIcon(s)}<span class="ed-cur">${esc(s)}</span>${f.preview ? `<span class="ed-tag">preview</span>` : ""}`
      : `<span>${esc(s)}</span><span class="ed-sep">${svg('<path d="m9 18 6-6-6-6"/>', 11)}</span>`).join("") + `</span>` +
      (hasSide(f.path) && !f.preview && !f.side ? `<button type="button" class="tv-ib ed-pv" data-e="preview" title="Open the preview to the side (Ctrl+Shift+V)" aria-label="Open the preview to the side">${svg(PREVIEW_ICON, 17)}</button>` : "") +
      `<button type="button" class="tv-ib" data-e="menu" title="Open with, copy path and more">${svg('<circle cx="12" cy="5" r="1"/><circle cx="12" cy="12" r="1"/><circle cx="12" cy="19" r="1"/>')}</button>`;
  }

  renderBanner() {
    const b = this.cur && this.cur.banner;
    this.bannerEl.hidden = !b;
    if (!b) return;
    const btns = b.kind === "conflict"
      ? `<button data-b="reload">Reload from disk</button><button data-b="overwrite">Keep mine</button>`
      : `<button data-b="dismiss">Got it</button>`;
    this.bannerEl.innerHTML = `<span>${esc(b.text)}</span>${btns}`;
  }

  renderStatus() {
    const f = this.cur;
    if (!f) { this.statusEl.innerHTML = ""; return; }
    if (f.preview) { this.statusEl.innerHTML = `<span class="sp"></span>${(f.info || []).map((x) => `<span>${esc(x)}</span>`).join("")}`; return; }
    const st = this.view.state, head = st.selection.main.head, line = st.doc.lineAt(head);
    const sel = st.selection.main.to - st.selection.main.from;
    this.statusEl.innerHTML = `<span>${this.dirty(f) ? "Unsaved, Ctrl+S to save" : "Saved"}</span><span class="sp"></span>
      <button type="button" data-e="line" title="Go to a line (Ctrl+G)">Ln ${line.number}, Col ${head - line.from + 1}${sel ? ` (${sel} selected)` : ""}</button><button type="button" data-e="wrap" title="Wrap long lines (Alt+Z)">Wrap ${this.wrapped ? "on" : "off"}</button><span>${f.ind.tabs ? "Tabs" : "Spaces"}: ${f.ind.size}</span><span>UTF-8</span><span>${f.eol}</span><span>${fileLang(f.path).name}</span>`;
  }

  focus() { this.view.focus(); }
}

// ask is Mark's own confirmation, in place of the browser's confirm(): a small
// card over the window. Enter takes the main button, Esc or a click outside
// cancels. It resolves to true or false, or "other" for a third button.
export function ask({ title, text = "", ok = "OK", cancel = "Cancel", other = "", danger = false }) {
  return new Promise((resolve) => {
    const back = document.createElement("div");
    back.className = "mk-ask";
    back.innerHTML = `<div class="mk-ask-box" role="alertdialog" aria-modal="true" aria-labelledby="mk-ask-t">
      <div class="mk-ask-t" id="mk-ask-t">${esc(title)}</div>${text ? `<div class="mk-ask-x">${esc(text)}</div>` : ""}
      <div class="mk-ask-b"><button type="button" data-a="0">${esc(cancel)}</button>${other ? `<button type="button" data-a="2">${esc(other)}</button>` : ""}<button type="button" data-a="1" class="${danger ? "danger" : "main"}">${esc(ok)}</button></div></div>`;
    const was = document.activeElement;
    const done = (v) => {
      document.removeEventListener("keydown", key, true);
      back.remove();
      if (was && was.isConnected) was.focus();
      resolve(v);
    };
    const key = (e) => {
      if (e.key === "Escape") { e.preventDefault(); e.stopPropagation(); done(false); }
      else if (e.key === "Enter") { e.preventDefault(); e.stopPropagation(); const a = document.activeElement && document.activeElement.dataset.a; done(a === "0" ? false : a === "2" ? "other" : true); }
      else if (e.key === "Tab") { e.preventDefault(); const b = [...back.querySelectorAll("button")]; b[(b.indexOf(document.activeElement) + 1) % b.length].focus(); }
      else e.stopPropagation(); // the terminal and the editor under it get nothing
    };
    back.addEventListener("mousedown", (e) => { if (e.target === back) done(false); });
    back.addEventListener("click", (e) => { const b = e.target.closest("[data-a]"); if (b) done(b.dataset.a === "2" ? "other" : b.dataset.a === "1"); });
    document.addEventListener("keydown", key, true);
    document.body.appendChild(back);
    back.querySelector('[data-a="1"]').focus();
  });
}

export function esc(s) {
  return String(s).replace(/[&<>"']/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" })[c]);
}

const svg = (d, size = 15) => `<svg class="li" viewBox="0 0 24 24" width="${size}" height="${size}" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round">${d}</svg>`;

// Line icons, all in the same grey as Warp's explorer; the shape says the kind
// (Lucide's, ISC).
const ICONS = {
  file: '<path d="M15 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V7Z"/><path d="M14 2v4a2 2 0 0 0 2 2h4"/>',
  code: '<path d="m16 18 6-6-6-6M8 6l-6 6 6 6"/>',
  braces: '<path d="M8 3H7a2 2 0 0 0-2 2v5a2 2 0 0 1-2 2 2 2 0 0 1 2 2v5a2 2 0 0 0 2 2h1M16 21h1a2 2 0 0 0 2-2v-5a2 2 0 0 1 2-2 2 2 0 0 1-2-2V5a2 2 0 0 0-2-2h-1"/>',
  text: '<path d="M15 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V7Z"/><path d="M14 2v4a2 2 0 0 0 2 2h4M8 13h8M8 17h5"/>',
  image: '<rect x="3" y="3" width="18" height="18" rx="2"/><circle cx="9" cy="9" r="2"/><path d="m21 15-3.1-3.1a2 2 0 0 0-2.8 0L6 21"/>',
  media: '<rect x="3" y="3" width="18" height="18" rx="2"/><path d="m10 8 6 4-6 4z"/>',
  style: '<path d="M4 9h16M4 15h16M10 3 8 21M16 3l-2 18"/>',
  shell: '<path d="m4 17 6-5-6-5M12 19h8"/>',
  data: '<ellipse cx="12" cy="5" rx="8" ry="3"/><path d="M4 5v14c0 1.7 3.6 3 8 3s8-1.3 8-3V5M4 12c0 1.7 3.6 3 8 3s8-1.3 8-3"/>',
  zip: '<rect x="3" y="4" width="18" height="5" rx="1"/><path d="M5 9v10a2 2 0 0 0 2 2h10a2 2 0 0 0 2-2V9M10 13h4"/>',
  gear: '<path d="M4 7h10M18 7h2M4 17h4M12 17h8"/><circle cx="16" cy="7" r="2"/><circle cx="10" cy="17" r="2"/>',
  lock: '<rect x="4" y="11" width="16" height="10" rx="2"/><path d="M8 11V7a4 4 0 0 1 8 0v4"/>',
};
const KIND = {};
for (const [k, list] of Object.entries({
  code: "js mjs cjs jsx ts mts tsx go py rs java kt swift c h cc cpp hpp cs rb php lua dart html htm xml vue svelte astro", braces: "json jsonc json5", text: "md mdx txt rst log pdf docx",
  image: "png jpg jpeg gif webp avif bmp ico svg", media: "mp4 m4v mov webm mkv mp3 wav ogg opus flac m4a", style: "css scss less sass", shell: "sh bash zsh ps1 psm1 bat cmd fish",
  data: "sql db sqlite csv tsv xlsx", zip: "zip 7z rar gz tar tgz", gear: "yaml yml toml ini conf cfg env editorconfig gitignore gitattributes dockerignore npmrc dockerfile makefile", lock: "lock sum pem key crt",
})) for (const e of list.split(" ")) KIND[e] = k;

export function fileIcon(name = "") {
  return `<span class="fi">${svg(ICONS[KIND[extOf(name)]] || ICONS.file).replace("li", "li k-" + (KIND[extOf(name)] || "file"))}</span>`;
}
