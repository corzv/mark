// The file editor, VS Code-like: each open file is a tab of its own in the
// window's tab list; the editor shows the one active with its path on top, VS
// Code's colors, and a status bar. Ctrl+S saves; a file changed on disk (Claude,
// git, a formatter) reloads, or warns when it has unsaved edits.
import { EditorView, basicSetup } from "codemirror";
import { EditorState, Compartment } from "@codemirror/state";
import { keymap } from "@codemirror/view";
import { indentWithTab } from "@codemirror/commands";
import { syntaxHighlighting, HighlightStyle } from "@codemirror/language";
import { tags as t } from "@lezer/highlight";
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

// VS Code's Dark Modern.
const vscode = HighlightStyle.define([
  { tag: [t.keyword, t.modifier, t.operatorKeyword, t.controlKeyword], color: "#c586c0" },
  { tag: [t.definitionKeyword, t.bool, t.null, t.self, t.atom], color: "#569cd6" },
  { tag: [t.string, t.special(t.string), t.regexp], color: "#ce9178" },
  { tag: [t.number, t.unit], color: "#b5cea8" },
  { tag: [t.comment, t.lineComment, t.blockComment, t.docComment], color: "#6a9955" },
  { tag: [t.function(t.variableName), t.function(t.propertyName), t.macroName], color: "#dcdcaa" },
  { tag: [t.typeName, t.className, t.namespace, t.standard(t.typeName)], color: "#4ec9b0" },
  { tag: [t.variableName, t.propertyName, t.attributeName, t.labelName], color: "#9cdcfe" },
  { tag: [t.definition(t.variableName), t.definition(t.propertyName)], color: "#9cdcfe" },
  { tag: [t.constant(t.variableName), t.standard(t.variableName)], color: "#4fc1ff" },
  { tag: [t.tagName], color: "#569cd6" },
  { tag: [t.angleBracket, t.bracket, t.punctuation, t.separator], color: "#d4d4d4" },
  { tag: [t.operator], color: "#d4d4d4" },
  { tag: [t.heading], color: "#569cd6", fontWeight: "bold" },
  { tag: [t.link, t.url], color: "#4fc1ff", textDecoration: "underline" },
  { tag: [t.emphasis], fontStyle: "italic" },
  { tag: [t.strong], fontWeight: "bold" },
  { tag: [t.meta, t.processingInstruction], color: "#c586c0" },
  { tag: [t.invalid], color: "#f44747" },
]);

const theme = EditorView.theme({
  "&": { height: "100%", backgroundColor: "#1f1f1f", color: "#cccccc", fontSize: "14px" },
  ".cm-scroller": { fontFamily: "var(--term-font)", lineHeight: "1.5" },
  ".cm-content": { caretColor: "#aeafad", padding: "6px 0" },
  ".cm-cursor, .cm-dropCursor": { borderLeftColor: "#aeafad", borderLeftWidth: "2px" },
  "&.cm-focused > .cm-scroller > .cm-selectionLayer .cm-selectionBackground, .cm-selectionBackground, .cm-content ::selection": { backgroundColor: "#264f78 !important" },
  ".cm-gutters": { backgroundColor: "#1f1f1f", color: "#6e7681", border: "none", paddingLeft: "12px" },
  ".cm-lineNumbers .cm-gutterElement": { padding: "0 14px 0 8px", minWidth: "40px" },
  ".cm-activeLineGutter": { backgroundColor: "transparent", color: "#cccccc" },
  ".cm-activeLine": { backgroundColor: "transparent", outline: "1px solid #282828" },
  ".cm-foldGutter .cm-gutterElement": { color: "#8b8b8b" },
  ".cm-foldPlaceholder": { backgroundColor: "#2b2b2b", border: "none", color: "#bbb" },
  ".cm-matchingBracket": { backgroundColor: "rgba(0,100,0,.25)", outline: "1px solid #888" },
  ".cm-selectionMatch": { backgroundColor: "rgba(173,214,255,.15)" },
  ".cm-panels": { backgroundColor: "#252526", color: "#ccc", borderTop: "1px solid #333" },
  ".cm-searchMatch": { backgroundColor: "rgba(234,92,0,.33)" },
  ".cm-searchMatch.cm-searchMatch-selected": { backgroundColor: "#623315" },
  ".cm-tooltip": { backgroundColor: "#252526", border: "1px solid #454545", color: "#ccc" },
  ".cm-tooltip-autocomplete > ul > li[aria-selected]": { backgroundColor: "#04395e", color: "#fff" },
  ".cm-panel input, .cm-panel button": { fontFamily: "var(--term-font)" },
}, { dark: true });

