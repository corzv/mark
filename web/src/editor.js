// The editor panel beside the terminals: CodeMirror with one tab per file,
// Ctrl+S to save, and a warning when the file changes on disk (Claude, git, a
// formatter) while it is open.
import { EditorView, basicSetup } from "codemirror";
import { EditorState, Compartment } from "@codemirror/state";
import { keymap } from "@codemirror/view";
import { indentWithTab } from "@codemirror/commands";
import { syntaxHighlighting } from "@codemirror/language";
import { oneDarkHighlightStyle } from "@codemirror/theme-one-dark";
import { javascript } from "@codemirror/lang-javascript";
import { go } from "@codemirror/lang-go";
import { python } from "@codemirror/lang-python";
import { rust } from "@codemirror/lang-rust";
import { json } from "@codemirror/lang-json";
import { markdown } from "@codemirror/lang-markdown";
import { html } from "@codemirror/lang-html";
import { css } from "@codemirror/lang-css";
import { yaml } from "@codemirror/lang-yaml";
import { sql } from "@codemirror/lang-sql";

const theme = EditorView.theme({
  "&": { height: "100%", backgroundColor: "#0b0a09", color: "#e6e0d4", fontSize: "13px" },
  ".cm-scroller": { fontFamily: "var(--term-font)", lineHeight: "1.55" },
  ".cm-content": { caretColor: "#e8b86a" },
  ".cm-cursor, .cm-dropCursor": { borderLeftColor: "#e8b86a", borderLeftWidth: "2px" },
  "&.cm-focused > .cm-scroller > .cm-selectionLayer .cm-selectionBackground, .cm-selectionBackground, .cm-content ::selection": { backgroundColor: "rgba(232,184,106,.22) !important" },
  ".cm-gutters": { backgroundColor: "#0b0a09", color: "#5d5951", border: "none", borderRight: "1px solid #1a1816" },
  ".cm-activeLineGutter": { backgroundColor: "#12110f", color: "#a6a197" },
  ".cm-activeLine": { backgroundColor: "#100f0d" },
  ".cm-foldPlaceholder": { backgroundColor: "#1f1d1a", border: "none", color: "#a6a197" },
  ".cm-panels": { backgroundColor: "#0d0c0a", color: "#eeebe5", borderTop: "1px solid #1f1d1a" },
  ".cm-searchMatch": { backgroundColor: "rgba(143,181,255,.18)", outline: "1px solid rgba(143,181,255,.35)" },
  ".cm-searchMatch.cm-searchMatch-selected": { backgroundColor: "rgba(232,184,106,.30)" },
  ".cm-tooltip": { backgroundColor: "#121110", border: "1px solid #2c2925", color: "#eeebe5" },
  ".cm-tooltip-autocomplete > ul > li[aria-selected]": { backgroundColor: "#2a2520", color: "#eeebe5" },
  ".cm-panel input, .cm-panel button": { fontFamily: "var(--term-font)" },
}, { dark: true });

function language(path) {
  const ext = (path.split(/[\\/]/).pop().split(".").pop() || "").toLowerCase();
  switch (ext) {
    case "js": case "mjs": case "cjs": return javascript();
    case "jsx": return javascript({ jsx: true });
    case "ts": case "mts": case "cts": return javascript({ typescript: true });
    case "tsx": return javascript({ jsx: true, typescript: true });
    case "go": return go();
    case "py": return python();
    case "rs": return rust();
    case "json": case "jsonc": return json();
    case "md": case "markdown": case "mdx": return markdown();
    case "html": case "htm": case "svelte": case "vue": return html();
    case "css": case "scss": case "less": return css();
    case "yaml": case "yml": return yaml();
    case "sql": return sql();
  }
  return [];
}

const base = (p) => p.split(/[\\/]/).pop();

export class Editor {
  constructor(root, api, { onEmpty, onFocusTerminal } = {}) {
    this.root = root;
    this.api = api;
    this.onEmpty = onEmpty;
    this.files = []; // {path, state, mtime, saved (doc text), banner}
    this.cur = null;
    this.lang = new Compartment();
    root.innerHTML = `<div class="ed-tabs" role="tablist"></div><div class="ed-banner" hidden></div><div class="ed-host"></div>`;
    this.tabsEl = root.querySelector(".ed-tabs");
    this.bannerEl = root.querySelector(".ed-banner");
    this.extensions = [
      basicSetup,
      keymap.of([
        indentWithTab,
        { key: "Mod-s", preventDefault: true, run: () => (this.save(), true) },
        { key: "Mod-w", preventDefault: true, run: () => (this.close(this.cur), true) },
        { key: "Mod-`", preventDefault: true, run: () => (onFocusTerminal && onFocusTerminal(), true) },
      ]),
      syntaxHighlighting(oneDarkHighlightStyle),
      theme,
      EditorView.updateListener.of((u) => { if (u.docChanged) this.renderTabs(); }),
    ];
    this.view = new EditorView({ parent: root.querySelector(".ed-host"), state: EditorState.create({ doc: "", extensions: this.extensions }) });
    this.tabsEl.addEventListener("mousedown", (e) => {
      const t = e.target.closest("[data-path]");
      if (!t) return;
      const f = this.files.find((x) => x.path === t.dataset.path);
      if (!f) return;
      if (e.button === 1 || e.target.closest(".x")) { e.preventDefault(); this.close(f); return; }
      this.activate(f);
    });
    this.bannerEl.addEventListener("click", (e) => {
      const b = e.target.closest("[data-b]");
      if (!b || !this.cur) return;
      if (b.dataset.b === "reload") this.reload(this.cur);
      if (b.dataset.b === "overwrite") this.save(true);
      if (b.dataset.b === "dismiss") { this.cur.banner = null; this.renderBanner(); }
    });
    this.poll = setInterval(() => this.checkDisk(), 2000);
  }