const LANGS = {
  js: ["JavaScript", () => javascript()], mjs: ["JavaScript", () => javascript()], cjs: ["JavaScript", () => javascript()],
  jsx: ["JavaScript JSX", () => javascript({ jsx: true })], ts: ["TypeScript", () => javascript({ typescript: true })],
  mts: ["TypeScript", () => javascript({ typescript: true })], tsx: ["TypeScript JSX", () => javascript({ jsx: true, typescript: true })],
  go: ["Go", go], py: ["Python", python], rs: ["Rust", rust], json: ["JSON", json], jsonc: ["JSON", json],
  md: ["Markdown", markdown], mdx: ["Markdown", markdown], html: ["HTML", html], htm: ["HTML", html], svelte: ["Svelte", html], vue: ["Vue", html],
  css: ["CSS", css], scss: ["SCSS", css], less: ["Less", css], yaml: ["YAML", yaml], yml: ["YAML", yaml], sql: ["SQL", sql],
};
const extOf = (p) => (p.split(/[\\/]/).pop().split(".").pop() || "").toLowerCase();
const langOf = (p) => LANGS[extOf(p)] || ["Texto sin formato", () => []];
const base = (p) => p.split(/[\\/]/).pop();

export class Editor {
  // onChange: the open files or their state changed (dirty, opened, closed).
  constructor(root, api, { onChange, onFocusTerminal } = {}) {
    this.root = root;
    this.api = api;
    this.onChange = onChange || (() => {});
    this.files = []; // {kind:"file", id, path, state, mtime, saved, eol, banner}
    this.cur = null;
    this.home = "";
    this.lang = new Compartment();
    root.innerHTML = `<div class="ed-crumbs"></div><div class="ed-banner" hidden></div><div class="ed-host"></div><div class="ed-status"></div>`;
    this.crumbsEl = root.querySelector(".ed-crumbs");
    this.bannerEl = root.querySelector(".ed-banner");
    this.statusEl = root.querySelector(".ed-status");
    this.extensions = [
      basicSetup,
      keymap.of([
        indentWithTab,
        { key: "Mod-s", preventDefault: true, run: () => (this.save(), true) },
        { key: "Mod-w", preventDefault: true, run: () => (this.close(this.cur), true) },
        { key: "Mod-`", preventDefault: true, run: () => (onFocusTerminal && onFocusTerminal(), true) },
      ]),
      syntaxHighlighting(vscode),
      theme,
      EditorView.updateListener.of((u) => {
        if (u.docChanged) this.onChange();
        if (u.docChanged || u.selectionSet) this.renderStatus();
      }),
    ];
    this.view = new EditorView({ parent: root.querySelector(".ed-host"), state: EditorState.create({ doc: "", extensions: this.extensions }) });
    this.bannerEl.addEventListener("click", (e) => {
      const b = e.target.closest("[data-b]");
      if (!b || !this.cur) return;
      if (b.dataset.b === "reload") this.reload(this.cur);
      if (b.dataset.b === "overwrite") this.save(true);
      if (b.dataset.b === "dismiss") { this.cur.banner = null; this.renderBanner(); }
    });
    this.poll = setInterval(() => this.checkDisk(), 2000);
  }

  dirty(f) { return !!f && (f === this.cur ? this.view.state : f.state).sliceDoc() !== f.saved; }
  hasDirty() { return this.files.some((f) => this.dirty(f)); }

  // open loads a file (or finds it open) and returns it; show it with show().
  async open(path) {
    let f = this.files.find((x) => x.path.toLowerCase() === path.toLowerCase());
    if (f) return f;
    const r = await this.api("/api/fs/read?path=" + encodeURIComponent(path));
    // Keep the file's own line endings: a CRLF file saves as CRLF.
    const crlf = r.content.includes("\r\n");
    f = { kind: "file", id: "f:" + r.path, path: r.path, mtime: r.mtime, saved: r.content, banner: null, eol: crlf ? "CRLF" : "LF",
      state: EditorState.create({ doc: r.content, extensions: [...this.extensions, ...(crlf ? [EditorState.lineSeparator.of("\r\n")] : []), this.lang.of(langOf(r.path)[1]())] }) };
    this.files.push(f);
    this.onChange();
    return f;
  }

  show(f, line = 0, col = 0) {
    if (this.cur && this.cur !== f) this.cur.state = this.view.state;
    this.cur = f;
    this.view.setState(f.state);
    if (line > 0) {
      const doc = this.view.state.doc, ln = doc.line(Math.min(line, doc.lines));
      const pos = Math.min(ln.from + Math.max(col - 1, 0), ln.to);
      this.view.dispatch({ selection: { anchor: pos }, effects: EditorView.scrollIntoView(pos, { y: "center" }) });
    }
    this.renderCrumbs(); this.renderBanner(); this.renderStatus();
    requestAnimationFrame(() => this.view.focus());
  }

  // close forgets a file; false when the owner kept it to save first.
  close(f) {
    if (!f) return false;
    if (this.dirty(f) && !confirm(`${base(f.path)} tiene cambios sin guardar. ¿Cerrarlo y perderlos?`)) return false;
    if (f === this.cur) { this.cur = null; this.view.setState(EditorState.create({ doc: "", extensions: this.extensions })); }
    this.files.splice(this.files.indexOf(f), 1);
    this.onChange(f);
    return true;
  }

  async save(force = false) {
    const f = this.cur;
    if (!f) return;
    const content = this.view.state.sliceDoc(); // with the file's own line endings (doc.toString() joins with \n)
    try {
      const r = await this.api("/api/fs/write", { method: "POST", body: JSON.stringify({ path: f.path, content, mtime: f.mtime, force }) });
      f.mtime = r.mtime; f.saved = content; f.banner = null;
      this.onChange(); this.renderBanner();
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
      this.view.dispatch({ changes: { from: 0, to: this.view.state.doc.length, insert: r.content }, selection: { anchor: Math.min(sel, r.content.length) } });
      this.view.scrollDOM.scrollTop = top;
    } else {
      f.state = f.state.update({ changes: { from: 0, to: f.state.doc.length, insert: r.content } }).state;
    }
    this.onChange(); this.renderBanner();
  }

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

  renderCrumbs() {
    const f = this.cur;
    if (!f) { this.crumbsEl.innerHTML = ""; return; }
    let p = f.path;
    if (this.home && p.toLowerCase().startsWith(this.home.toLowerCase())) p = "~" + p.slice(this.home.length);
    const parts = p.split(/[\\/]/).filter(Boolean);
    this.crumbsEl.innerHTML = parts.map((s, i) => i === parts.length - 1
      ? `${fileIcon(s)}<span class="ed-cur">${esc(s)}</span>`
      : `<span>${esc(s)}</span><span class="ed-sep">›</span>`).join("");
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

  renderStatus() {
    const f = this.cur;
    if (!f) { this.statusEl.innerHTML = ""; return; }
    const st = this.view.state, head = st.selection.main.head, line = st.doc.lineAt(head);
    const sel = st.selection.main.to - st.selection.main.from;
    this.statusEl.innerHTML = `<span>${this.dirty(f) ? "● sin guardar · Ctrl+S" : "guardado"}</span><span class="sp"></span>
      <span>Ln ${line.number}, Col ${head - line.from + 1}${sel ? ` (${sel} seleccionados)` : ""}</span><span>Espacios: 2</span><span>UTF-8</span><span>${f.eol}</span><span>${langOf(f.path)[0]}</span>`;
  }

  focus() { this.view.focus(); }
}

export function esc(s) {
  return String(s).replace(/[&<>"']/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" })[c]);
}

// fileIcon is a small VS Code (Seti)-like mark for a file name.
const ICONS = {
  json: ["{}", "#cbcb41"], jsonc: ["{}", "#cbcb41"], js: ["JS", "#cbcb41"], mjs: ["JS", "#cbcb41"], cjs: ["JS", "#cbcb41"], jsx: ["⚛", "#519aba"],
  ts: ["TS", "#519aba"], mts: ["TS", "#519aba"], tsx: ["⚛", "#519aba"], go: ["GO", "#519aba"], py: ["PY", "#4b8bbe"], rs: ["RS", "#d6764a"],
  md: ["M↓", "#519aba"], mdx: ["M↓", "#519aba"], html: ["<>", "#e37933"], htm: ["<>", "#e37933"], css: ["#", "#519aba"], scss: ["#", "#f55385"],
  yaml: ["!", "#a074c4"], yml: ["!", "#a074c4"], toml: ["⚙", "#8a8a8a"], sql: ["DB", "#f55385"], sh: ["$", "#8dc149"], ps1: ["PS", "#519aba"],
  svg: ["◇", "#e37933"], png: ["▣", "#a074c4"], jpg: ["▣", "#a074c4"], jpeg: ["▣", "#a074c4"], gif: ["▣", "#a074c4"], ico: ["▣", "#cbcb41"],
  lock: ["🔒", "#8a8a8a"], txt: ["≡", "#8a8a8a"], log: ["≡", "#8a8a8a"], env: ["⚙", "#8a8a8a"], exe: ["▶", "#8a8a8a"], mod: ["GO", "#e37933"], sum: ["GO", "#e37933"],
  woff2: ["A", "#8a8a8a"], ttf: ["A", "#8a8a8a"], zip: ["▤", "#8a8a8a"], pdf: ["▤", "#e05252"], csv: ["≡", "#8dc149"], xml: ["<>", "#e37933"],
};
const NAMES = {
  ".gitignore": ["◆", "#e05535"], ".gitattributes": ["◆", "#e05535"], "package.json": ["{}", "#8dc149"], "license": ["🎗", "#cbcb41"],
  "dockerfile": ["🐳", "#519aba"], "makefile": ["⚙", "#e37933"], "readme.md": ["ⓘ", "#519aba"], ".nvmrc": ["≡", "#8dc149"], "go.mod": ["GO", "#e37933"],
};
export function fileIcon(name) {
  const low = name.toLowerCase();
  let [g, c] = NAMES[low] || (low.startsWith(".env") ? ["⚙", "#8a8a8a"] : ICONS[extOf(low)] || ["≡", "#8a8a8a"]);
  return `<span class="fi" style="color:${c}">${g}</span>`;
}