  get open() { return this.files.length > 0; }
  dirty(f) { return f && (f === this.cur ? this.view.state : f.state).doc.toString() !== f.saved; }
  hasDirty() { return this.files.some((f) => this.dirty(f)); }

  async openFile(path, line = 0, col = 0) {
    let f = this.files.find((x) => x.path.toLowerCase() === path.toLowerCase());
    if (!f) {
      const r = await this.api("/api/fs/read?path=" + encodeURIComponent(path));
      // Keep the file's own line endings: a CRLF file saves as CRLF.
      const eol = r.content.includes("\r\n") ? [EditorState.lineSeparator.of("\r\n")] : [];
      f = { path: r.path, mtime: r.mtime, saved: r.content, banner: null,
        state: EditorState.create({ doc: r.content, extensions: [...this.extensions, ...eol, this.lang.of(language(r.path))] }) };
      this.files.push(f);
    }
    this.activate(f);
    if (line > 0) {
      const doc = this.view.state.doc, ln = doc.line(Math.min(line, doc.lines));
      const pos = Math.min(ln.from + Math.max(col - 1, 0), ln.to);
      this.view.dispatch({ selection: { anchor: pos }, effects: EditorView.scrollIntoView(pos, { y: "center" }) });
    }
    this.view.focus();
  }

  activate(f) {
    if (this.cur && this.cur !== f) this.cur.state = this.view.state;
    this.cur = f;
    this.view.setState(f.state);
    this.renderTabs();
    this.renderBanner();
  }

  close(f) {
    if (!f) return;
    if (this.dirty(f) && !confirm(`${base(f.path)} tiene cambios sin guardar. ¿Cerrarlo y perderlos?`)) return;
    const i = this.files.indexOf(f);
    this.files.splice(i, 1);
    if (this.cur === f) {
      this.cur = null;
      const next = this.files[Math.min(i, this.files.length - 1)];
      if (next) this.activate(next);
      else { this.view.setState(EditorState.create({ doc: "", extensions: this.extensions })); this.renderTabs(); this.renderBanner(); this.onEmpty && this.onEmpty(); }
    } else this.renderTabs();
  }

  async save(force = false) {
    const f = this.cur;
    if (!f) return;
    const content = this.view.state.doc.toString();
    try {
      const r = await this.api("/api/fs/write", { method: "POST", body: JSON.stringify({ path: f.path, content, mtime: f.mtime, force }) });
      f.mtime = r.mtime; f.saved = content; f.banner = null;
      this.renderTabs(); this.renderBanner();
    } catch (e) {
      f.banner = /changed on disk/.test(e.message)
        ? { kind: "conflict", text: "Este archivo cambió en disco desde que lo abriste." }
        : { kind: "error", text: "No se pudo guardar: " + e.message };
      this.renderBanner();
    }
  }

  async reload(f) {
    const r = await this.api("/api/fs/read?path=" + encodeURIComponent(f.path));
    f.mtime = r.mtime; f.saved = r.content; f.banner = null;
    if (f === this.cur) {
      const sel = this.view.state.selection.main.head, top = this.view.scrollDOM.scrollTop;
      this.view.dispatch({ changes: { from: 0, to: this.view.state.doc.length, insert: r.content },
        selection: { anchor: Math.min(sel, r.content.length) } });
      this.view.scrollDOM.scrollTop = top;
    } else {
      f.state = f.state.update({ changes: { from: 0, to: f.state.doc.length, insert: r.content } }).state;
    }
    this.renderTabs(); this.renderBanner();
  }

  // checkDisk reloads open files that changed on disk; one with unsaved edits
  // gets a banner instead.
  async checkDisk() {
    if (document.hidden || !this.files.length) return;
    for (const f of [...this.files]) {
      let r;
      try { r = await this.api("/api/fs/stat?path=" + encodeURIComponent(f.path)); } catch (e) { continue; }
      if (!r.exists) { if (!f.banner) { f.banner = { kind: "gone", text: "Este archivo ya no existe en disco." }; this.renderBanner(); } continue; }
      if (r.mtime === f.mtime) continue;
      if (this.dirty(f)) {
        if (!f.banner || f.banner.kind !== "conflict") { f.banner = { kind: "conflict", text: "Este archivo cambió en disco y tienes cambios sin guardar." }; this.renderBanner(); }
      } else {
        try { await this.reload(f); } catch (e) {}
      }
    }
  }

  renderTabs() {
    this.tabsEl.innerHTML = this.files.map((f) => {
      const on = f === this.cur, d = this.dirty(f);
      return `<div class="ed-tab${on ? " on" : ""}" data-path="${esc(f.path)}" title="${esc(f.path)}" role="tab" aria-selected="${on}"><span>${esc(base(f.path))}</span><span class="x${d ? " dirty" : ""}" aria-label="Cerrar">${d ? "●" : "×"}</span></div>`;
    }).join("");
  }

  renderBanner() {
    const b = this.cur && this.cur.banner;
    this.bannerEl.hidden = !b;
    if (!b) return;
    const btns = b.kind === "conflict"
      ? `<button data-b="reload">Recargar del disco</button><button data-b="overwrite">Guardar el mío</button>`
      : `<button data-b="dismiss">Entendido</button>`;
    this.bannerEl.innerHTML = `<span>${esc(b.text)}</span>${btns}`;
  }

  focus() { this.view.focus(); }
}

export function esc(s) {
  return String(s).replace(/[&<>"']/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" })[c]);
}
