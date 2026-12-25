// Mark's terminal view, in the spirit of Warp: vertical tabs on the left (or a
// VS Code-like explorer), real terminals (shells and Claude Code) split into
// blocks per command and sitting on the input, files open as tabs of their own,
// and one input at the bottom that writes to the terminal or to Mark (Ctrl+I).
import { Terminal } from "@xterm/xterm";
import { FitAddon } from "@xterm/addon-fit";
import { WebglAddon } from "@xterm/addon-webgl";
import { WebLinksAddon } from "@xterm/addon-web-links";
import { Unicode11Addon } from "@xterm/addon-unicode11";
import { SearchAddon } from "@xterm/addon-search";
import { SerializeAddon } from "@xterm/addon-serialize";
import "@xterm/xterm/css/xterm.css";
import "./term.css";
import { Editor, esc, fileIcon, ask, hasSide } from "./editor.js";
import { startPrism } from "./prism.js";
import { grain } from "./grain.js";
import { menu, closeMenu } from "./menu.js";
import { findPaths, joined } from "./links.js";
import { P, loadPrefs, savePrefs, settings, openerFor, appName, extOf, PREVIEW } from "./prefs.js";
import { isMarkdown } from "./viewer.js";
import { paint } from "./code.js";

// ---------- helpers ----------
async function api(path, opts = {}) {
  const headers = { "X-Mark": "1", ...(opts.body ? { "Content-Type": "application/json" } : {}) };
  const r = await fetch(path, { ...opts, headers: { ...headers, ...(opts.headers || {}) } });
  if (!r.ok) throw new Error((await r.text()).trim() || r.statusText);
  return (r.headers.get("content-type") || "").includes("json") ? r.json() : r.text();
}
const post = (path, body) => api(path, { method: "POST", body: JSON.stringify(body) });
const load = (k, d) => { try { const v = JSON.parse(localStorage.getItem(k)); return v == null ? d : v; } catch (e) { return d; } };
const save = (k, v) => localStorage.setItem(k, JSON.stringify(v));
const sep = (p) => (p.includes("/") && !p.includes("\\") ? "/" : "\\");
const base = (p) => p.replace(/[\\/]+$/, "").split(/[\\/]/).pop() || p;
const dirOf = (p) => p.replace(/[\\/][^\\/]+$/, "");
const join = (dir, name) => dir.replace(/[\\/]+$/, "") + sep(dir) + name;
const enc = new TextEncoder();
let HOME = "";
const tilde = (p) => (HOME && p && p.toLowerCase().startsWith(HOME.toLowerCase()) ? "~" + p.slice(HOME.length) : p || "");
const icon = (id, size = 14) => `<svg class="i" style="width:${size}px;height:${size}px"><use href="#i-${id}"/></svg>`;
// Line icons (Lucide's shapes, MIT) for the terminal view.
const LI = {
  panel: '<rect x="3" y="3" width="18" height="18" rx="2"/><path d="M9 3v18"/>',
  tabs: '<rect x="3" y="4" width="18" height="6" rx="1.5"/><rect x="3" y="14" width="18" height="6" rx="1.5"/>',
  files: '<path d="M20 17a2 2 0 0 1-2 2H4a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2h4l2 2h8a2 2 0 0 1 2 2z"/><path d="M8 11h8M8 14h5"/>',
  search: '<circle cx="11" cy="11" r="7"/><path d="m20 20-3.5-3.5"/>',
  sliders: '<path d="M4 7h10M18 7h2M4 17h4M12 17h8"/><circle cx="16" cy="7" r="2"/><circle cx="10" cy="17" r="2"/>',
  plus: '<path d="M12 5v14M5 12h14"/>',
  terminal: '<path d="m5 8 4 4-4 4M12 16h7"/>',
  x: '<path d="M18 6 6 18M6 6l12 12"/>',
  more: '<circle cx="12" cy="5" r="1"/><circle cx="12" cy="12" r="1"/><circle cx="12" cy="19" r="1"/>',
  chevl: '<path d="m15 18-6-6 6-6"/>',
  user: '<circle cx="12" cy="8" r="4"/><path d="M4.5 20.5a7.5 7.5 0 0 1 15 0"/>',
  chevd: '<path d="m6 9 6 6 6-6"/>',
  check: '<path d="M20 6 9 17l-5-5"/>',
  branch: '<path d="M6 3v12"/><circle cx="18" cy="6" r="3"/><circle cx="6" cy="18" r="3"/><path d="M18 9a9 9 0 0 1-9 9"/>',
  chevr: '<path d="m9 18 6-6-6-6"/>',
  folder: '<path d="M20 20a2 2 0 0 0 2-2V8a2 2 0 0 0-2-2h-7.9a2 2 0 0 1-1.69-.9L9.6 3.9A2 2 0 0 0 7.93 3H4a2 2 0 0 0-2 2v13a2 2 0 0 0 2 2Z"/>',
  file: '<path d="M15 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V7Z"/><path d="M14 2v4a2 2 0 0 0 2 2h4"/>',
  fileplus: '<path d="M12 21H6a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2h8l5 5v4"/><path d="M14 3v5h5"/><circle cx="18" cy="18" r="4"/><path d="M18 16.3v3.4M16.3 18h3.4"/>',
  folderplus: '<path d="M11 20H4a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2h3.9a2 2 0 0 1 1.69.9l.81 1.2a2 2 0 0 0 1.67.9H20a2 2 0 0 1 2 2v3"/><circle cx="18" cy="18" r="4"/><path d="M18 16.3v3.4M16.3 18h3.4"/>',
  refresh: '<path d="M20 11.5A8 8 0 1 1 17.7 6.3"/><path d="M19 2.5v4.3h-4.3"/>',
  collapse: '<rect x="8" y="8" width="13" height="13" rx="2"/><path d="M4 16V5a1.5 1.5 0 0 1 1.5-1.5H16M11.5 14.5h6"/>',
  up: '<path d="m18 15-6-6-6 6"/>',
  gear: '<path d="M12.2 2h-.4a2 2 0 0 0-2 2v.2a2 2 0 0 1-1 1.7l-.4.3a2 2 0 0 1-2 0l-.2-.1a2 2 0 0 0-2.7.7l-.2.4a2 2 0 0 0 .7 2.7l.2.1a2 2 0 0 1 1 1.7v.5a2 2 0 0 1-1 1.8l-.2.1a2 2 0 0 0-.7 2.7l.2.4a2 2 0 0 0 2.7.7l.2-.1a2 2 0 0 1 2 0l.4.3a2 2 0 0 1 1 1.7v.2a2 2 0 0 0 2 2h.4a2 2 0 0 0 2-2v-.2a2 2 0 0 1 1-1.7l.4-.3a2 2 0 0 1 2 0l.2.1a2 2 0 0 0 2.7-.7l.2-.4a2 2 0 0 0-.7-2.7l-.2-.1a2 2 0 0 1-1-1.7v-.5a2 2 0 0 1 1-1.8l.2-.1a2 2 0 0 0 .7-2.7l-.2-.4a2 2 0 0 0-2.7-.7l-.2.1a2 2 0 0 1-2 0l-.4-.3a2 2 0 0 1-1-1.7V4a2 2 0 0 0-2-2Z"/><circle cx="12" cy="12" r="3"/>',
  pin: '<path d="M12 17v5M9 10.8a2 2 0 0 1-1.1 1.8l-1.8.9A2 2 0 0 0 5 15.2V16a1 1 0 0 0 1 1h12a1 1 0 0 0 1-1v-.8a2 2 0 0 0-1.1-1.7l-1.8-.9A2 2 0 0 1 15 10.8V7a1 1 0 0 1 1-1 2 2 0 0 0 0-4H8a2 2 0 0 0 0 4 1 1 0 0 1 1 1Z"/>',
  claude: '<path d="M12 3v18M4.2 7.5l15.6 9M4.2 16.5l15.6-9"/>',
  dot: '<circle cx="12" cy="12" r="5" fill="currentColor" stroke="none"/>',
  none: '<circle cx="12" cy="12" r="9"/><path d="m5.7 5.7 12.6 12.6"/>',
  case: '<path d="m2 17 4-10 4 10M3.3 14h5.4"/><circle cx="16.5" cy="13.5" r="3.5"/><path d="M20 10v7"/>',
  word: '<path d="M3 5v14M21 5v14"/><circle cx="10" cy="13" r="3"/><path d="M13 10v6"/>',
  regex: '<path d="M16 4v10M11.7 6.5l8.6 5M11.7 11.5l8.6-5"/><rect x="4" y="15" width="4" height="4" rx="1"/>',
  link: '<path d="M10 13a5 5 0 0 0 7.54.54l3-3a5 5 0 0 0-7.07-7.07l-1.72 1.71"/><path d="M14 11a5 5 0 0 0-7.54-.54l-3 3a5 5 0 0 0 7.07 7.07l1.71-1.71"/>',
};
const li = (n, size = 15, sw = 1.7) => `<svg class="li" viewBox="0 0 24 24" width="${size}" height="${size}" fill="none" stroke="currentColor" stroke-width="${sw}" stroke-linecap="round" stroke-linejoin="round">${LI[n]}</svg>`;
const frame = () => new Promise((r) => requestAnimationFrame(() => r()));

// Nerd Font icons (Terminal-Icons, oh-my-posh, starship) come from Mark's own
// symbols font when the PC has no Nerd Font.
const FONT = '"Cascadia Code NF","CaskaydiaCove Nerd Font","CaskaydiaMono Nerd Font","Cascadia Mono","Mark Symbols","Geist Mono",Consolas,monospace';
// Waiting at the prompt, the input is the prompt: the terminal shows no cursor.
let IDLE;
const THEME = {
  background: "rgba(45,42,46,0)", // the prism shows through
  foreground: "#fcfcfa", cursor: "#ffd866", cursorAccent: "#221f23",
  selectionBackground: "rgba(120,160,255,.28)", selectionInactiveBackground: "rgba(120,160,255,.14)",
  black: "#403d41", red: "#ff6188", green: "#a9dc76", yellow: "#ffd866", blue: "#82aaff", magenta: "#ab9df2", cyan: "#78dce8", white: "#e0dfdf",
  brightBlack: "#888589", brightRed: "#ff8aa7", brightGreen: "#c2ea98", brightYellow: "#ffe59b", brightBlue: "#9cc0ff", brightMagenta: "#c5baf7", brightCyan: "#a4e8f0", brightWhite: "#ffffff",
  overviewRulerBorder: "#221f23",
  scrollbarSliderBackground: "rgba(146,143,147,.25)", scrollbarSliderHoverBackground: "rgba(172,169,173,.4)", scrollbarSliderActiveBackground: "rgba(188,185,189,.5)",
};

// ---------- state ----------
const T = {
  root: null, mounted: false, shells: [],
  tabs: [],     // terminals
  order: [],    // what the tab list shows, in order: terminals and open files
  cur: null,    // the item shown: a terminal or a file
  active: null, // the last terminal shown (the input writes to it)
  recent: load("mark.recent", []),
  browse: null, follow: true,
  open: new Set(load("mark.tree.open", [])),
  side: load("mark.side", true),
  panel: load("mark.panel", "tabs"), // tabs | files
  mode: "term", // term | mark: where the input sends
  hist: { shell: load("mark.hist.shell", []), claude: load("mark.hist.claude", []), mark: load("mark.hist.mark", []) },
  filter: "",
  git: { repo: "", files: {} },
  editor: null,
};

// ---------- layout ----------
function layout() {
  T.root.innerHTML = `
  <div class="tv">
    <canvas class="tv-bg" aria-hidden="true"></canvas><div class="tv-shade"></div>
    <aside class="tv-side">
      <div class="tv-sidetop">
        <button class="tv-ib" data-t="side" title="Show or hide the panel">${li("panel")}</button>
        <div class="tv-sw" role="tablist" aria-label="Terminal or editor"><span class="tv-sw-bg" aria-hidden="true"></span>
          <button class="tv-sw-b" data-t="panel-tabs" role="tab" title="Terminals (Ctrl+\`)"><span class="tv-sw-i">${li("terminal", 15, 1.8)}</span>Terminal</button>
          <button class="tv-sw-b" data-t="panel-files" role="tab" title="Explorer and open files (Ctrl+B)"><span class="tv-sw-i">${li("file", 14, 1.8)}</span>Editor<span class="tv-sw-n" hidden></span></button></div>
      </div>
      <div class="tv-pnl tv-pnl-tabs">
        <div class="tv-search">${li("search", 14)}<input placeholder="Search tabs…" spellcheck="false" aria-label="Search tabs">
          <button class="tv-ib" data-t="settings" title="Settings (Ctrl+,)">${li("gear")}</button>
          <button class="tv-ib" data-t="newmenu" title="Choose a shell or Claude Code">${li("chevd")}</button>
          <button class="tv-ib" data-t="new" title="New tab (Ctrl+Shift+T)">${li("plus", 16)}</button></div>
        <div class="tv-vtabs" role="tablist"></div>
      </div>
      <div class="tv-pnl tv-pnl-files">
        <div class="tv-search tv-fsearch">${li("search", 14)}<input placeholder="Search files…" spellcheck="false" aria-label="Search files or go to a path" title="A name searches the folder; a path (~\\, C:\\, ..\\) goes to it. Ctrl+Enter runs cd.">
          <button class="tv-ib" data-t="newfile" title="New file">${li("fileplus", 16)}</button>
          <button class="tv-ib" data-t="newdir" title="New folder">${li("folderplus", 16)}</button></div>
        <div class="tv-root"><span class="tv-rootname" title=""></span><span class="tv-sp"></span>
          <button class="tv-ib" data-t="refresh" title="Refresh">${li("refresh", 14)}</button>
          <button class="tv-ib" data-t="collapse" title="Collapse all">${li("collapse", 14)}</button></div>
        <div class="tv-tree" role="tree" tabindex="0"></div>
        <div class="tv-hits" hidden role="listbox"></div>
      </div>
    </aside>
    <section class="tv-main">
      <div class="tv-ftabs" hidden role="tablist"></div>
      <div class="tv-left">
        <div class="tv-stack"></div>
        <div class="tv-find" hidden role="search"><input placeholder="Find in the terminal" spellcheck="false" aria-label="Find in the terminal"><span class="tv-fcount" aria-live="polite"></span>
          <button class="tv-ib" data-find="caseSensitive" title="Match case (Alt+C)">${li("case")}</button><button class="tv-ib" data-find="wholeWord" title="Whole word (Alt+W)">${li("word")}</button><button class="tv-ib" data-find="regex" title="Regular expression (Alt+R)">${li("regex")}</button>
          <button class="tv-ib" data-t="findup" title="Previous (Enter)">${li("up")}</button><button class="tv-ib" data-t="finddown" title="Next (Shift+Enter)">${li("chevd")}</button><button class="tv-ib" data-t="findx" title="Close (Esc)">${li("x")}</button></div>
        <div class="tv-drop" hidden>Drop to write its path here</div>
        <div class="tv-mark" hidden></div>
        <form class="tv-in" autocomplete="off">
          <div class="tv-chips"></div>
          <div class="tv-edit"><pre class="tv-hl" aria-hidden="true"></pre><textarea rows="1" spellcheck="false" aria-label="Type"></textarea></div>
          <div class="tv-hint"></div>
          <div class="tv-queue" hidden></div>
        </form>
      </div>
      <div class="tv-ed" hidden></div>
    </section>
  </div>
  <div class="tv-qo" hidden><div class="tv-qo-box"><input spellcheck="false" placeholder="Open a file by name…"><div class="tv-qo-list"></div><div class="tv-qo-root"></div></div></div>`;
  T.editor = new Editor(T.root.querySelector(".tv-ed"), api, {
    onChange: (closed) => { if (closed) dropItem(closed); renderTabs(); },
    onFocusTerminal: () => { if (T.active) activate(T.active); },
    onLink: (href, f) => {
      if (/^https?:/i.test(href)) return openLink(href);
      let to = href.replace(/[?#].*$/, ""); try { to = decodeURIComponent(to); } catch (e) {}
      resolve(to, dirOf(f.path)).then((x) => (x.exists ? openPath(x) : toast("No such file: " + to)));
    },
    onMenu: (f, x, y) => fileMenu(f, x, y),
    onPreview: (f) => openFile(f.path, 0, 0, "preview"),
  });
  // The panel button and the switch go up to Mark's top bar, so hiding the
  // panel moves nothing; without one (a bare page) they stay in the panel.
  const head = document.getElementById("term-head");
  if (head) { head.appendChild(T.root.querySelector(".tv-sidetop")); T.head = head; }
  wire();
  applySide();
  T.prism = startPrism(q(".tv-bg"), { fps: () => (q(".tv").classList.contains("prog") ? 8 : 20) }); // barely seen under a program's screen
  applyBg();
}

// The animated background, like Warp's: on unless turned off; it rests while a
// file is open (the editor covers it) and while the window is hidden.
function applyBg() {
  const on = load("mark.bg", true) && !(T.cur && T.cur.kind === "file");
  q(".tv").classList.toggle("bg", load("mark.bg", true));
  if (on) T.prism.start(); else T.prism.stop();
}

// The panel button and the Terminal | Editor switch live in Mark's top bar (T.head).
const q = (sel) => T.root.querySelector(sel) || (T.head && T.head.querySelector(sel));

function applySide() {
  q(".tv").classList.toggle("noside", !T.side);
  q(".tv-pnl-tabs").hidden = T.panel !== "tabs";
  q(".tv-pnl-files").hidden = T.panel !== "files";
  // The three buttons stay put (Warp's do); only the panel under them comes and goes.
  q('[data-t="side"]').classList.toggle("on", T.side);
  // Terminal | Editor: which panel shows, as a switch whose back slides.
  q(".tv-sw").classList.toggle("ed", T.panel === "files");
  if (T.head) T.head.classList.toggle("noside", !T.side);
  q('[data-t="panel-tabs"]').classList.toggle("on", T.panel === "tabs");
  q('[data-t="panel-files"]').classList.toggle("on", T.panel === "files");
  if (T.editor) renderFileTabs();
  refit();
}
function setPanel(p) {
  T.panel = p; T.side = true;
  save("mark.panel", T.panel); save("mark.side", T.side);
  applySide();
  // The explorer opens where the terminal is (unless you unlinked it to browse elsewhere).
  if (T.panel === "files" && T.side) browse((T.follow && T.active && T.active.info.cwd) || T.browse || HOME);
}

// ---------- terminals ----------
// A terminal is drawn and measured before its console starts, so programs that
// center things (a profile's banner) see the real width from the start.
function makeTab() {
  const el = document.createElement("div");
  el.className = "tv-pane";
  q(".tv-stack").appendChild(el);
  const tab = {};
  const term = new Terminal({
    fontFamily: FONT, fontSize: load("mark.fontSize", FONT_SIZE), lineHeight: 1.15, letterSpacing: 0,
    theme: IDLE ||= { ...THEME, cursor: "rgba(0,0,0,0)", cursorAccent: THEME.foreground }, cursorInactiveStyle: "none", cursorBlink: P.term.cursorBlink, cursorStyle: P.term.cursorStyle, cursorWidth: 2, scrollback: P.term.scrollback,
    allowProposedApi: true, drawBoldTextInBrightColors: false,
    minimumContrastRatio: 3, // dark grey on black, as some programs print, still reads
    rescaleOverlappingGlyphs: true, // icons wider than their cell
    scrollOnEraseInDisplay: true, // what a program clears goes up, it is not lost
    vtExtensions: { kittyKeyboard: true }, // programs that ask can tell Shift+Enter from Enter
    overviewRuler: { width: 6 },
    // How this console wraps and repaints on a resize (VS Code sets the same).
    windowsPty: { backend: "conpty", buildNumber: 22621 },
    rightClickSelectsWord: false, allowTransparency: true,
    // Links a program writes as links (OSC 8, as Claude Code does) open in the
    // default browser like the ones found in the text, not with xterm's own
    // handler (the browser's confirm(), then a window inside Mark).
    linkHandler: {
      activate: (e, uri) => { if (linkClick(e)) openAny(uri, tab); }, allowNonHttpProtocols: true,
      hover: (e, uri) => { tab.hover = { uri }; }, leave: () => { tab.hover = null; },
    },
  });
  const fit = new FitAddon(), search = new SearchAddon(), serial = new SerializeAddon();
  term.loadAddon(fit);
  term.loadAddon(serial);
  term.loadAddon(search);
  term.loadAddon(new Unicode11Addon());
  term.unicode.activeVersion = "11";
  term.loadAddon(new WebLinksAddon((e, uri) => { e.preventDefault(); if (linkClick(e)) openLink(uri); }, { hover: (e, uri) => { tab.hover = { uri }; }, leave: () => { tab.hover = null; } }));
  term.open(el);
  term.onResize(() => { el.dataset.cols = term.cols; }); el.dataset.cols = term.cols;
  try { const gl = new WebglAddon(); gl.onContextLoss(() => gl.dispose()); term.loadAddon(gl); } catch (e) { /* DOM renderer */ }
  Object.assign(tab, { kind: "term", id: null, info: { title: "…", cwd: "", state: "" }, term, fit, search, serial, el, ws: null, blocks: [], closed: false, retry: 0, kitty: 0, queue: [], cursor: false, born: performance.now() });
  term.onData((d) => {
    // Output drawn again holds questions already answered back then.
    const reply = REPLY.test(d); // the terminal's own answer, not a key
    if (reply && tab.replay) return;
    if (!reply && ownInput(tab)) {
      if (d === "\x03") return interrupt(tab);
      if (d === "\x7f") return;
      if (!/^[\x00-\x1f]/.test(d)) return toInput(d); // commands are written in the input, wherever you clicked
      if (tab.info.state === "prompt" && d !== "\x0c" && d !== "\r") { tab.line = true; showCursor(tab); } // the shell's own search, completion…
    } else if (!reply && tab.line && (d === "\x03" || d === "\x1b" && tab.info.shell !== "bash")) { tab.line = false; showCursor(tab); }
    send(tab, enc.encode(d));
  });
  term.onBinary((d) => send(tab, Uint8Array.from(d, (c) => c.charCodeAt(0))));
  term.onResize(({ cols, rows }) => {
    // The console gets the size once the resize settles, not on every step of a drag.
    // Block marks hide until the console has repainted for the new width
    // (no output for a moment), then go back on their lines.
    clearTimeout(tab.sizeTimer); clearInterval(tab.settleTimer);
    tab.el.classList.add("reflow");
    tab.sizeTimer = setTimeout(() => {
      sendCtl(tab, { type: "resize", cols, rows });
      settle(tab, performance.now());
    }, 120);
    anchor(tab); redrawLater(tab);
  });
  // A full-screen program (vim, less…) draws on the alternate screen: the block
  // marks would sit over its text, so they hide while it is there. Programs
  // that print in place (Claude Code) keep the earlier blocks' rules above.
  term.buffer.onBufferChange((b) => { el.classList.toggle("busy", b.type === "alternate"); anchor(tab); });
  term.onWriteParsed(() => { anchor(tab); tab.changed = true; });
  term.onScroll(() => anchor(tab));
  term.onRender(() => anchor(tab)); // the cursor also moves on resizes, with no write
  term.attachCustomKeyEventHandler((e) => keyInTerminal(tab, e));
  el.addEventListener("contextmenu", (e) => {
    e.preventDefault();
    if (P.term.rightClick !== "paste" || e.shiftKey) return paneMenu(tab, e);
    if (term.hasSelection()) { copy(term.getSelection()); term.clearSelection(); } else pasteInto(tab);
  });
  el.addEventListener("mouseup", () => setTimeout(() => { if (P.term.copyOnSelect && term.hasSelection()) copy(term.getSelection()); }, 0));
  el.addEventListener("paste", (e) => {
    if (imagePaste(tab, e)) return;
    const text = e.clipboardData && e.clipboardData.getData("text");
    e.preventDefault(); e.stopPropagation();
    if (text) pasteText(tab, text);
  }, true);
  search.onDidChangeResults((r) => { if (tab === T.active) findCount(r); });
  signals(tab);
  // The empty space above output that sits on the input scrolls the terminal too.
  el.addEventListener("wheel", (e) => {
    if (term.element && term.element.contains(e.target)) return;
    e.preventDefault();
    term.scrollLines(Math.round(e.deltaY / 40) || Math.sign(e.deltaY));
  }, { passive: false });
  blocks(tab);
  term.registerLinkProvider(pathLinks(tab));
  return tab;
}

const REPLY = /^\x1b(?:\[[?>=]?[\d;:]*[cnRyIO]|\[\?[\d;]*(?:\$y|u)|\]|P)/;

// signals listens to what programs tell the terminal: that they draw a screen
// and want the keyboard, progress, messages, text for the clipboard.
const SCREEN = new Set([1, 9, 47, 1000, 1002, 1003, 1004, 1006, 1047, 1049, 2004]);
function signals(tab) {
  const p = tab.term.parser;
  p.registerCsiHandler({ prefix: "?", final: "h" }, (a) => { if (a.some((n) => SCREEN.has(n))) wantsKeys(tab); return false; });
  p.registerCsiHandler({ prefix: ">", final: "u" }, () => { tab.kitty++; wantsKeys(tab); return false; });
  p.registerCsiHandler({ prefix: "<", final: "u" }, (a) => { tab.kitty = Math.max(0, tab.kitty - (a[0] || 1)); return false; });
  p.registerOscHandler(9, (d) => {
    const m = /^4;(\d)(?:;(\d+))?/.exec(d);
    if (m) { tab.progress = +m[1] ? { state: +m[1], value: Math.min(100, +(m[2] || 0)) } : null; drawProgress(tab); }
    else if (!/^\d+(;|$)/.test(d)) callsYou(tab, d); // 9;9 is the folder
    return true;
  });
  p.registerOscHandler(777, (d) => { const [kind, title, ...text] = d.split(";"); if (kind === "notify") callsYou(tab, text.join(";") || title); return true; });
  p.registerOscHandler(52, (d) => {
    const b = d.slice(d.indexOf(";") + 1);
    if (tab.replay || !b || b === "?") return true; // reading your clipboard is not for programs
    try { copy(new TextDecoder().decode(Uint8Array.from(atob(b), (c) => c.charCodeAt(0)))); } catch (e) {}
    return true;
  });
  tab.term.onBell(() => callsYou(tab, ""));
}
function drawProgress(tab) {
  const el = q(`.tv-vtab[data-item="t:${tab.id}"] .tv-prog`), g = tab.progress;
  if (!el) return;
  el.hidden = !g;
  if (g) { el.className = "tv-prog" + (g.state === 2 ? " bad" : g.state === 3 ? " any" : g.state === 4 ? " warn" : ""); el.style.setProperty("--p", g.value + "%"); }
}
const watching = (tab) => T.cur === tab && document.hasFocus() && !!T.root.offsetParent;
// callsYou marks a tab whose program rang or left a message while you look elsewhere.
function callsYou(tab, text) {
  if (tab.replay || !P.term.bell || watching(tab)) return;
  if (!tab.attn) { tab.attn = true; renderTabs(); }
  text = text.replace(/[\x00-\x1f]+/g, " ").trim().slice(0, 300);
  if (!text && tab.info.kind !== "claude" && !tab.info.claude) return; // a plain bell: the mark on the tab is enough
  if (performance.now() - (tab.calledAt || -1e9) < 4000) return;
  tab.calledAt = performance.now();
  toast(`**${tab.info.title}:** ${text || "Claude Code is waiting for you."}`, true);
}

// ---------- who has the keyboard ----------
// The input has it, and what you write there stays there until you press Enter,
// whatever a command takes. A program gets it when it asks: it draws its own
// screen, or the console says something is reading the keys (info.reading). Time
// says nothing: a command that takes a while is not waiting for you. Enter while
// one runs leaves yours in line, in sight, and it runs when the prompt is back.
const INTEGRATED = ["pwsh", "powershell", "cmd", "bash"];
// raw: a shell that says nothing about its prompt (WSL, one of your own, or one
// whose profile broke the marks): a plain terminal, with the keyboard in it.
const raw = (t) => t.info.kind !== "claude" && t.info.state === "" && !!t.id && (!INTEGRATED.includes(t.info.shell) || performance.now() - t.born > 10000);

// busy: a command sent now would not reach the shell's prompt.
const busy = (t) => t.info.kind !== "claude" && !raw(t) && (t.drawing || t.info.state === "running" || t.info.state === "" || t.sent === t.info.prompts);
// ownInput: what is typed is a command for the input, not keys for the terminal.
const ownInput = (t) => t.info.kind !== "claude" && t.info.state !== "exited" && !!t.id && !tuiMode(t) && !t.line;

function wantsKeys(tab) {
  if (tab.drawing || tab.replay || tab.over || !(tab.live || tab.info.state === "running")) return;
  if (tab.screen) return;
  tab.screen = true;
  handOver(tab);
}
// handOver gives the keyboard to the program that asks for it, unless you are
// in the middle of writing: that is yours, and never typed into a program.
function handOver(tab) {
  showCursor(tab);
  if (tab !== T.active) return;
  const ta = q(".tv-in textarea"), had = document.activeElement === ta;
  if (had && ta.value.trim() && T.mode === "term" && (tab.info.claude || /^\s*\S*claude\b/.test(tab.cmd || ""))) T.rich = true; // the start of your message to Claude
  renderInput();
  if (had && !T.rich && T.mode !== "mark" && !ta.value.trim()) focusActive();
}
// give hands the keyboard to a program that did not ask for it: you do (Esc).
function give(tab) { if (tab.info.state === "running") tab.given = true; showCursor(tab); renderInput(); focusActive(); }

function showCursor(tab) {
  const on = tuiMode(tab) || !!tab.line;
  if (tab.cursor === on) return;
  tab.cursor = on;
  tab.term.options.cursorInactiveStyle = on ? "outline" : "none";
  tab.term.options.theme = on ? THEME : IDLE;
}
function toInput(text) {
  if (T.mode === "mark") setMode("term");
  T.histPos = null;
  insert(text);
}
// interrupt is Ctrl+C: what was in line does not run, it goes back to the input.
function interrupt(tab) {
  Promise.resolve(tab.sending).then(() => send(tab, enc.encode("\x03"))); // after the command it stops, if that is still on its way
  if (!tab.queue.length) return;
  const ta = q(".tv-in textarea");
  ta.value = [...tab.queue.splice(0), ta.value].filter(Boolean).join("\n");
  grow(); renderInput();
}
// run sends a command to the shell that waits at its prompt.
function run(tab, text) {
  const line = tab.line;
  tab.ran = true; tab.line = false; tab.sent = tab.info.prompts; tab.lastSent = tab.cmd = text;
  showCursor(tab);
  tab.sending = (async () => {
    if (line) { send(tab, enc.encode(clearKey(tab))); await new Promise((r) => setTimeout(r, 60)); } // what was left on the shell's own line
    await post(`/api/term/${tab.id}/input`, { text, submit: true });
    tab.term.scrollToBottom();
  })().catch((e) => {
    tab.sent = null;
    const ta = q(".tv-in textarea");
    if (tab === T.active && !ta.value) { ta.value = text; grow(); } // not lost
    toast(e.message);
  });
}
// next runs what is in line, one at each prompt.
function next(tab) {
  if (tab.closed || !tab.queue.length || tab.info.state !== "prompt" || busy(tab)) return;
  run(tab, tab.queue.shift());
  if (tab === T.active) renderInput();
}
function renderQueue(t) {
  const el = q(".tv-queue"), list = t && T.mode !== "mark" && !t.drawing ? t.queue : [];
  el.hidden = !list.length; q(".tv-hint").hidden = !!list.length; // in the hints' place: the terminal keeps its size
  el.innerHTML = list.map((c, i) => `<div class="tv-q"><span class="tv-q-n">${i ? "Then" : "Next"}</span><button type="button" class="tv-q-c" data-q="${i}" title="Back to the input">${esc(c)}</button><button type="button" class="tv-ib" data-q="${i}" data-drop aria-label="Remove" title="Remove">${li("x", 13, 2)}</button></div>`).join("");
}
function queueClick(e) {
  const b = e.target.closest("[data-q]"), t = T.active;
  if (!b || !t) return;
  const [text] = t.queue.splice(+b.dataset.q, 1), ta = q(".tv-in textarea");
  if (text && b.dataset.drop == null) { ta.value = ta.value ? text + "\n" + ta.value : text; grow(); }
  renderInput(); focusInput();
}

// settle hides the block marks until the output has been quiet for a moment
// (at least 250 ms after since, at most 2.5 s), then puts them back on their lines.
function settle(tab, since) {
  clearInterval(tab.settleTimer);
  tab.el.classList.add("reflow");
  tab.settleTimer = setInterval(() => {
    const now = performance.now();
    if (now - since < 250 || (now - (tab.outAt || 0) < 250 && now - since < 2500)) return;
    clearInterval(tab.settleTimer);
    redecorate(tab);
    tab.el.classList.remove("reflow");
  }, 100);
}

// redrawLater redraws a terminal that is still as it opened (its profile's
// banner and a prompt, nothing run yet) after the window changes width, so the
// banner is centered for the new width. Once you run something, output stays.
function redrawLater(tab) {
  if (tab.ran || tab.info.kind === "claude" || !["pwsh", "powershell"].includes(tab.info.shell)) return;
  clearTimeout(tab.redrawTimer);
  tab.redrawTimer = setTimeout(() => {
    if (tab.ran || tab.info.state !== "prompt" || tab.drawnCols === tab.term.cols) return;
    if (tab === T.active && q(".tv-in textarea").value) return redrawLater(tab); // not under what you are typing
    tab.drawnCols = tab.term.cols;
    tab.redrawing = tab.drawing = true; // Mark's own command: the keyboard stays where it is
    setTimeout(() => { if (tab.drawing) { tab.drawing = false; if (tab === T.active) renderInput(); } }, 8000);
    typeLine(tab, "__MarkRedraw");
  }, 350);
}

// clearKey empties the shell's line. In bash, to the start and cut to the end:
// Ctrl+U is also the console's own key there, and it would eat the next letter.
const clearKey = (tab) => (tab.info.shell === "bash" ? "\x01\x0b" : "\x1b");

// typeLine clears what is half typed at the prompt and runs line. The clearing
// key goes first, on its own: Esc glued to the next letter reads as Alt+letter.
function typeLine(tab, line) {
  if (line !== "__MarkRedraw") tab.ran = true; // what is on its way must not be cleared by a redraw
  tab.sent = tab.info.prompts; tab.line = false; showCursor(tab); // yours wait until it is done
  send(tab, enc.encode(clearKey(tab)));
  setTimeout(() => send(tab, enc.encode(line + "\r")), 60);
}

// anchor keeps a short output sitting on the input, as Warp does: until the
// screen fills, the terminal is pushed down so its last line meets the input.
function anchor(tab) {
  const term = tab.term, screen = term.element;
  if (!screen) return;
  const buf = term.buffer.active;
  let off = 0;
  if (buf.type === "normal" && buf.viewportY === buf.baseY) { // at the bottom (scrolled up: as is)
    let used = buf.cursorY + 1;
    for (let y = term.rows - 1; y > buf.cursorY; y--) { const l = buf.getLine(buf.baseY + y); if (l && l.translateToString(true).trim()) { used = y + 1; break; } } // rows of the screen, below the scrollback
    const cell = screen.querySelector(".xterm-screen").offsetHeight / term.rows;
    off = Math.max(0, Math.floor((term.rows - used) * cell));
  }
  if (tab.off !== off) { tab.off = off; screen.style.transform = off ? `translateY(${off}px)` : ""; }
}

function bind(tab, info) {
  tab.id = info.id;
  tab.info = info;
  fitHidden(tab); // its real size before any output arrives (restored output depends on it)
  setTimeout(() => { if (tab === T.active && raw(tab)) { renderInput(); if (document.activeElement === q(".tv-in textarea") && !q(".tv-in textarea").value) focusActive(); } }, INTEGRATED.includes(info.shell) ? 10100 : 0);
  if (!T.tabs.includes(tab)) T.tabs.push(tab);
  if (!T.order.includes(tab)) T.order.push(tab);
  connect(tab);
  renderTabs();
}

async function newTab(opts = {}) {
  const cwd = opts.cwd || (T.active && T.active.info.cwd) || ""; // "": Mark's start folder (~\dev)
  const tab = makeTab();
  showMain("term");
  showPane(tab);
  await frame(); // the layout settles (panel, editor) before measuring
  fitTab(tab);
  try {
    tab.drawnCols = tab.term.cols;
    const info = await post("/api/term", { cwd, shell: opts.shell || "", kind: opts.kind || "shell", cols: tab.term.cols, rows: tab.term.rows, resume: opts.resume || "" });
    bind(tab, info);
    activate(tab);
    return tab;
  } catch (e) {
    tab.term.dispose(); tab.el.remove();
    if (T.cur) activate(T.cur);
    toast("Could not open the terminal: " + e.message);
  }
}

function connect(tab) {
  if (tab.closed) return;
  const ws = new WebSocket(`ws://${location.host}/api/term/${tab.id}/ws`);
  ws.binaryType = "arraybuffer";
  tab.ws = ws;
  ws.onmessage = (m) => {
    if (typeof m.data === "string") {
      const ev = JSON.parse(m.data);
      if (ev.type === "hello") {
        tab.term.reset(); tab.blocks = []; tab.retry = 0; tab.kitty = 0; tab.attn = false;
        tab.replay = !!ev.again; tab.live = tab.over = tab.screen = false;
      }
      if (ev.type === "live") {
        tab.term.write("", () => {
          tab.replay = false;
          const m = tab.term.modes;
          if (tab.info.state === "running" && (m.bracketedPasteMode || m.sendFocusMode || m.applicationCursorKeysMode || m.mouseTrackingMode !== "none" || tab.kitty || tab.term.buffer.active.type === "alternate")) tab.screen = true;
          showCursor(tab);
          if (tab === T.active) { renderInput(); if (tuiMode(tab) && document.activeElement === q(".tv-in textarea")) focusInput(); }
        });
        return;
      }
      if (ev.type === "prev") { tab.prevNext = true; return; }
      if (ev.info) updateInfo(tab, ev.info, ev.type);
      return;
    }
    tab.outAt = performance.now(); tab.term.write(new Uint8Array(m.data));
    if (tab.prevNext) {
      // Output from before Mark restarted: push it out of the screen, which the
      // new console clears, so it stays above in the scrollback.
      tab.prevNext = false;
      tab.term.write("\r\n".repeat(tab.term.rows));
    }
  };
  ws.onopen = () => { fitTab(tab); const { cols, rows } = tab.term; sendCtl(tab, { type: "resize", cols, rows }); };
  ws.onclose = (e) => {
    if (tab.closed || e.code === 1000) return; // closed on purpose, or the terminal is gone
    // Mark restarting, most likely: it comes back with its terminals. One it no
    // longer has is gone.
    setTimeout(async () => {
      const list = await api("/api/term").catch(() => null);
      if (tab.closed) return;
      if (list && !list.terms.some((t) => t.id === tab.id)) { toast(`The terminal ${tab.info.title} ended with Mark.`); return removeTab(tab); }
      connect(tab);
    }, Math.min(250 * ++tab.retry, 3000));
  };
}

function send(tab, bytes) { if (tab.ws && tab.ws.readyState === 1) tab.ws.send(bytes); }
function sendCtl(tab, obj) { if (tab.ws && tab.ws.readyState === 1) tab.ws.send(JSON.stringify(obj)); }

function updateInfo(tab, info, type) {
  const before = tab.info;
  tab.info = info;
  if (tab === T.active && (before.remote !== info.remote || before.claude !== info.claude)) dispatchEvent(new Event("markterm"));
  if (info.state === "running" && before.state !== "running") {
    tab.runningSince = performance.now();
    if (!["pwsh", "powershell", "bash"].includes(info.shell)) tab.over = tab.screen = false; // cmd has no mark for it
    setTimeout(() => { if (tab === T.active && tab.info.state === "running") renderInput(); }, 310); // it says so, if it is not a quick ls
  }
  if (info.state === "prompt" && before.state !== "prompt") {
    tab.live = tab.screen = tab.drawing = tab.given = tab.line = false; tab.cmd = ""; tab.progress = null; drawProgress(tab);
    if (tab === T.active) {
      if (before.state === "running") T.rich = false;
      // Back to the input, unless you are somewhere else (a file, a search, a menu).
      const a = document.activeElement;
      if (T.mode !== "mark" && T.cur === tab && (!a || a === document.body || tab.el.contains(a))) setTimeout(() => { if (T.cur === tab && tab.info.state === "prompt") q(".tv-in textarea").focus(); }, 0);
    }
    const secs = (performance.now() - (tab.runningSince || 0)) / 1000;
    if (before.state === "running" && secs >= 10 && P.term.notify && !tab.replay && !watching(tab)) {
      tab.attn = true;
      const b = tab.blocks[tab.blocks.length - 1], what = (b && b.text) || "The command";
      setTimeout(() => { const d = tab.blocks.findLast((x) => x.code != null), bad = d && d.code; toast(`**${tab.info.title}:** \`${what.split("\n")[0].slice(0, 80)}\` ${bad ? "failed" : "finished"} after ${secs < 90 ? Math.round(secs) + " s" : Math.round(secs / 60) + " min"}`, !bad); }, 100);
    }
  }
  if (type === "exit" && before.state !== "exited") {
    tab.term.write(`\r\n\x1b[2m[process ended with code ${info.exitCode}, Ctrl+Shift+W closes the tab]\x1b[0m\r\n`);
  }
  if (info.cwd && info.cwd !== before.cwd) {
    remember(info.cwd);
    if (tab === T.active) { save("mark.lastCwd", info.cwd); if (T.follow && T.panel === "files" && T.side) browse(info.cwd); }
  }
  renderTabs();
  showCursor(tab);
  if (info.reading && !before.reading) handOver(tab);
  else if (tab === T.active) renderInput();
  next(tab);
}

function follow(tab, on) {
  if (!tab) return;
  post(`/api/term/${tab.id}/follow`, { on }).then(() => toast(on ? "I wrote to you on WhatsApp: follow this terminal there." : "WhatsApp let go of the terminal.", true)).catch((e) => toast(e.message));
}

function showPane(tab) {
  const back = !tab.el.classList.contains("on");
  for (const t of T.tabs) t.el.classList.toggle("on", t === tab);
  if (back && tab.id) catchUp(tab);
}
// catchUp draws a terminal in the same frame that shows it. xterm.js does not draw
// one that is hidden, and sees a frame late that it shows: until then it has the
// picture from when you left, then jumps. There is no public call for it; without
// this one it only does that again.
function catchUp(tab) {
  try {
    const r = tab.term._core._renderService;
    r._handleIntersectionChange({ isIntersecting: true });
    // Its canvas may still hold that picture, and drawing adds to what is there.
    for (const c of tab.el.querySelectorAll(".xterm-screen canvas")) { const gl = c.getContext("webgl2"); if (gl) gl.clear(gl.COLOR_BUFFER_BIT); }
    r.refreshRows(0, tab.term.rows - 1, true);
    anchor(tab);
  } catch (e) { /* its own way, a frame later */ }
}
function showMain(kind) { q(".tv-left").hidden = kind !== "term"; q(".tv-ed").hidden = kind !== "file"; }

// ---------- items: terminals and files ----------
function activate(item, line, col) {
  if (!item) return;
  T.cur = item;
  item.attn = false;
  if (item.kind === "file") {
    showMain("file");
    T.editor.show(item, line, col);
    T.cur = item; T.lastFile = item; applyBg();
  } else {
    if (T.active !== item) setTimeout(() => dispatchEvent(new Event("markterm")));
    T.active = item;
    showMain("term");
    showPane(item);
    applyBg();
    renderInput();
    requestAnimationFrame(() => { fitTab(item); anchor(item); focusInput(); });
    // Going to a terminal makes the explorer follow it again, after browsing elsewhere.
    T.follow = true;
    if (item.info.cwd && T.panel === "files" && T.side) browse(item.info.cwd);
  }
  renderTabs();
}


function dropItem(item) {
  const i = T.order.indexOf(item);
  if (i < 0) return;
  T.order.splice(i, 1);
  if (T.cur === item) {
    T.cur = null;
    const next = T.order[Math.min(i, T.order.length - 1)];
    if (next) activate(next); else newTab();
  }
}

async function closeItem(item) {
  if (!item) return;
  if (item.kind === "file") { T.editor.close(item); return; } // the editor tells us (onChange) when it is gone
  const tab = item;
  if (tab.info.state === "running" && !(await ask({ title: `Close "${tab.info.title}"?`, text: "Something is still running in it. Closing the tab stops it.", ok: "Close and stop", danger: true }))) return;
  if (tab.closed) return; // closed meanwhile
  tab.closed = true;
  try { tab.ws && tab.ws.close(); } catch (e) {}
  if (tab.id) api("/api/term/" + tab.id, { method: "DELETE" }).catch(() => {});
  removeTab(tab);
}

function removeTab(tab) {
  tab.closed = true;
  T.tabs.splice(T.tabs.indexOf(tab), 1);
  tab.term.dispose();
  tab.el.remove();
  if (T.active === tab) T.active = T.tabs[T.tabs.length - 1] || null;
  dropItem(tab);
  renderTabs();
}

// ---------- opening files and links ----------
const copy = (text) => navigator.clipboard.writeText(text).catch(() => toast("The clipboard is not available."));
const linkClick = (e) => !e.button && (P.term.links !== "ctrl" || e.ctrlKey || e.metaKey); // the right button opens its menu
const resolve = (path, cwd) => api(`/api/fs/resolve?cwd=${encodeURIComponent(cwd || HOME)}&path=${encodeURIComponent(path)}`).catch(() => ({ exists: false }));

// openWith opens a file or an address with an app: "" or system for the default
// one, choose for Windows' own list. In Mark's window the window starts it, so
// it comes up in front.
function openWith(target, id = "", line = 0, col = 0) {
  const what = { target, with: id, line: line || 0, col: col || 0 };
  const host = window.chrome && window.chrome.webview;
  const failed = (e) => toast("Could not open it: " + e.message);
  if (!host || (/^https?:/i.test(target) && (!id || id === "system"))) return post("/api/open", what).catch(failed);
  post("/api/open", { ...what, check: true }).then((r) => host.postMessage(JSON.stringify({ open: { ...what, target: r.path || target } }))).catch(failed);
}
function openLink(uri) { if (/^https?:\/\//i.test(uri)) openWith(uri, P.browser); }
// openAny follows a link a program wrote as such (OSC 8).
async function openAny(uri, tab) {
  if (/^https?:/i.test(uri)) return openLink(uri);
  if (!/^file:/i.test(uri)) return toast("Mark opens web links and files, not " + uri.slice(0, 60));
  const f = findPaths(uri)[0], x = f && (await resolve(f.path, tab.info.cwd));
  if (x && x.exists) openPath({ ...x, line: f.line, col: f.col }); else toast("No such file: " + uri);
}
function openPath(x, e) {
  if (!x.dir) return openFile(x.path, x.line, x.col);
  if (e && e.shiftKey) return cd(x.path);
  T.follow = false; T.panel = "files"; T.side = true; applySide(); browse(x.path);
}

// openFile opens a file with what you chose for its kind (settings), or with how:
// mark, preview, system, or an app.
async function openFile(path, line, col, how) {
  how = how || openerFor(path);
  if (how !== "mark" && how !== "preview") return openWith(path, how, line, col);
  try {
    const f = how === "preview" ? await (hasSide(path) ? T.editor.beside(path) : T.editor.preview(path)) : await T.editor.open(path);
    if (!T.order.includes(f)) {
      const i = T.cur ? T.order.indexOf(T.cur) : -1; // next to what you were looking at
      T.order.splice(i + 1, 0, f);
    }
    activate(f, line, col);
  } catch (e) {
    if (/binary file|too big/.test(e.message)) return PREVIEW.has(extOf(path)) ? openFile(path, 0, 0, "preview") : openWith(path); // not text after all
    toast("Could not open it: " + e.message);
  }
}

// openWithMenu lists what can open a file, and what always should.
function openWithMenu(path, line, col) {
  const ext = extOf(path), now = openerFor(path);
  const ways = ["mark", ...(PREVIEW.has(ext) || isMarkdown(path) ? ["preview"] : []), ...P.apps.filter((a) => a.kind !== "browser" || /^(html?|svg|pdf|xml)$/.test(ext)).map((a) => a.id)];
  return [
    ...ways.map((id) => ({ label: esc(appName(id)), on: id === now, run: () => openFile(path, line, col, id) })),
    "-",
    { label: "Default app in Windows", on: now === "system", run: () => openWith(path, "system") },
    { label: "Choose another app…", run: () => openWith(path, "choose") },
    "-",
    { label: `Always open .${esc(ext)} with`, sub: [
      { label: "Automatic", on: !P.openers[ext], run: () => always(ext, "") },
      ...[...ways, "system"].map((id) => ({ label: esc(appName(id)), on: P.openers[ext] === id, run: () => always(ext, id) })),
    ] },
  ];
}
function always(ext, id) {
  const openers = { ...P.openers };
  if (id) openers[ext] = id; else delete openers[ext];
  savePrefs({ openers }).then(() => toast(id ? `.${ext} files open with ${appName(id)}.` : `.${ext} files open as before.`, true)).catch((e) => toast(e.message));
}
const linkMenu = (uri) => [
  { label: "Open link", run: () => openLink(uri) },
  { label: "Open link with", sub: [{ label: "Default browser", on: P.browser === "system", run: () => openWith(uri) }, ...P.apps.filter((a) => a.kind === "browser").map((a) => ({ label: esc(a.label), on: P.browser === a.id, run: () => openWith(uri, a.id) }))] },
  { label: "Copy link", run: () => copy(uri) },
];
function fileMenu(f, x, y) {
  menu(x, y, [
    { label: "Open with", sub: () => openWithMenu(f.path) },
    { label: "Show in File Explorer", run: () => revealPath(f.path) },
    "-",
    { label: "Copy path", run: () => copy(f.path) },
    { label: "Copy relative path", run: () => copy(relPath(f.path)) },
    { label: "New terminal in its folder", run: () => newTab({ cwd: dirOf(f.path) }) },
    "-",
    { label: "Close", hint: "Ctrl+Shift+W", run: () => closeItem(f) },
    { label: "Close the other files", run: () => T.order.filter((it) => it.kind === "file" && it !== f).forEach(closeItem) },
  ]);
}

function renderTabs() {
  const list = q(".tv-vtabs");
  if (!list || T.renaming || T.dragging) return;
  const f = T.filter.toLowerCase();
  renderFileTabs();
  list.innerHTML = T.order.filter((it) => it.kind !== "file" && it.id).filter((it) => {
    const text = it.kind === "file" ? it.path : it.info.title + " " + it.info.cwd;
    return !f || text.toLowerCase().includes(f);
  }).map((it) => {
    const on = it === T.cur;
    if (it.kind === "file") {
      const dirty = T.editor.dirty(it);
      return `<div class="tv-vtab file${on ? " on" : ""}" data-item="${esc(it.id)}" role="tab" aria-selected="${on}" title="${esc(it.path)}">
        <span class="tv-ico f">${fileIcon(base(it.path))}</span>
        <span class="tv-vt"><span class="tv-vn">${esc(base(it.path))}</span><span class="tv-vp">${esc(tilde(dirOf(it.path)))}</span></span>
        <span class="tv-x${dirty ? " dirty" : ""}" data-close="${esc(it.id)}" aria-label="Close">${dirty ? li("dot", 13) : li("x", 13, 2)}</span></div>`;
    }
    const inf = it.info, claude = inf.kind === "claude";
    const state = inf.state === "exited" ? `<span class="tv-st off" title="ended"></span>` : it.attn ? `<span class="tv-st attn" title="It calls for you"></span>` : inf.state === "running" ? `<span class="tv-st run" title="running"></span>` : "";
    const wa = inf.remote === "whatsapp" ? `<span class="tv-wa" title="WhatsApp follows this session">wa</span>` : "";
    const color = TAB_COLORS[inf.color] || "";
    return `<div class="tv-vtab${on ? " on" : ""}${color ? " colored" : ""}" data-item="t:${it.id}" role="tab" aria-selected="${on}"${color ? ` style="--tc:${color}"` : ""}>
      <span class="tv-ico${claude ? " cl" : ""}">${claude ? li("claude", 16, 2.2) : li("terminal", 15, 2)}</span>
      <span class="tv-vt"><span class="tv-vn">${inf.pinned ? `<span class="tv-pin" title="Pinned">${li("pin", 11, 2)}</span>` : ""}${esc(inf.title)}${wa}</span><span class="tv-vp">${esc(tilde(inf.cwd))}</span>${inf.branch ? `<span class="tv-vb">${li("branch", 11, 2)}${esc(inf.branch)}</span>` : ""}</span>
      <span class="tv-prog" hidden></span>${state}<span class="tv-acts"><span class="tv-more" data-tmenu="t:${it.id}" aria-label="More options">${li("more", 15, 2.2)}</span><span class="tv-x" data-close="t:${it.id}" aria-label="Close">${li("x", 13, 2)}</span></span></div>`;
  }).join("");
  for (const t of T.tabs) if (t.progress) drawProgress(t);
  const calls = T.tabs.some((t) => t.attn);
  q('[data-t="panel-tabs"]').classList.toggle("attn", calls && T.panel !== "tabs");
}

// renderFileTabs draws the open files as tabs across the top (as code editors
// do), after one for the terminal, to go back to it; hidden with no files open.
function renderFileTabs() {
  const bar = q(".tv-ftabs");
  if (!bar) return;
  const files = T.order.filter((it) => it.kind === "file");
  const n = q(".tv-sw-n");
  n.hidden = !files.length; n.textContent = files.length;
  const t = T.active, onTerm = T.cur && T.cur.kind === "term";
  // With files open the bar shows over both, the terminal first among them,
  // so a click goes from one to the other.
  bar.hidden = !files.length;
  if (bar.hidden) { refit(); return; }
  const term = t ? `<div class="ft term${onTerm ? " on" : ""}" data-item="t:${t.id}" title="Back to the terminal (Ctrl+\`)">
      <span class="ft-i">${t.info.kind === "claude" ? li("claude", 14, 2.2) : li("terminal", 14, 2)}</span><span class="ft-n">${esc(t.info.title)}</span></div>${files.length ? `<span class="ft-sep"></span>` : ""}` : "";
  bar.innerHTML = term + files.map((f) => {
    const on = f === T.cur, dirty = T.editor.dirty(f);
    return `<div class="ft${on ? " on" : ""}" data-item="${esc(f.id)}" title="${esc(f.path)}" role="tab" aria-selected="${on}">
      <span class="ft-i">${fileIcon(base(f.path))}</span><span class="ft-n">${esc(base(f.path))}</span>${f.preview ? `<span class="ed-tag">preview</span>` : ""}
      <span class="ft-x${dirty ? " dirty" : ""}" data-close="${esc(f.id)}" aria-label="Close">${dirty ? li("dot", 13) : li("x", 12, 2)}</span></div>`;
  }).join("");
  const on = bar.querySelector(".ft.on");
  if (on) on.scrollIntoView({ block: "nearest", inline: "nearest" });
  refit();
}

function itemById(id) { return T.order.find((it) => (it.kind === "file" ? it.id : "t:" + it.id) === id); }

// fitHidden sizes a terminal whose pane is not shown, by showing it invisibly
// for a moment.
function fitHidden(tab) {
  const el = tab.el;
  if (el.offsetParent) return fitTab(tab);
  const was = el.style.cssText;
  el.style.display = "block"; el.style.visibility = "hidden";
  try { tab.fit.fit(); } catch (e) {}
  el.style.cssText = was;
}

function fitTab(tab) {
  if (!tab || !tab.el.offsetParent) return;
  try { tab.fit.fit(); } catch (e) {}
}
function refit() { requestAnimationFrame(() => { if (T.cur && T.cur.kind === "term") { fitTab(T.cur); anchor(T.cur); } }); }
function focusActive() { if (T.active) T.active.term.focus(); }
function focusInput() {
  if (T.renaming) return; // a tab's name is being typed
  const ta = q(".tv-in textarea");
  const slim = q(".tv-in").classList.contains("slim");
  if (ta && !ta.disabled && !slim && !q(".tv-left").hidden) ta.focus(); else focusActive();
}

// ---------- blocks ----------
// With shell integration each command is a block: a rule above it, how long it
// took next to its folder, and failed ones red on the scrollbar.
function blocks(tab) {
  const term = tab.term;
  // A screen cleared in place (CSI 2J: Claude Code on some redraws, ConPTY on a
  // repaint) leaves marks on lines that now hold something else: they hide
  // and go back on their headers, found by text, once the output settles.
  term.parser.registerCsiHandler({ final: "J" }, (params) => {
    if ((params[0] === 2 || params[0] === 3) && tab.blocks.length) settle(tab, performance.now() - 250);
    return false; // the terminal still clears
  });
  term.parser.registerOscHandler(133, (data) => {
    const [kind, code] = data.split(";");
    const last = tab.blocks[tab.blocks.length - 1];
    if (kind === "A" || kind === "D") { tab.live = false; tab.over = true; } // what comes is the shell's
    if (kind === "A") {
      const marker = term.registerMarker(0);
      if (!marker) return false;
      const b = { marker, code: null, start: 0, cwd: tab.info.cwd || "", decos: [], rule: tab.blocks.length > 0, label: "" };
      tab.blocks.push(b);
      decorate(tab, b);
      if (tab.blocks.length > 2000) tab.blocks.shift();
    } else if (kind === "B" && last) {
      last.inAt = { m: term.registerMarker(0), x: term.buffer.active.cursorX };
    } else if (kind === "C" && last) {
      tab.live = true; tab.over = tab.screen = false;
      last.text = tab.lastSent || typed(tab, last);
      tab.lastSent = "";
      last.out = term.registerMarker(0);
      last.start = performance.now();
      const h = term.buffer.active.getLine(last.marker.line);
      last.header = h ? h.translateToString(true).trim() : ""; // to find the block again after a resize
      const c = term.buffer.active.getLine(last.marker.line + 1); // and its command line under it, as folders repeat
      last.cmd = c ? c.translateToString(true).trim().slice(0, 16) : "";
      if (tab.redrawing) { tab.redrawing = false; last.redraw = true; } else tab.ran = true; // something you ran: no more redraws
    } else if (kind === "D" && last && last.redraw) {
      // Mark's own redraw is not a block: the screen starts over, without marks.
      for (const b of tab.blocks) for (const d of b.decos || []) d.dispose();
      tab.blocks = [];
    } else if (kind === "D" && last && last.code == null && last.start) {
      last.code = code === undefined ? 0 : +code;
      const secs = (performance.now() - last.start) / 1000;
      last.label = "(" + (secs < 10 ? secs.toFixed(3) + "s" : secs < 60 ? secs.toFixed(1) + "s" : Math.floor(secs / 60) + "m " + Math.round(secs % 60) + "s") + ")";
      decorate(tab, last);
      // A long or full-screen run may have moved lines (repaints, resizes): place every mark again.
      if (secs > 1) requestAnimationFrame(() => redecorate(tab));
    }
    return false;
  });
}

// typed is the command on a block's line, for one written in the terminal itself.
function typed(tab, b) {
  if (!b.inAt || !b.inAt.m || b.inAt.m.line < 0) return "";
  const buf = tab.term.buffer.active, end = buf.baseY + buf.cursorY;
  return lines(tab, b.inAt.m.line, Math.max(b.inAt.m.line, end - 1), b.inAt.x).replace(/\n>> ?/g, "\n").trim();
}
// lines reads rows from..to as text; a line that wrapped is one line.
function lines(tab, from, to, x = 0) {
  const buf = tab.term.buffer.active;
  let out = "";
  for (let y = from; y <= to; y++) {
    const l = buf.getLine(y), next = buf.getLine(y + 1);
    if (!l) break;
    out += (y > from && !l.isWrapped ? "\n" : "") + l.translateToString(!(next && next.isWrapped), y === from ? x : 0);
  }
  return out;
}
// blockAt is the block under a point of the terminal, and its output.
function blockAt(tab, clientY) {
  const scr = tab.el.querySelector(".xterm-screen").getBoundingClientRect(), buf = tab.term.buffer.active;
  const y = buf.viewportY + Math.floor((clientY - scr.top) / (scr.height / tab.term.rows));
  const i = tab.blocks.findLastIndex((b) => b.marker.line >= 0 && b.marker.line <= y), b = tab.blocks[i];
  if (!b || !b.start) return null;
  const next = tab.blocks[i + 1], from = b.out && b.out.line >= 0 ? b.out.line : -1;
  const to = next && next.marker.line >= 0 ? next.marker.line - 1 : buf.baseY + buf.cursorY;
  return { b, output: () => (from < 0 ? "" : lines(tab, from, to).trimEnd()) };
}

// decorate draws a block's marks: the rule above it, its duration after the
// folder (placed by the header line as it is now), and red on the scrollbar if
// it failed. Drawn again after a resize, when lines move and rewrap.
function decorate(tab, b) {
  const term = tab.term;
  for (const d of b.decos) d.dispose();
  b.decos = [];
  if (b.marker.isDisposed || b.marker.line < 0) return;
  if (b.rule) {
    const d = term.registerDecoration({ marker: b.marker, width: term.cols, layer: "bottom" });
    if (d) { b.decos.push(d); d.onRender((el) => el.classList.add("tv-blk")); }
  }
  if (b.label) {
    const header = term.buffer.active.getLine(b.marker.line);
    const used = header ? header.translateToString(true).length : tilde(b.cwd).length;
    if (used + b.label.length + 1 < term.cols) { // no room: no label (rather than over the path)
      const d = term.registerDecoration({ marker: b.marker, x: used + 1, width: b.label.length, layer: "top" });
      if (d) { b.decos.push(d); d.onRender((el) => { el.textContent = b.label; el.classList.add("tv-dur"); if (b.code) el.classList.add("bad"); }); }
    }
  }
  if (b.code) { const r = term.registerDecoration({ marker: b.marker, overviewRulerOptions: { color: "#ff6188", position: "full" } }); if (r) b.decos.push(r); }
}

// redecorate puts each block's marks back on its header line after a resize:
// ConPTY repaints the screen then, and lines no longer sit where their markers
// were. Headers are found again by their text, from the bottom up, in order.
function redecorate(tab) {
  const term = tab.term, buf = term.buffer.active;
  const text = (y) => { const l = buf.getLine(y); return l ? l.translateToString(true).trim() : ""; };
  let y = buf.length - 1;
  for (let i = tab.blocks.length - 1; i >= 0; i--) {
    const b = tab.blocks[i];
    let found = -1;
    if (!b.header) {
      // the prompt waiting now: its header is the line just above the cursor
      if (i !== tab.blocks.length - 1) continue;
      found = buf.baseY + buf.cursorY - 1;
      y = found - 1;
    } else for (; y >= 0; y--) if (text(y) === b.header && (!b.cmd || text(y + 1).startsWith(b.cmd))) { found = y--; break; }
    if (found < 0) { b.lost = true; continue; }
    if (b.marker.isDisposed || b.marker.line !== found) {
      const m = term.registerMarker(found - (buf.baseY + buf.cursorY));
      if (m) { b.marker.dispose(); b.marker = m; }
    }
  }
  // A block not found again loses its marks rather than showing them elsewhere.
  for (const b of tab.blocks) if (b.lost) { for (const d of b.decos) d.dispose(); b.decos = []; }
  tab.blocks = tab.blocks.filter((b) => !b.lost && !b.marker.isDisposed);
  for (const b of tab.blocks) decorate(tab, b);
}

// ---------- keys ----------
const mine = (e) => { e.preventDefault(); return false; }; // xterm leaves it alone, and so does the browser
function keyInTerminal(tab, e) {
  if (e.type !== "keydown") return true;
  const k = e.key, ctrl = e.ctrlKey, shift = e.shiftKey, alt = e.altKey, program = tuiMode(tab);
  if (alt && !ctrl && /^[1-6]$/.test(k)) return false; // Mark's views (Alt+1…6)
  if (ctrl && !alt && (k === "c" || k === "C") && (shift || tab.term.hasSelection())) {
    if (tab.term.hasSelection()) { copy(tab.term.getSelection()); tab.term.clearSelection(); }
    return mine(e);
  }
  // Ctrl+V is left to the browser: its paste event needs no clipboard
  // permission (the clipboard API would ask for one each time).
  if (ctrl && !alt && (k === "v" || k === "V")) return false;
  if (ctrl && !alt && (k === "ArrowUp" || k === "ArrowDown") && (shift || !program || P.term.keys === "mark")) { jumpBlock(tab, k === "ArrowUp" ? -1 : 1); return mine(e); }
  if (globalKey(e)) return false;
  if (ownInput(tab) && !ctrl && !alt && !shift && ["Enter", "ArrowUp", "ArrowDown", "Tab", "Backspace", "Escape"].includes(k)) {
    const ta = q(".tv-in textarea");
    if (T.mode === "mark") setMode("term");
    ta.focus();
    if (k === "Enter" || k.startsWith("Arrow")) ta.dispatchEvent(new KeyboardEvent("keydown", { key: k, bubbles: true, cancelable: true }));
    return mine(e);
  }
  if (tab.kitty) return true; // the program reads every key whole
  // A new line in the message, not the end of it: what Claude Code's own
  // terminal setup makes other terminals send.
  if (k === "Enter" && (shift || ctrl) && !alt && program && (tab.info.kind === "claude" || tab.info.claude || tab.term.modes.bracketedPasteMode)) { send(tab, enc.encode("\x1b\r")); return mine(e); }
  if (ctrl && !alt && !shift && (k === " " || k === "/")) { send(tab, enc.encode(k === " " ? "\x00" : "\x1f")); return mine(e); }
  return true;
}

// pasteInto pastes the clipboard's text. With a picture and no text, and
// Claude Code running there, it sends Alt+V instead: Claude reads the image
// from the clipboard itself (that is its image paste key on Windows).
async function pasteInto(tab) {
  let text = "";
  try { text = await navigator.clipboard.readText(); } catch (e) {}
  if (text) return pasteText(tab, text);
  if (claudeIn(tab)) send(tab, enc.encode("\x1bv"));
}
// pasteText pastes text where it does what you meant: several lines at a prompt
// go to the input, to be read and run as one; a program that would run each
// line as it arrives gets them only if you say so.
async function pasteText(tab, text) {
  text = text.replace(/\r\n?/g, "\n");
  if (text.indexOf("\n") === text.length - 1) text = text.slice(0, -1); // one line: you press Enter
  if (tab === T.active && ownInput(tab)) return toInput(text.replace(/\n$/, ""));
  const many = text.includes("\n"), n = text.replace(/\n$/, "").split("\n").length;
  if (many && (!tab.term.modes.bracketedPasteMode || tab.info.state === "prompt")) {
    if (P.term.pasteWarn) {
      const how = await ask({ title: `Paste ${n} lines?`, text: "What runs here takes each line as soon as it arrives.", ok: "Paste", other: "Paste as one line" });
      if (!how) return;
      if (how === "other") text = text.trim().replace(/\s*\n\s*/g, " ");
    }
  }
  tab.term.paste(text);
}
// insert writes text in the input, where the cursor is.
function insert(text) {
  const ta = q(".tv-in textarea");
  ta.focus();
  ta.setRangeText(text, ta.selectionStart, ta.selectionEnd, "end");
  grow();
}

// ---------- files dropped on the terminal ----------
// Their path is written where you were typing. The browser does not say where a
// file comes from, so Mark keeps a copy; one from the explorer goes by its path.
async function dropped(tab, d) {
  const own = d.getData("text/x-mark-path");
  let paths = own ? [own] : [];
  if (!own && d.files.length) {
    const files = [...d.files].slice(0, 20);
    try {
      for (const f of files) {
        if (f.size > 64 << 20) { toast(`${f.name} is over 64 MB: copy its path instead (Shift+right click in the File Explorer).`); continue; }
        paths.push((await api("/api/fs/drop?name=" + encodeURIComponent(f.name), { method: "POST", body: f, headers: { "Content-Type": "application/octet-stream" } })).path);
      }
    } catch (e) { toast("Could not read what you dropped (a folder?): " + e.message); }
  }
  const text = paths.length ? paths.map((p) => quoted(tab, p)).join(" ") + " " : d.getData("text/plain");
  if (!text) return;
  if (!tuiMode(tab) || T.rich) return insert(text);
  tab.term.focus();
  pasteText(tab, text);
}
const quoted = (tab, p) => (tab.info.shell === "bash" ? (/^[\w@%+=:,./~-]+$/.test(p.replace(/\\/g, "/")) ? p.replace(/\\/g, "/") : `'${p.replace(/\\/g, "/").replace(/'/g, "'\\''")}'`) : /^[\w\\/:.~+-]+$/.test(p) ? p : `"${p}"`);

// imagePaste handles a paste that holds a picture and no text: Claude Code
// takes the picture from the clipboard itself on Alt+V, its image paste key on
// Windows, and shows it as [Image #n] in its prompt.
function imagePaste(tab, e) {
  const d = e.clipboardData;
  if (!d || d.getData("text") || ![...d.items].some((it) => it.type.startsWith("image/"))) return false;
  e.preventDefault(); e.stopPropagation();
  if (!claudeIn(tab)) { toast("Pictures paste into Claude Code: start claude in this tab first."); return true; }
  send(tab, enc.encode("\x1bv"));
  return true;
}

// Claude Code in the tab: its own tab, or started in a shell (the hook told
// Mark its session) and still running. Any running program counts as well:
// the hook may not have spoken yet, and Alt+V means nothing to most others.
const claudeIn = (tab) => !!tab && (tab.info.kind === "claude" || tab.info.state === "running");

function jumpBlock(tab, dir) {
  const top = tab.term.buffer.active.viewportY;
  const at = tab.blocks.map((b) => b.marker.line).filter((l) => l >= 0);
  const target = dir < 0 ? at.filter((l) => l < top).pop() : at.find((l) => l > top);
  if (target != null) tab.term.scrollToLine(target); else if (dir > 0) tab.term.scrollToBottom();
}

function globalKey(e) {
  if (!T.root || !T.root.offsetParent) return false;
  const k = e.key, ctrl = e.ctrlKey, shift = e.shiftKey;
  if (e.altKey) return false;
  const idx = T.order.indexOf(T.cur);
  // The program running in the terminal gets its Ctrl keys (settings).
  const theirs = P.term.keys === "program" && T.cur === T.active && tuiMode(T.active) && !!e.target.closest(".xterm");
  if (ctrl && k === ",") { e.preventDefault(); openSettings(); return true; }
  if (ctrl && shift && (k === "O" || k === "o")) { e.preventDefault(); quickOpen(); return true; }
  if (ctrl && shift && (k === "H" || k === "h")) { e.preventDefault(); quickOpen("%"); return true; }
  if (ctrl && shift && (k === "T" || k === "t")) { e.preventDefault(); newTab(); return true; }
  if (ctrl && shift && (k === "W" || k === "w")) { e.preventDefault(); closeItem(T.cur); return true; }
  if (ctrl && shift && (k === "F" || k === "f")) { e.preventDefault(); openFind(); return true; }
  if (!theirs && ctrl && !shift && (k === "p" || k === "P")) { e.preventDefault(); quickOpen(); return true; }
  if (ctrl && !shift && (k === "g" || k === "G") && tuiMode(T.active) && T.cur === T.active) { e.preventDefault(); rich(!T.rich); return true; }
  if (!theirs && ctrl && !shift && (k === "i" || k === "I") && !e.target.closest(".cm-editor")) { e.preventDefault(); if (T.cur && T.cur.kind === "file" && T.active) activate(T.active); setMode(T.mode === "mark" ? "term" : "mark"); return true; }
  if (ctrl && k === "Tab") { e.preventDefault(); const n = T.order.length; if (n) activate(T.order[(idx + (shift ? n - 1 : 1)) % n]); return true; }
  if (!theirs && ctrl && !shift && (k === "b" || k === "B") && !e.target.closest(".cm-editor")) { e.preventDefault(); if (T.side && T.panel === "files") { T.side = false; save("mark.side", false); applySide(); } else setPanel("files"); return true; }
  if (ctrl && (k === "`" || e.code === "Backquote")) { e.preventDefault(); if (T.cur && T.cur.kind === "file" && T.active) return activate(T.active), true; toggleInputFocus(); return true; }
  if (!theirs && ctrl && !shift && /^[1-9]$/.test(k) && !e.altKey) { const t = T.order[+k - 1]; if (t) { e.preventDefault(); activate(t); return true; } }
  if (ctrl && (k === "=" || k === "+" || k === "-" || k === "0")) { e.preventDefault(); zoom(k); return true; }
  return false;
}

// zoom changes the type size of the terminals and the file editor (Ctrl+= / Ctrl+- / Ctrl+0, Ctrl+wheel),
// between 9 and 26 px; the window itself never zooms.
const FONT_SIZE = 18, CODE_SIZE = 16;
// Until 2026-12 one size served both: the terminal takes one more, code one less.
if (load("mark.codeSize", 0) === 0) { const was = load("mark.fontSize", FONT_SIZE - 1); save("mark.codeSize", Math.max(9, was - 1)); save("mark.fontSize", Math.min(26, was + 1)); }
function zoom(k) {
  const by = k === "-" ? -1 : 1;
  setCodeSize(k === "0" ? CODE_SIZE : load("mark.codeSize", CODE_SIZE) + by);
  setSize(k === "0" ? FONT_SIZE : load("mark.fontSize", FONT_SIZE) + by);
}
const between = (s) => Math.min(26, Math.max(9, Math.round(s)));
function setCodeSize(s) { save("mark.codeSize", between(s)); sizeEditor(); }
function setSize(s) {
  s = between(s);
  if (s === load("mark.fontSize", FONT_SIZE)) return;
  save("mark.fontSize", s);
  sizeEditor();
  for (const t of T.tabs) t.term.options.fontSize = s;
  grow();
  refit();
  requestAnimationFrame(() => { for (const t of T.tabs) { anchor(t); redecorate(t); } });
}

const openSettings = () => settings({
  size: () => load("mark.fontSize", FONT_SIZE), setSize,
  codeSize: () => load("mark.codeSize", CODE_SIZE), setCodeSize,
  bg: () => load("mark.bg", true), setBg: (on) => { save("mark.bg", on); applyBg(); },
}, toast);
function applyPrefs() {
  paint(P.term);
  for (const t of T.tabs) { const o = t.term.options; o.cursorStyle = P.term.cursorStyle; o.cursorBlink = P.term.cursorBlink; o.scrollback = P.term.scrollback; }
}

// The sizes, for the styles: the terminals' (and their input's) and the code's.
function sizeEditor() {
  document.documentElement.style.setProperty("--term-size", load("mark.fontSize", FONT_SIZE) + "px");
  document.documentElement.style.setProperty("--code-size", load("mark.codeSize", CODE_SIZE) + "px");
  if (T.editor) T.editor.view.requestMeasure();
}

// ---------- the input ----------
// One input for everything: it types into the active terminal (a command, or a
// message to Claude Code), or, in Mark mode (Ctrl+I), talks to Mark itself.
function setMode(m) {
  T.mode = m;
  renderInput();
  focusInput();
}

// tuiMode: the program in the terminal has the keyboard (Claude Code, vim, a
// question…). As in Warp, the input steps aside for it: the program gets the
// whole area, and a slim bar stays with the folder and the shortcuts. Ctrl+G
// opens the rich input (mouse, several lines) to write to the program.
function tuiMode(t) {
  if (!t) return false;
  if (t.info.kind === "claude" || t.info.reading) return true;
  if (t.drawing) return false;
  return raw(t) || t.info.state === "running" && !!(t.screen || t.given);
}

// accountChip is the tab's Claude account, always in sight. On a shell it is a
// selector (the account its next "claude" uses); a claude tab's is fixed.
function accountChip(t) {
  if (!t || !t.info) return "";
  const a = t.info.account, claude = t.info.kind === "claude";
  if (!a && !claude) return ""; // a shell that has not said (cmd, bash)
  const name = !a || a === "default" ? "default" : a;
  const tip = `This tab's Claude account${t.info.claudeDir ? ": " + esc(t.info.claudeDir) : ""}`;
  if (claude) return `<span class="tv-chip acct" title="${tip}">${li("user", 13, 1.9)}${esc(name)}</span>`;
  return `<button type="button" class="tv-chip acct${name === "default" ? " def" : ""}" data-t="acct" title="${tip}. Switch">${li("user", 13, 1.9)}${esc(name)}${li("chevd", 12, 2)}</button>`;
}

// accountMenu lists the Claude accounts (Mark's own) to give the active shell
// tab; picking one types Use-ClaudeAccount there, kept out of the history.
async function accountMenu(btn) {
  const t = T.active;
  if (!t) return;
  let list;
  try { list = (await api("/api/accounts")).accounts || []; } catch (e) { return toast("Could not read the accounts: " + e.message); }
  // The list says folders as ~/…; "" is Claude's own ~/.claude.
  const acctDir = (a) => (/^~\/\.claude \(/.test(a.dir) || a.dir === "~/.claude" ? "" : a.dir.replace(/^~/, HOME).replace(/\//g, "\\"));
  const cur = (t.info.claudeDir || "").toLowerCase();
  const r = btn.getBoundingClientRect();
  menu(r.left, 0, list.map((a) => {
    const d = acctDir(a), on = d.toLowerCase() === cur;
    return { on, label: esc(a.name), hint: esc(a.email || (a.signedIn ? "" : "signed out")), run: () => useAccount(t, a.name, d) };
  }), { above: r.top });
}
function useAccount(t, name, dir) {
  if (t.info.state === "running") return toast("Wait for what is running in this tab to finish.");
  const home = HOME.replace(/[\\/]+$/, "");
  const arg = !dir ? "''" : dir.toLowerCase().startsWith(home.toLowerCase() + "\\") ? `"$HOME${dir.slice(home.length)}"` : `'${dir.replace(/'/g, "''")}'`;
  activate(t);
  typeLine(t, `Use-ClaudeAccount ${name} ${arg}`);
}

function renderInput() {
  const f = q(".tv-in");
  if (!f) return;
  const t = T.active, claude = t && t.info.kind === "claude", mark = T.mode === "mark";
  const tui = tuiMode(t), draft = !!q(".tv-in textarea").value.trim(), slim = tui && !mark && !T.rich && !draft;
  const runs = !!t && !claude && t.info.state === "running" && !t.drawing && (tui || performance.now() - (t.runningSince || 0) > 300);
  f.classList.toggle("mark", mark);
  f.classList.toggle("slim", slim);
  q(".tv").classList.toggle("prog", !!tui); // the background rests under a program's screen
  const cwd = t ? tilde(t.info.cwd) : "";
  const kbd = (k, label, act) => `<button type="button" class="tv-key" data-t="${act}"><span>${label}</span><span class="k">Ctrl</span><span class="k">${k}</span></button>`;
  q(".tv-chips").innerHTML =
    `<span class="tv-chip" title="${esc(t ? t.info.cwd : "")}">${icon("folder", 13)}${esc(cwd || "…")}</span>` +
    (t && t.info.branch ? `<span class="tv-chip br" title="Git branch">${li("branch", 13, 2)}${esc(t.info.branch)}</span>` : "") +
    accountChip(t) +
    (runs ? `<span class="tv-chip run"><span class="tv-st run"></span>running</span>` : "") +
    (t && t.info.remote === "whatsapp" ? `<span class="tv-chip wa">${icon("wa", 12)} On WhatsApp</span>` : "") +
    `<span class="tv-sp"></span>` +
    (tui && !mark ? kbd("G", T.rich ? "Close input" : "Rich input", "rich") : "") +
    (true ? `<button type="button" class="tv-chip tv-mode${mark ? " on" : ""}" data-t="mode" title="Ctrl+I"><b>M</b>&nbsp; ${mark ? "Mark" : "Ctrl+I"}</button>` : "");
  const ta = q(".tv-in textarea");
  ta.placeholder = mark ? "Ask Mark something, or start with anota to save a to-do"
    : claude ? "Write to Claude with the mouse, on several lines… (Enter sends)"
    : tui ? "Write to the program… (Enter sends)"
    : runs ? "Type the next command: it runs when this one ends"
    : "Type a command, or Ctrl+I to ask Mark";
  renderQueue(t);
  ta.disabled = !mark && !!t && t.info.state === "exited";
  highlight();
  q(".tv-hint").innerHTML = mark
    ? `<span class="k">Enter</span> send to Mark <span class="k">Shift</span><span class="k">Enter</span> new line <span class="k">Esc</span> back`
    : runs && !T.rich ? `<span class="k">Enter</span> run it next <span class="k">Ctrl</span><span class="k">C</span> stop ${tui ? `<span class="k">Ctrl</span><span class="k">G</span> write to the program` : `<span class="k">Esc</span> give the program the keyboard`}`
    : tui ? `<span class="k">Enter</span> send <span class="k">Shift</span><span class="k">Enter</span> new line <span class="k">Esc</span> close`
    : `<span class="k">Enter</span> run <span class="k">Shift</span><span class="k">Enter</span> new line <span class="k">Ctrl</span><span class="k">I</span> Mark <span class="k">Esc</span> terminal`;
  refit();
}

// rich opens or closes the rich input over a running program.
function rich(on) {
  T.rich = on;
  renderInput();
  if (on) q(".tv-in textarea").focus(); else focusActive();
}

function toggleInputFocus() {
  const ta = q(".tv-in textarea");
  const t = T.active;
  if (document.activeElement === ta) return t && !tuiMode(t) ? give(t) : focusActive();
  if (t && t.given) { t.given = false; showCursor(t); renderInput(); }
  ta.focus();
}

function grow() {
  const ta = q(".tv-in textarea");
  ta.style.height = "auto";
  ta.style.height = Math.min(ta.scrollHeight, 260) + "px";
  highlight();
}

// highlight colors the command line as you type, as Warp does: the command in
// green when the shell knows it (red when it doesn't), flags dim, strings green.
const known = new Map(); // name -> true | false | "?" (asking)
let knownTimer;
function highlight() {
  const ta = q(".tv-in textarea"), hl = q(".tv-hl");
  const t = T.active, shell = T.mode === "term" && t && t.info.kind !== "claude" && !(T.rich && tuiMode(t));
  q(".tv-edit").classList.toggle("hl", !!shell);
  if (!shell) { hl.textContent = ""; return; }
  const text = ta.value;
  let html = "", expectCmd = true, ask = [];
  const re = /("[^"]*"?|'[^']*'?)|(\s+)|(\|\||&&|[|;&])|([^\s|;&"']+)/g;
  let m;
  while ((m = re.exec(text))) {
    const [tok, str, ws, op, word] = m;
    if (ws) { html += esc(ws); if (ws.includes("\n")) expectCmd = true; continue; }
    if (op) { html += `<span class="hl-op">${esc(op)}</span>`; expectCmd = true; continue; }
    if (str) { html += `<span class="hl-str">${esc(str)}</span>`; expectCmd = false; continue; }
    if (expectCmd) {
      expectCmd = false;
      const k = known.get(word);
      if (k === undefined) { known.set(word, "?"); ask.push(word); }
      html += `<span class="${k === true ? "hl-cmd" : k === false ? "hl-bad" : "hl-cmd0"}">${esc(word)}</span>`;
      continue;
    }
    html += word.startsWith("-") ? `<span class="hl-flag">${esc(word)}</span>` : esc(word);
  }
  const rest = suggestion();
  hl.innerHTML = html + (rest ? `<span class="hl-ghost">${esc(rest)}</span><span class="hl-tab">tab</span>` : "") + "\n";
  hl.scrollTop = ta.scrollTop;
  if (ask.length) {
    clearTimeout(knownTimer);
    knownTimer = setTimeout(async () => {
      const names = [...known].filter(([, v]) => v === "?").map(([k]) => k);
      if (!names.length) return;
      const r = await api("/api/term/known?names=" + encodeURIComponent(names.join(","))).catch(() => null);
      if (!r) { names.forEach((n) => known.delete(n)); return; }
      for (const [k, v] of Object.entries(r)) known.set(k, v);
      highlight();
    }, 120);
  }
}

// ---------- suggestions as you type (Warp's) ----------
// The newest command you ran that starts with what you typed, from Mark's own
// history and PowerShell's (PSReadLine); the rest shows grey after the caret.
// Tab or → at the end takes it.
let shellHist = [];
function loadShellHistory() { api("/api/term/history").then((r) => { shellHist = r.lines || []; }).catch(() => {}); }
function suggestion() {
  const ta = q(".tv-in textarea"), text = ta.value;
  if (!text.trim() || text.includes("\n") || ta.selectionStart !== text.length || ta.selectionEnd !== text.length) return "";
  for (const list of [T.hist.shell, shellHist]) {
    for (let i = list.length - 1; i >= 0; i--) {
      const h = list[i];
      if (h.length > text.length && h.startsWith(text)) return h.slice(text.length);
    }
  }
  return "";
}
function takeSuggestion() {
  const rest = suggestion();
  if (!rest) return false;
  const ta = q(".tv-in textarea");
  ta.value += rest;
  ta.selectionStart = ta.selectionEnd = ta.value.length;
  grow();
  return true;
}

function pushHist(kind, text) {
  const h = T.hist[kind].filter((x) => x !== text);
  h.push(text);
  T.hist[kind] = h.slice(-300);
  save("mark.hist." + kind, T.hist[kind]);
}

async function submit() {
  const t = T.active, ta = q(".tv-in textarea");
  const text = ta.value;
  if (T.mode === "mark") {
    if (!text.trim()) return;
    pushHist("mark", text);
    ta.value = ""; grow(); T.histPos = null;
    return askMark(text.trim());
  }
  if (!t) return;
  const wait = busy(t);
  if (!text.trim()) { if (!wait) send(t, enc.encode("\r")); return; }
  pushHist(t.info.kind === "claude" ? "claude" : "shell", text);
  T.histPos = null;
  ta.value = ""; grow();
  if (T.rich || t.info.kind === "claude" || raw(t)) { // to the program
    t.sending = Promise.resolve(t.sending).then(() => post(`/api/term/${t.id}/input`, { text, submit: true })).catch((e) => toast(e.message)); // in order
    await t.sending;
    t.term.scrollToBottom();
    if (T.rich) rich(false); // back to the program
    return;
  }
  if (!wait) return run(t, text);
  t.ran = true;
  t.queue.push(text);
  handOver(t); // draws it in line; a program that was waiting for you gets the keyboard
}

function inputKey(e) {
  const ta = e.target, t = T.active;
  if (globalKey(e)) return;
  if (e.key === "Enter" && !e.shiftKey && !e.isComposing) { e.preventDefault(); submit(); return; }
  if (e.key === "Escape") { e.preventDefault(); if (T.mode === "mark") setMode("term"); else if (T.rich) rich(false); else if (t && t.info.state === "running") give(t); else focusActive(); return; }
  if (!t || T.mode === "mark") return histKey(e, "mark");
  if (e.ctrlKey && !e.shiftKey && !e.altKey && e.key.toLowerCase() === "r" && t.info.kind !== "claude") { e.preventDefault(); return quickOpen("", "history"); }
  const waits = busy(t);
  if (waits && e.ctrlKey && !e.shiftKey && !e.altKey && e.key.toLowerCase() === "c" && ta.selectionStart === ta.selectionEnd && !window.getSelection().toString().trim()) { e.preventDefault(); return interrupt(t); }
  if (ta.value && e.ctrlKey && !e.shiftKey && e.key.toLowerCase() === "c" && ta.selectionStart === ta.selectionEnd) { e.preventDefault(); ta.value = ""; T.histPos = null; return grow(); } // drops the line, as a shell does
  // Empty: keys a TUI needs (menus, interrupt) go straight to the terminal.
  if (!ta.value) {
    const raw = e.ctrlKey && (e.key === "c" || e.key === "C") && !window.getSelection().toString().trim() ? "\x03"
      : e.ctrlKey && (e.key === "d" || e.key === "D") ? "\x04"
      : e.ctrlKey && !e.shiftKey && (e.key === "l" || e.key === "L") ? "\x0c"
      : e.key === "Tab" && !e.shiftKey ? "\t" : e.key === "Tab" ? "\x1b[Z" : null;
    if (raw && waits && e.key === "Tab") return e.preventDefault();
    if (raw) { e.preventDefault(); send(t, enc.encode(raw)); return; }
  }
  // Tab or → at the end takes the grey suggestion.
  if ((e.key === "Tab" && !e.shiftKey || e.key === "ArrowRight" && !e.shiftKey && !e.ctrlKey) && t.info.kind !== "claude" && takeSuggestion()) { e.preventDefault(); return; }
  // Tab with text in a shell: hand the line to the shell's own completion.
  if (e.key === "Tab" && ta.value && t.info.kind !== "claude") {
    e.preventDefault();
    if (waits) return; // no prompt to complete it
    t.line = true; showCursor(t); // it goes on there, on the shell's own line
    send(t, enc.encode(ta.value + "\t"));
    ta.value = ""; grow(); focusActive();
    return;
  }
  histKey(e, t.info.kind === "claude" ? "claude" : "shell");
}

function histKey(e, kind) {
  const ta = e.target;
  if ((e.key !== "ArrowUp" && e.key !== "ArrowDown") || e.shiftKey) return;
  const before = ta.value.slice(0, ta.selectionStart), after = ta.value.slice(ta.selectionEnd);
  if (e.key === "ArrowUp" && before.includes("\n")) return;
  if (e.key === "ArrowDown" && after.includes("\n")) return;
  const h = T.hist[kind];
  if (!h.length) return;
  e.preventDefault();
  if (T.histPos == null) { T.histPos = h.length; T.histDraft = ta.value; }
  T.histPos = Math.max(0, Math.min(h.length, T.histPos + (e.key === "ArrowUp" ? -1 : 1)));
  ta.value = T.histPos === h.length ? T.histDraft || "" : h[T.histPos];
  grow();
  ta.selectionStart = ta.selectionEnd = ta.value.length;
}

// ---------- Mark from the input ----------
let markPoll = null;
async function askMark(text) {
  q(".tv-mark").hidden = false;
  clearInterval(markPoll);
  if (text.startsWith("/")) { // commands answer right here
    const r = await post("/api/command", { text }).catch((e) => ({ replies: ["⚠️ " + e.message] }));
    return showMark(text, (r.replies || []).join("\n\n") || "Done.", "done");
  }
  showMark(text, "", "busy");
  const sent = Date.now();
  try { await post("/api/send", { text }); } catch (e) { return showMark(text, "⚠️ " + e.message, "error"); }
  markPoll = setInterval(async () => {
    const runs = await api("/api/thread?limit=6").catch(() => null);
    if (!runs) return;
    const run = runs.find((r) => new Date(r.started).getTime() >= sent - 8000 && (r.prompt || "").includes(text.slice(0, 40)));
    if (!run) {
      if (Date.now() - sent > 6000) { clearInterval(markPoll); showMark(text, "Done.", "done"); } // a note or an approval answer: no run
      return;
    }
    const done = run.status && run.status !== "running";
    showMark(text, (run.replies || []).join("\n\n"), done ? (run.status === "ok" ? "done" : "error") : "busy", (run.tools || []).length);
    if (done) clearInterval(markPoll);
  }, 1200);
}

function showMark(prompt, reply, state, tools = 0) {
  const st = state === "busy" ? `<span class="tv-mk-st busy">working${tools ? `, ${tools} ${tools === 1 ? "tool" : "tools"}` : ""}…</span>`
    : state === "error" ? `<span class="tv-mk-st bad">error</span>` : `<span class="tv-mk-st ok">done</span>`;
  q(".tv-mark").innerHTML = `<div class="tv-mk-h"><span class="tv-mk-m">M</span><span class="tv-mk-p">${esc(prompt)}</span>${st}<button class="tv-ib" data-t="markx" title="Close">${li("x", 14)}</button></div>
    ${reply ? `<div class="tv-mk-r">${esc(reply)}</div>` : ""}`;
}

// ---------- explorer ----------
function remember(p) {
  T.recent = [p, ...T.recent.filter((x) => x.toLowerCase() !== p.toLowerCase())].slice(0, 8);
  save("mark.recent", T.recent);
}

let treeSig = "";
async function refreshTree(force) {
  if (!T.root || !T.root.offsetParent || document.hidden || !T.browse || !T.side || T.panel !== "files") return;
  const dirs = [T.browse, ...[...T.open].filter((p) => p.startsWith(T.browse.toLowerCase()))].slice(0, 40);
  const [sigs, git] = await Promise.all([
    Promise.all(dirs.map((d) => api("/api/fs/list?path=" + encodeURIComponent(d)).then((r) => d + ":" + r.entries.map((e) => e.name).join("/")).catch(() => d))),
    api("/api/fs/git?path=" + encodeURIComponent(T.browse)).catch(() => ({ repo: "", files: {} })),
  ]);
  const sig = sigs.join("|") + "#" + JSON.stringify(git.files);
  if (force || (treeSig && sig !== treeSig)) {
    T.git = lowerGit(git);
    const tree = q(".tv-tree"), top = tree.scrollTop;
    tree.innerHTML = await treeHTML(T.browse, 0);
    tree.scrollTop = top;
  }
  treeSig = sig;
}

function lowerGit(g) {
  const files = {}, dirs = new Set();
  for (const [p, st] of Object.entries(g.files || {})) {
    const k = p.toLowerCase();
    files[k] = st;
    let d = k;
    while ((d = dirOf(d)) && d.length > 2 && !dirs.has(d)) dirs.add(d);
  }
  return { repo: g.repo, files, dirs };
}

async function browse(dir) {
  if (!dir) return;
  treeSig = "";
  T.browse = dir;
  closeHits();
  const rn = q(".tv-rootname");
  rn.textContent = base(dir) || dir; rn.title = dir;
  T.git = lowerGit(await api("/api/fs/git?path=" + encodeURIComponent(dir)).catch(() => ({ files: {} })));
  q(".tv-tree").innerHTML = await treeHTML(dir, 0);
}

const GIT_LABEL = { M: "M", A: "A", U: "U", D: "D", R: "R" };
async function treeHTML(dir, depth) {
  let r;
  try { r = await api("/api/fs/list?path=" + encodeURIComponent(dir)); }
  catch (e) { return `<div class="tv-row dim" style="--d:${depth}">${esc(e.message)}</div>`; }
  const parts = [];
  for (const en of r.entries.slice(0, 800)) { // folders first, by name (the server sorts)
    const p = join(r.path, en.name), key = p.toLowerCase(), open = en.dir && T.open.has(key);
    const ignored = en.name === "node_modules" || en.name === ".git" || en.name === "dist" || en.name === ".env";
    const st = !en.dir && T.git.files ? T.git.files[key] : "";
    const changed = en.dir && T.git.dirs && T.git.dirs.has(key);
    const cls = `tv-row${T.sel && T.sel.toLowerCase() === key ? " tv-sel" : ""}${en.dir ? " dir" : ""}${ignored ? " hid" : ""}${st ? " g" + st : ""}${changed ? " gdir" : ""}`;
    parts.push(`<div class="${cls}" style="--d:${depth}" data-path="${esc(p)}" data-dir="${en.dir ? 1 : ""}" draggable="true" role="treeitem" title="${esc(p)}">
      <span class="tv-tw">${en.dir ? `<span class="chev${open ? " open" : ""}">${li("chevr", 14)}</span>` : ""}</span>${en.dir ? `<span class="fi">${li("folder", 15)}</span>` : fileIcon(en.name)}<span class="tv-fn">${esc(en.name)}</span>
      ${en.dir ? `<span class="tv-ra"><span data-cd="${esc(p)}" title="cd here in the terminal">cd</span><span data-here="${esc(p)}" title="New terminal here">+</span></span>` : ""}
      ${st ? `<span class="tv-gs">${GIT_LABEL[st] || st}</span>` : changed ? `<span class="tv-gd"></span>` : ""}</div>`);
    if (open) parts.push(`<div class="tv-kids" style="--d:${depth}">${await treeHTML(p, depth + 1)}</div>`);
  }
  if (r.entries.length > 800) parts.push(`<div class="tv-row dim" style="--d:${depth}">… ${r.entries.length - 800} more</div>`);
  if (!r.entries.length) parts.push(`<div class="tv-row dim" style="--d:${depth}">empty</div>`);
  return parts.join("");
}

// cd moves the active terminal to dir when it is at the prompt (as a short
// "cd", relative when it can be); otherwise it opens a new terminal there.
function cd(dir) {
  const t = T.active;
  if (!t || t.info.kind === "claude" || t.info.state === "running" || t.info.state === "exited") return newTab({ cwd: dir });
  const sh = t.info.shell, cwd = t.info.cwd || "";
  let target = dir;
  if (cwd && dir.toLowerCase().startsWith(cwd.toLowerCase() + "\\")) target = dir.slice(cwd.length + 1);
  else if (cwd && dirOf(cwd).toLowerCase() === dir.toLowerCase()) target = "..";
  let cmd;
  if (sh === "cmd") cmd = `cd /d "${target}"`;
  else if (sh === "bash") cmd = `cd '${target.replace(/^([A-Za-z]):/, (m, d) => "/" + d.toLowerCase()).replace(/\\/g, "/").replace(/'/g, "'\\''")}'`;
  else cmd = /^[\w.\\-]+$/.test(target) ? `cd ${target}` : `cd '${target.replace(/'/g, "''")}'`;
  activate(t);
  typeLine(t, cmd);
}

async function toggleRow(row) {
  const p = row.dataset.path, key = p.toLowerCase();
  if (T.open.has(key)) T.open.delete(key); else T.open.add(key);
  save("mark.tree.open", [...T.open].slice(-300));
  const depth = +getComputedStyle(row).getPropertyValue("--d") || 0;
  const next = row.nextElementSibling;
  const chev = row.querySelector(".chev");
  if (next && next.classList.contains("tv-kids")) { next.remove(); chev && chev.classList.remove("open"); return; }
  chev && chev.classList.add("open");
  const kids = document.createElement("div");
  kids.className = "tv-kids";
  kids.style.setProperty("--d", depth);
  kids.innerHTML = await treeHTML(p, depth + 1);
  row.after(kids);
}

// create puts a name box in the tree, like VS Code: in the folder you last
// clicked (or the one holding the file you clicked), else at the top. Enter
// makes it, Esc or clicking away drops it.
async function create(dir) {
  if (!T.browse) return;
  q(".tv-newrow")?.remove();
  closeHits();
  let where = T.browse, depth = 0, host = q(".tv-tree");
  let row = T.sel ? [...T.root.querySelectorAll(".tv-tree .tv-row[data-path]")].find((r) => r.dataset.path === T.sel) : null;
  if (row && !row.dataset.dir) row = row.parentElement.classList.contains("tv-kids") ? row.parentElement.previousElementSibling : null;
  if (row && row.dataset.dir) {
    if (!(row.nextElementSibling && row.nextElementSibling.classList.contains("tv-kids"))) await toggleRow(row);
    where = row.dataset.path;
    depth = (+getComputedStyle(row).getPropertyValue("--d") || 0) + 1;
    host = row.nextElementSibling;
  }
  const el = document.createElement("div");
  el.className = "tv-row tv-newrow";
  el.style.setProperty("--d", depth);
  el.innerHTML = `<span class="tv-tw"></span><span class="fi">${li(dir ? "folder" : "file", 15)}</span><input spellcheck="false" aria-label="${dir ? "Folder name" : "File name"}">`;
  // VS Code puts it after the folders when it is a file, first when a folder.
  const firstFile = dir ? null : [...host.children].find((c) => c.classList.contains("tv-row") && !c.dataset.dir);
  host.insertBefore(el, dir ? host.firstChild : firstFile || null);
  el.scrollIntoView({ block: "nearest" });
  const inp = el.querySelector("input");
  inp.focus();
  let done = false;
  const drop = () => { done = true; el.remove(); };
  inp.addEventListener("keydown", async (e) => {
    e.stopPropagation();
    if (e.key === "Escape") { e.preventDefault(); drop(); return; }
    if (e.key !== "Enter") { el.classList.remove("bad"); return; }
    e.preventDefault();
    const name = inp.value.trim();
    if (!name) return drop();
    try {
      const r = await post("/api/fs/create", { path: join(where, name.replace(/\//g, "\\")), dir });
      done = true;
      T.sel = r.path;
      await refreshTree(true);
      if (!dir) openFile(r.path);
    } catch (err) { el.classList.add("bad"); toast(err.message); }
  });
  inp.addEventListener("blur", () => setTimeout(() => { if (!done && document.activeElement !== inp) drop(); }, 150));
}

// ---------- explorer search ----------
// A name finds files under the explorer's folder (fuzzy, like Ctrl+P); a path
// goes to it. The results take the tree's place until the box is emptied.
let hitTimer, hitSel = 0, hitList = [];
const looksLikePath = (t) => /^(~|[A-Za-z]:|\.{1,2}[\\/]|[\\/])/.test(t);
function showHits(on) {
  q(".tv-hits").hidden = !on;
  q(".tv-tree").hidden = on;
}
function closeHits() {
  if (!q(".tv-hits")) return;
  clearTimeout(hitTimer);
  hitList = [];
  showHits(false);
  const inp = q(".tv-fsearch input");
  if (inp && document.activeElement !== inp) inp.value = "";
}
function searchFiles(text) {
  clearTimeout(hitTimer);
  text = text.trim();
  if (!text || looksLikePath(text)) { hitList = []; showHits(false); return; }
  hitTimer = setTimeout(async () => {
    const r = await api(`/api/fs/find?root=${encodeURIComponent(T.browse || HOME)}&q=${encodeURIComponent(text)}`).catch(() => null);
    if (!r || q(".tv-fsearch input").value.trim() !== text) return;
    hitList = r.hits; hitSel = 0;
    renderHits();
  }, 90);
}
function renderHits() {
  const h = q(".tv-hits");
  showHits(true);
  h.innerHTML = hitList.length ? hitList.map((x, i) => {
    const slash = x.rel.lastIndexOf("/");
    return `<div class="tv-row tv-hit${i === hitSel ? " on" : ""}" style="--d:0" data-hit="${i}" title="${esc(x.path)}" role="option"><span class="tv-tw"></span>${fileIcon()}<span class="tv-fn">${esc(x.rel.slice(slash + 1))}</span><span class="tv-hd">${esc(slash > 0 ? x.rel.slice(0, slash) : "")}</span></div>`;
  }).join("") : `<div class="tv-row dim" style="--d:0">No matches</div>`;
  h.querySelector(".tv-hit.on")?.scrollIntoView({ block: "nearest" });
}
function pickHit(i) {
  const x = hitList[i];
  q(".tv-fsearch input").value = "";
  closeHits();
  if (x) openFile(x.path);
}
async function searchKey(e) {
  const inp = e.target, text = inp.value.trim();
  if (e.key === "Escape") { e.preventDefault(); inp.value = ""; closeHits(); focusInput(); return; }
  if ((e.key === "ArrowDown" || e.key === "ArrowUp") && hitList.length) {
    e.preventDefault();
    hitSel = Math.max(0, Math.min(hitList.length - 1, hitSel + (e.key === "ArrowDown" ? 1 : -1)));
    renderHits();
    return;
  }
  if (e.key !== "Enter" || !text) return;
  e.preventDefault();
  if (!looksLikePath(text)) return pickHit(hitSel);
  const p = text.startsWith("~") ? HOME + text.slice(1) : text;
  const r = await api(`/api/fs/resolve?cwd=${encodeURIComponent(T.browse || HOME)}&path=${encodeURIComponent(p)}`).catch(() => ({ exists: false }));
  if (!r.exists) return toast("Does not exist: " + text);
  inp.value = "";
  if (!r.dir) { closeHits(); return openFile(r.path); }
  if (e.ctrlKey) cd(r.path); else { T.follow = false; browse(r.path); }
}

// ---------- explorer: rename, delete, reveal ----------
const rowOf = (p) => [...T.root.querySelectorAll(".tv-tree .tv-row[data-path]")].find((r) => r.dataset.path === p);
const under = (p, root) => p.toLowerCase() === root.toLowerCase() || p.toLowerCase().startsWith(root.toLowerCase().replace(/[\\/]+$/, "") + "\\");
const openUnder = (p) => T.order.filter((it) => it.kind === "file" && under(it.path, p));
function relPath(p) {
  const root = (T.browse || "").replace(/[\\/]+$/, "");
  return root && under(p, root) && p.length > root.length ? p.slice(root.length + 1) : base(p);
}
function select(p) {
  T.sel = p;
  T.root.querySelectorAll(".tv-row.tv-sel").forEach((r) => r.classList.remove("tv-sel"));
  const row = rowOf(p);
  if (row) row.classList.add("tv-sel");
}

// rename turns the row's name into a box, like VS Code's F2: the name without
// its extension comes selected.
function renameRow(p) {
  const row = rowOf(p);
  if (!row) return;
  const fn = row.querySelector(".tv-fn");
  const old = base(p);
  const inp = document.createElement("input");
  inp.className = "tv-rn";
  inp.value = old;
  inp.spellcheck = false;
  fn.replaceWith(inp);
  row.classList.add("renaming");
  inp.focus();
  const dot = row.dataset.dir ? -1 : old.lastIndexOf(".");
  inp.setSelectionRange(0, dot > 0 ? dot : old.length);
  let done = false;
  const end = () => { done = true; inp.replaceWith(fn); row.classList.remove("renaming"); };
  inp.addEventListener("click", (e) => e.stopPropagation());
  inp.addEventListener("keydown", async (e) => {
    e.stopPropagation();
    if (e.key === "Escape") { e.preventDefault(); end(); q(".tv-tree").focus(); return; }
    if (e.key !== "Enter") { inp.classList.remove("bad"); return; }
    e.preventDefault();
    const name = inp.value.trim();
    if (!name || name === old) { end(); return; }
    const open = openUnder(p);
    if (open.some((f) => T.editor.dirty(f))) { inp.classList.add("bad"); return toast("Save or close what you have unsaved in there first."); }
    try {
      const r = await post("/api/fs/rename", { path: p, name });
      done = true;
      const reopen = open.filter((f) => f === T.cur).map((f) => r.path + f.path.slice(p.length));
      open.forEach((f) => closeItem(f));
      if (T.open.delete(p.toLowerCase())) T.open.add(r.path.toLowerCase());
      T.sel = r.path;
      await refreshTree(true);
      reopen.forEach((x) => openFile(x));
    } catch (err) { inp.classList.add("bad"); toast(err.message); }
  });
  inp.addEventListener("blur", () => setTimeout(() => { if (!done && document.activeElement !== inp) end(); }, 150));
}

// remove moves it to the Recycle Bin after a one-click confirmation next to
// where you asked, and closes it in the editor.
function removeAsk(p, x, y) {
  const isDir = !!(rowOf(p) && rowOf(p).dataset.dir);
  const open = openUnder(p), dirty = open.some((f) => T.editor.dirty(f));
  menu(x, y, [
    { html: `<div class="tv-mq"><b>Delete ${esc(base(p))}${isDir ? " and everything in it" : ""}?</b><span>It goes to the Recycle Bin, where you can get it back.${dirty ? " It has unsaved changes in the editor." : ""}</span></div>` },
    "-",
    { label: `<span class="tv-danger">Move to the Recycle Bin</span>`, hint: "Enter", run: () => remove(p) },
    { label: "Cancel", hint: "Esc", run: () => q(".tv-tree").focus() },
  ], { at: 2 });
}
async function remove(p) {
  try {
    await post("/api/fs/delete", { path: p });
    for (const f of openUnder(p)) { T.editor.close(f, true); }
    if (T.sel && under(T.sel, p)) T.sel = null;
    await refreshTree(true);
    q(".tv-tree").focus();
  } catch (e) { toast(e.message); }
}

function revealPath(p) {
  const host = window.chrome && window.chrome.webview;
  if (!host) return post("/api/fs/reveal", { path: p }).catch((e) => toast(e.message));
  post("/api/fs/reveal", { path: p, check: true })
    .then((r) => host.postMessage(JSON.stringify({ reveal: r.path })))
    .catch((e) => toast(e.message));
}

function rowMenu(row, x, y) {
  const p = row.dataset.path, isDir = !!row.dataset.dir;
  select(p);
  menu(x, y, [
    ...(isDir ? [
      { label: "New file…", run: () => { select(p); create(false); } },
      { label: "New folder…", run: () => { select(p); create(true); } },
      "-",
      { label: "cd here", hint: "double click", run: () => cd(p) },
      { label: "New terminal here", run: () => newTab({ cwd: p }) },
      { label: "Claude Code here", run: () => newTab({ kind: "claude", cwd: p }) },
      ...(P.apps.some((a) => a.kind === "editor") ? [{ label: "Open folder with", sub: P.apps.filter((a) => a.kind === "editor" && !/^notepad/.test(a.id)).map((a) => ({ label: esc(a.label), run: () => openWith(p, a.id) })) }] : []),
      { label: "Open as root", run: () => { T.follow = false; browse(p); } },
    ] : [
      { label: "Open", run: () => openFile(p) },
      { label: "Open with", sub: () => openWithMenu(p) },
    ]),
    { label: "Show in File Explorer", hint: "Shift+Alt+R", run: () => revealPath(p) },
    "-",
    { label: "Copy path", hint: "Shift+Alt+C", run: () => copy(p) },
    { label: "Copy relative path", run: () => copy(relPath(p)) },
    "-",
    { label: "Rename…", hint: "F2", run: () => renameRow(p) },
    { label: `<span class="tv-danger">Delete</span>`, hint: "Del", run: () => removeAsk(p, x, y) },
  ]);
}

// Keys on the tree, like VS Code's explorer: F2, Delete, Shift+Alt+R/C, Enter.
function treeKey(e) {
  if (e.target !== q(".tv-tree") || !T.sel) return;
  const row = rowOf(T.sel);
  if (!row) return;
  const k = e.key;
  if (k === "F2") { e.preventDefault(); renameRow(T.sel); }
  else if (k === "Delete") { e.preventDefault(); const r = row.getBoundingClientRect(); removeAsk(T.sel, r.left + 40, r.bottom); }
  else if (e.shiftKey && e.altKey && (k === "R" || k === "r")) { e.preventDefault(); revealPath(T.sel); }
  else if (e.shiftKey && e.altKey && (k === "C" || k === "c")) { e.preventDefault(); copy(T.sel); }
  else if (k === "Enter") { e.preventDefault(); if (row.dataset.dir) toggleRow(row); else openFile(T.sel); }
  else if (k === "ArrowDown" || k === "ArrowUp") {
    e.preventDefault();
    const rows = [...q(".tv-tree").querySelectorAll(".tv-row[data-path]")];
    const i = rows.indexOf(row), next = rows[Math.max(0, Math.min(rows.length - 1, i + (k === "ArrowDown" ? 1 : -1)))];
    if (next) { select(next.dataset.path); next.scrollIntoView({ block: "nearest" }); }
  }
}

// ---------- links to files in the output ----------
// A path the output names opens where it says: read from the folder its command
// ran in, over wrapped lines, with the ways tools write a position (links.js).
function pathLinks(tab) {
  const cache = new Map(); // asked again after a while: the file may exist by now
  const there = async (path, cwd) => {
    const key = cwd + "|" + path, c = cache.get(key), now = performance.now();
    if (c && now - c.at < 10000) return c.r;
    const r = resolve(path, cwd);
    cache.set(key, { r, at: now });
    if (cache.size > 600) cache.delete(cache.keys().next().value);
    return r;
  };
  return {
    async provideLinks(y, cb) {
      const buf = tab.term.buffer.active, { text, at } = joined(buf, y - 1);
      const found = findPaths(text).filter((f) => at[f.index] && at[f.index][1] <= y && at[Math.min(f.index + f.length, at.length) - 1][1] >= y);
      if (!found.length) return cb(undefined);
      const b = tab.blocks.findLast((x) => x.marker.line >= 0 && x.marker.line < y);
      const cwds = [...new Set([b && b.cwd, tab.info.cwd, HOME].filter(Boolean))].slice(0, 2);
      const links = await Promise.all(found.map(async (f) => {
        for (const w of [...f.tries.filter((t) => t.length > f.length), f, ...f.tries.filter((t) => t.length <= f.length)]) for (const cwd of cwds) {
          const res = await there(w.path, cwd);
          if (!res.exists) continue;
          const x = { ...res, line: w.line || res.line, col: w.col || res.col }, end = at[Math.min(f.index + w.length, at.length) - 1];
          return {
            range: { start: { x: at[f.index][0], y: at[f.index][1] }, end: { x: end[0] + end[2] - 1, y: end[1] } }, text: w.path,
            decorations: { underline: true, pointerCursor: true },
            hover: () => { tab.hover = { file: x }; }, leave: () => { tab.hover = null; },
            activate: (e) => { if (linkClick(e)) openPath(x, e); },
          };
        }
        return null;
      }));
      cb(links.filter(Boolean));
    },
  };
}

// ---------- quick open (Ctrl+P) ----------
// A name finds a file (name:42 at that line); %text searches inside the files;
// Ctrl+R in the input searches the commands you ran.
let qoTimer, qoSel = 0, qoHits = [], qoMode = "", qoSeq = 0;
function quickOpen(text = "", mode = "") {
  const box = q(".tv-qo"), inp = box.querySelector("input");
  box.hidden = false; qoMode = mode; qoHits = [];
  inp.value = text;
  inp.placeholder = mode ? "Search the commands you ran…" : "Open a file by name, or type % to search inside files…";
  q(".tv-qo-root").textContent = mode ? "Enter writes it in the input" : "in " + tilde(qoRoot());
  inp.focus();
  qoSearch(text);
}
function qoRoot() { return (T.active && T.active.info.cwd) || T.browse || HOME; }
function qoClose(refocus = true) { q(".tv-qo").hidden = true; if (refocus) { if (T.cur && T.cur.kind === "file") T.editor.focus(); else focusInput(); } }
function qoSearch(text) {
  clearTimeout(qoTimer);
  const seq = ++qoSeq;
  if (qoMode) {
    const words = text.toLowerCase().split(/\s+/).filter(Boolean), seen = new Set();
    qoHits = [...shellHist, ...T.hist.shell].reverse().filter((h) => !seen.has(h) && seen.add(h) && words.every((w) => h.toLowerCase().includes(w))).slice(0, 200).map((cmd) => ({ cmd }));
    qoSel = 0;
    return qoRender();
  }
  const inside = text.startsWith("%"), what = inside ? text.slice(1) : text;
  if (inside && what.trim().length < 2) { qoHits = []; return qoRender("Type what to search for"); }
  const at = !inside && /^(.*?):(\d+)(?::(\d+))?$/.exec(what);
  qoTimer = setTimeout(async () => {
    if (inside) qoRender("Searching…");
    const r = await api(`/api/fs/${inside ? "grep" : "find"}?root=${encodeURIComponent(qoRoot())}&q=${encodeURIComponent(at ? at[1] : what)}`).catch(() => null);
    if (seq !== qoSeq) return;
    qoHits = ((r && r.hits) || []).map((h) => (at ? { ...h, line: +at[2], col: +(at[3] || 0) } : h)); qoSel = 0;
    qoRender();
  }, text ? (inside ? 220 : 90) : 0);
}
function qoRender(note) {
  const word = q(".tv-qo input").value.slice(1);
  q(".tv-qo-list").innerHTML = note ? `<div class="tv-qo-it dim">${note}</div>` : qoHits.length ? qoHits.map((h, i) => {
    const on = `<div class="tv-qo-it${i === qoSel ? " on" : ""}" data-qo="${i}">`;
    if (h.cmd) return `${on}${li("terminal", 14)}<span class="mono">${esc(h.cmd)}</span></div>`;
    const slash = h.rel.lastIndexOf("/"), name = esc(h.rel.slice(slash + 1));
    if (h.text != null) {
      const j = h.text.toLowerCase().indexOf(word.toLowerCase());
      return `${on}${fileIcon(name)}<span class="mono">${j < 0 ? esc(h.text) : esc(h.text.slice(0, j)) + "<mark>" + esc(h.text.slice(j, j + word.length)) + "</mark>" + esc(h.text.slice(j + word.length))}</span><span class="dim r">${name}:${h.line}</span></div>`;
    }
    return `${on}${fileIcon(h.rel.slice(slash + 1))}<span>${name}</span><span class="dim">${esc(slash > 0 ? h.rel.slice(0, slash) : "")}</span></div>`;
  }).join("") : `<div class="tv-qo-it dim">No matches</div>`;
  const on = q(".tv-qo-it.on");
  if (on) on.scrollIntoView({ block: "nearest" });
}
function qoPick(i) {
  const h = qoHits[i];
  if (!h) return;
  qoClose(false);
  if (!h.cmd) return openFile(h.path, h.line, h.col, h.line ? "mark" : "");
  q(".tv-in textarea").value = ""; insert(h.cmd);
}

// ---------- find ----------
const FIND = { caseSensitive: false, wholeWord: false, regex: false };
function openFind() {
  if (!T.cur || T.cur.kind !== "term") return;
  const f = q(".tv-find"), inp = f.querySelector("input"), sel = T.active.term.getSelection();
  f.hidden = false;
  if (sel && !sel.includes("\n")) inp.value = sel;
  inp.focus(); inp.select();
  if (inp.value) find(-1, true);
}
function closeFind() { q(".tv-find").hidden = true; for (const t of T.tabs) t.search.clearDecorations(); focusInput(); }
// find looks up (dir -1, from the newest) or down; still keeps the match as you type.
function find(dir, still) {
  const inp = q(".tv-find input"), s = T.active && T.active.search;
  if (!s) return;
  if (!inp.value) { s.clearDecorations(); T.active.term.clearSelection(); return findCount(null); }
  const opts = { ...FIND, incremental: !!still, decorations: { matchOverviewRuler: "#82aaff", activeMatchColorOverviewRuler: "#ffd866", matchBackground: "#4a5566", activeMatchBackground: "#75643a" } };
  let ok = true;
  try { if (FIND.regex) new RegExp(inp.value); if (dir < 0) s.findPrevious(inp.value, opts); else s.findNext(inp.value, opts); } catch (e) { ok = false; }
  inp.classList.toggle("bad", !ok);
}
function findCount(r) {
  if (q(".tv-find").hidden) return;
  q(".tv-fcount").textContent = !r ? "" : !r.resultCount ? "No matches" : r.resultIndex < 0 ? `${r.resultCount}+` : `${r.resultIndex + 1} of ${r.resultCount}`;
}

// ---------- menus ----------
function newMenu(x, y) {
  const names = { pwsh: "PowerShell 7", powershell: "Windows PowerShell", cmd: "Command Prompt", bash: "Git Bash", wsl: "WSL" };
  menu(x, y, [
    { label: `Claude Code here`, hint: "WhatsApp can follow it", run: () => newTab({ kind: "claude" }) },
    "-",
    ...T.shells.map((s) => ({ label: names[s] || s, run: () => newTab({ shell: s }) })),
    "-",
    { label: "Settings…", hint: "Ctrl+,", run: openSettings },
  ]);
}

function paneMenu(tab, e) {
  const sel = tab.term.getSelection(), at = tab.hover, blk = blockAt(tab, e.clientY);
  menu(e.clientX, e.clientY, [
    ...(at && at.uri ? [...linkMenu(at.uri), "-"] : []),
    ...(at && at.file ? [
      { label: at.file.dir ? "Open folder" : "Open file", run: () => openPath(at.file) },
      !at.file.dir && { label: "Open with", sub: () => openWithMenu(at.file.path, at.file.line, at.file.col) },
      { label: "Copy path", run: () => copy(at.file.path) },
      { label: "Show in File Explorer", run: () => revealPath(at.file.path) }, "-"] : []),
    ...(sel ? [{ label: "Copy", hint: "Ctrl+C", run: () => copy(sel) }] : []),
    { label: "Paste", hint: "Ctrl+V", run: () => pasteInto(tab) },
    ...(blk ? ["-",
      blk.b.text && { label: "Copy command", run: () => copy(blk.b.text) },
      { label: "Copy output", run: () => copy(blk.output()) },
      blk.b.text && tab.info.state === "prompt" && { label: "Write it again", hint: "in the input", run: () => { q(".tv-in textarea").value = ""; insert(blk.b.text); } }, "-"] : []),
    { label: "Find", hint: "Ctrl+Shift+F", run: openFind },
    { label: "Clear", run: () => tab.term.clear() },
    "-",
    tab.info.remote === "whatsapp"
      ? { label: "Stop following on WhatsApp", run: () => follow(tab, false) }
      : { label: "Follow on WhatsApp", hint: "I'm leaving", run: () => follow(tab, true) },
    { label: "Rename tab", run: () => rename(tab) },
    { label: "Settings…", hint: "Ctrl+,", run: openSettings },
    { label: "New terminal here", hint: "Ctrl+Shift+T", run: () => newTab({ cwd: tab.info.cwd }) },
    { label: "Claude Code here", run: () => newTab({ kind: "claude", cwd: tab.info.cwd }) },
    "-",
    { label: "Close tab", hint: "Ctrl+Shift+W", run: () => closeItem(tab) },
  ]);
}

// rename edits a tab's name in place, as Warp does: Enter keeps it, Esc
// cancels, clicking elsewhere keeps it.
// ---------- the tab menu (Warp's) ----------
const COLOR_NAME = { red: "Red", orange: "Orange", yellow: "Yellow", green: "Green", blue: "Blue", magenta: "Purple", gray: "Gray" };
const TAB_COLORS = { red: "#c4605c", orange: "#c98a4e", yellow: "#c4ad5a", green: "#6aa874", blue: "#6588c4", magenta: "#9a7cc6", gray: "#9c999d" };

function tabMenu(tab, x, y) {
  const terms = T.order.filter((it) => it.kind === "term");
  const i = T.order.indexOf(tab);
  const dots = `<span class="tv-dots"><button data-color="" title="No color">${li("none", 14, 1.8)}</button>${Object.entries(TAB_COLORS).map(([k, c]) => `<button data-color="${k}" style="background:${c}"${tab.info.color === k ? ' class="on"' : ""} title="${COLOR_NAME[k] || k}"></button>`).join("")}</span>`;
  menu(x, y, [
    { label: tab.info.pinned ? "Unpin tab" : "Pin tab", run: () => look(tab, { pinned: !tab.info.pinned }) },
    "-",
    { label: "Copy name", run: () => copy(tab.info.title) },
    { label: "Copy folder", run: () => copy(tab.info.cwd) },
    "-",
    { label: "Rename tab", hint: "double click", run: () => rename(tab) },
    { label: "Move up", run: () => moveTab(tab, -1) },
    { label: "Move down", run: () => moveTab(tab, 1) },
    "-",
    tab.info.remote === "whatsapp"
      ? { label: "Stop following on WhatsApp", run: () => follow(tab, false) }
      : { label: "Follow on WhatsApp", hint: "I'm leaving", run: () => follow(tab, true) },
    { label: "New terminal here", run: () => newTab({ cwd: tab.info.cwd }) },
    { label: "Claude Code here", run: () => newTab({ kind: "claude", cwd: tab.info.cwd }) },
    "-",
    { label: "Close tab", hint: "Ctrl+Shift+W", run: () => closeItem(tab) },
    { label: "Close the others", run: () => terms.filter((t) => t !== tab && !t.info.pinned).forEach(closeItem) },
    { label: "Close the ones below", run: () => T.order.slice(i + 1).filter((t) => t.kind === "term" && !t.info.pinned).forEach(closeItem) },
    "-",
    { html: dots, run: (e) => { const b = e.target.closest("[data-color]"); if (b) look(tab, { color: b.dataset.color }); } },
  ]);
}

// look sets a tab's color or pin; pinned tabs go to the top of the list.
function look(tab, change) {
  Object.assign(tab.info, change);
  if ("pinned" in change) sortPinned();
  renderTabs();
  post(`/api/term/${tab.id}/look`, change).catch(() => {});
}

function sortPinned() {
  const pinned = T.order.filter((it) => it.kind === "term" && it.info.pinned);
  T.order = [...pinned, ...T.order.filter((it) => !pinned.includes(it))];
  sendOrder();
}

function moveTab(tab, dir) {
  const i = T.order.indexOf(tab), j = i + dir;
  if (j < 0 || j >= T.order.length) return;
  const other = T.order[j];
  if (other.kind === "term" && !!other.info.pinned !== !!tab.info.pinned) return; // pinned ones stay on top
  [T.order[i], T.order[j]] = [T.order[j], T.order[i]];
  renderTabs();
  sendOrder();
}

// ---------- drag a tab to reorder (Warp's) ----------
// Hold a tab and move it: it follows the pointer and the others slide out of
// its way as it goes, so the gap is always where it would land. Pinned tabs
// stay on top: a tab moves only among its own kind.
function dragTabs(list) {
  list.addEventListener("mousedown", (e) => {
    const el = e.target.closest(".tv-vtab[data-item^='t:']");
    if (!el || e.button !== 0 || e.target.closest(".tv-acts,.tv-rename") || T.filter) return;
    const tab = itemById(el.dataset.item), y0 = e.clientY;
    const group = [...list.querySelectorAll(".tv-vtab[data-item^='t:']")].filter((x) => !!itemById(x.dataset.item).info.pinned === !!tab.info.pinned);
    const from = group.indexOf(el), peers = group.filter((x) => x !== el);
    let on = false, k = from;
    const step = el.offsetHeight + parseFloat(getComputedStyle(el).marginBottom || 0);
    const mids = peers.map((x) => { const r = x.getBoundingClientRect(); return r.top + r.height / 2; }); // where they sat at the start
    const move = (ev) => {
      const dy = ev.clientY - y0;
      if (!on) {
        if (Math.abs(dy) < 6) return;
        on = T.dragging = true;
        el.classList.add("dragging");
        list.classList.add("sorting");
        hoverCard(null);
      }
      el.style.transform = `translateY(${dy}px)`;
      // The dragged card's middle decides its slot among the others.
      const r = el.getBoundingClientRect(), mid = r.top + r.height / 2;
      k = mids.filter((m) => m < mid).length;
      peers.forEach((x, j) => {
        const was = j < from ? j : j + 1, now = j < k ? j : j + 1;
        x.style.transform = now === was ? "" : `translateY(${(now - was) * step}px)`;
      });
    };
    const up = () => {
      removeEventListener("mousemove", move);
      removeEventListener("mouseup", up);
      if (!on) return;
      T.dragging = false;
      T.justDragged = true; setTimeout(() => (T.justDragged = false), 0); // not a click on the tab
      list.classList.remove("sorting");
      el.classList.remove("dragging");
      for (const x of group) x.style.transform = "";
      if (k !== from) {
        T.order.splice(T.order.indexOf(tab), 1);
        const before = peers[k] ? itemById(peers[k].dataset.item) : null;
        const after = !before && peers.length ? itemById(peers[peers.length - 1].dataset.item) : null;
        T.order.splice(before ? T.order.indexOf(before) : after ? T.order.indexOf(after) + 1 : T.order.length, 0, tab);
        sendOrder();
      }
      renderTabs();
    };
    addEventListener("mousemove", move);
    addEventListener("mouseup", up);
  });
}

function sendOrder() {
  post("/api/term/order", { ids: T.order.filter((it) => it.kind === "term" && it.id).map((t) => t.id) }).catch(() => {});
}

function rename(tab) {
  if (!tab || tab.kind !== "term") return;
  const name = q(`[data-item="t:${tab.id}"] .tv-vn`);
  if (!name) return;
  T.renaming = tab.id; // the list is not redrawn under the field
  const input = document.createElement("input");
  input.className = "tv-rename";
  input.value = tab.info.title;
  input.spellcheck = false;
  name.replaceWith(input);
  input.focus(); input.select();
  let done = false;
  const finish = (keep) => {
    if (done) return;
    done = true;
    T.renaming = null;
    const v = input.value.trim();
    if (keep && v && v !== tab.info.title) {
      tab.info.title = v;
      post(`/api/term/${tab.id}/title`, { text: v }).catch(() => {});
    }
    renderTabs();
    focusInput();
  };
  input.addEventListener("keydown", (e) => {
    e.stopPropagation();
    if (e.key === "Enter") { e.preventDefault(); finish(true); }
    if (e.key === "Escape") { e.preventDefault(); finish(false); }
  });
  input.addEventListener("blur", () => finish(true));
  input.addEventListener("click", (e) => e.stopPropagation());
  input.addEventListener("dblclick", (e) => e.stopPropagation());
}

// ---------- tab hover card ----------
// Over a tab, after a moment, a card at its right says where it is and what
// runs there (Warp's): folder, name, kind, state.
let hcTimer = 0;
function hoverCard(tabEl) {
  clearTimeout(hcTimer);
  let card = document.getElementById("tv-hc");
  if (!tabEl) { if (card) card.classList.remove("on"); return; }
  hcTimer = setTimeout(() => {
    const t = itemById(tabEl.dataset.item);
    if (!t || !t.info || !tabEl.isConnected || T.renaming) return;
    const inf = t.info, claude = inf.kind === "claude";
    if (!card) { card = document.createElement("div"); card.id = "tv-hc"; card.setAttribute("role", "tooltip"); document.body.appendChild(card); }
    const state = inf.state === "running" ? `<span class="hc-st run"></span>running${t.runningSince ? " for " + Math.max(1, Math.round((performance.now() - t.runningSince) / 1000)) + " s" : ""}`
      : inf.state === "exited" ? `<span class="hc-st off"></span>ended${inf.exitCode != null ? " with code " + inf.exitCode : ""}` : "";
    card.innerHTML = `<div class="hc-p">${esc(tilde(inf.cwd))}</div>
      <div class="hc-n">${esc(inf.title)}</div>
      <div class="hc-k">${claude ? `<span class="hc-cl">${li("claude", 12, 2.4)}</span> Claude Code` : `${li("terminal", 12, 2)} ${esc(inf.shell || "terminal")}`}${inf.remote === "whatsapp" ? `<i class="sep"></i><span class="hc-wa">On WhatsApp</span>` : ""}</div>
      ${state ? `<div class="hc-s">${state}</div>` : ""}`;
    const r = tabEl.getBoundingClientRect();
    card.style.left = r.right + 10 + "px";
    card.style.top = Math.max(8, Math.min(r.top, innerHeight - card.offsetHeight - 8)) + "px";
    card.classList.add("on");
  }, 450);
}

let toastTimer;
function toast(msg, ok) {
  if (window.notify) return window.notify(msg, !ok); // Mark's own notifications
  let el = document.getElementById("tv-toast");
  if (!el) { el = document.createElement("div"); el.id = "tv-toast"; document.body.appendChild(el); }
  el.textContent = msg;
  el.classList.toggle("ok", !!ok);
  el.classList.add("on");
  clearTimeout(toastTimer);
  toastTimer = setTimeout(() => el.classList.remove("on"), 4000);
}

// ---------- wiring ----------
function wire() {
  const onClick = (e) => {
    const t = e.target.closest("[data-t],[data-tmenu],[data-item],[data-close],[data-cd],[data-here],[data-hit],[data-find],.tv-row");
    if (!t) return;
    if (t.dataset.close) { e.stopPropagation(); return closeItem(itemById(t.dataset.close)); }
    if (t.dataset.tmenu) { e.stopPropagation(); const r = t.getBoundingClientRect(); return tabMenu(itemById(t.dataset.tmenu), r.left, r.bottom + 4); }
    if (t.dataset.item && T.justDragged) return;
    if (t.dataset.item) {
      // A double click renames a tab. The browser cannot tell one itself: the
      // first click redraws the list, so the second lands on a new element.
      if (t.classList.contains("tv-vtab") && t.dataset.item.startsWith("t:")) {
        const now = Date.now(), last = T.lastTabClick;
        T.lastTabClick = { id: t.dataset.item, at: now };
        if (last && last.id === t.dataset.item && now - last.at < 400) { T.lastTabClick = null; return rename(itemById(t.dataset.item)); }
      }
      return activate(itemById(t.dataset.item));
    }
    if (t.dataset.cd) { e.stopPropagation(); return cd(t.dataset.cd); }
    if (t.dataset.here) { e.stopPropagation(); return newTab({ cwd: t.dataset.here }); }
    if (t.dataset.hit) return pickHit(+t.dataset.hit);
    if (t.classList.contains("tv-row") && t.dataset.path) {
      select(t.dataset.path);
      if (t.dataset.dir) { q(".tv-tree").focus({ preventScroll: true }); return toggleRow(t); }
      return openFile(t.dataset.path);
    }
    if (t.dataset.find) { const on = (FIND[t.dataset.find] = !FIND[t.dataset.find]); t.classList.toggle("on", on); q(".tv-find input").focus(); if (T.active) T.active.search.clearDecorations(); /* it would keep the old count */ return find(-1, true); }
    switch (t.dataset.t) {
      case "new": return newTab();
      case "newmenu": { const r = t.getBoundingClientRect(); return newMenu(r.left, r.bottom + 4); }
      case "side": T.side = !T.side; save("mark.side", T.side); return applySide();
      case "bg": save("mark.bg", !load("mark.bg", true)); return applyBg();
      // Terminal | Editor picks the left panel only; the tabs on the right pick what is shown.
      case "acct": return accountMenu(t);
      case "panel-tabs": return setPanel("tabs");
      case "panel-files": return setPanel("files");
      case "mode": return setMode(T.mode === "mark" ? "term" : "mark");
      case "rich": return rich(!T.rich);
      case "markx": clearInterval(markPoll); q(".tv-mark").hidden = true; return focusInput();
      case "newfile": return create(false);
      case "newdir": return create(true);
      case "refresh": return refreshTree(true);
      case "collapse": T.open = new Set(); save("mark.tree.open", []); return browse(T.browse);
      case "settings": return openSettings();
      case "findup": return find(-1);
      case "finddown": return find(1);
      case "findx": return closeFind();
    }
  };
  T.root.addEventListener("click", onClick);
  if (T.head) T.head.addEventListener("click", onClick);
  T.root.addEventListener("dblclick", (e) => {
    const row = e.target.closest(".tv-row.dir");
    if (row) { e.preventDefault(); return cd(row.dataset.path); }
    const tab = e.target.closest("[data-item^='t:']");
    if (tab) rename(itemById(tab.dataset.item));
  });
  const list = q(".tv-vtabs");
  dragTabs(list);
  list.addEventListener("mouseover", (e) => { const t = e.target.closest(".tv-vtab[data-item^='t:']"); if (t && !t.contains(e.relatedTarget)) hoverCard(t); });
  list.addEventListener("mouseleave", () => hoverCard(null));
  // Ctrl+wheel sizes the terminal's type (the browser would zoom the whole window).
  let wheelAt = 0;
  T.root.addEventListener("wheel", (e) => {
    if (!e.ctrlKey) return;
    e.preventDefault(); e.stopPropagation();
    if (e.target.closest(".cm-editor") || performance.now() - wheelAt < 60) return;
    wheelAt = performance.now();
    zoom(e.deltaY < 0 ? "+" : "-");
  }, { passive: false, capture: true });
  // Menus and cards are placed where they were opened: a resize closes them.
  addEventListener("resize", () => { closeMenu(false); hoverCard(null); });
  list.addEventListener("mousedown", () => hoverCard(null));
  T.root.addEventListener("auxclick", (e) => {
    const it = e.target.closest("[data-item]");
    if (it && e.button === 1) closeItem(itemById(it.dataset.item));
  });
  q(".tv-vtabs").addEventListener("contextmenu", (e) => {
    const el = e.target.closest("[data-item^='t:']");
    if (!el) return;
    e.preventDefault();
    tabMenu(itemById(el.dataset.item), e.clientX, e.clientY);
  });
  q(".tv-tree").addEventListener("contextmenu", (e) => {
    const row = e.target.closest(".tv-row[data-path]");
    if (!row) return;
    e.preventDefault();
    rowMenu(row, e.clientX, e.clientY);
  });
  q(".tv-tree").addEventListener("keydown", treeKey);
  q(".tv-ftabs").addEventListener("contextmenu", (e) => {
    const it = e.target.closest("[data-item]") && itemById(e.target.closest("[data-item]").dataset.item);
    if (!it) return;
    e.preventDefault();
    if (it.kind === "file") fileMenu(it, e.clientX, e.clientY); else tabMenu(it, e.clientX, e.clientY);
  });
  // Files: from Windows or from the explorer, onto the terminal. Anywhere else
  // a drop does nothing (the browser would leave Mark to show the file).
  q(".tv-tree").addEventListener("dragstart", (e) => { const row = e.target.closest && e.target.closest(".tv-row[data-path]"); if (row) { e.dataTransfer.setData("text/x-mark-path", row.dataset.path); e.dataTransfer.effectAllowed = "copy"; } });
  const left = q(".tv-left"), sign = q(".tv-drop");
  document.addEventListener("dragover", (e) => {
    const over = left.contains(e.target) && T.active && [...e.dataTransfer.types].some((t) => t === "Files" || t === "text/x-mark-path" || t === "text/plain");
    if (e.target.closest(".cm-editor") && !e.dataTransfer.types.includes("Files")) return;
    e.preventDefault();
    e.dataTransfer.dropEffect = over ? "copy" : "none";
    sign.hidden = !over || !e.dataTransfer.types.includes("Files") && !e.dataTransfer.types.includes("text/x-mark-path");
  });
  document.addEventListener("dragleave", (e) => { if (!e.relatedTarget) sign.hidden = true; });
  document.addEventListener("dragend", () => { sign.hidden = true; });
  document.addEventListener("drop", (e) => {
    sign.hidden = true;
    if (e.target.closest(".cm-editor") && !e.dataTransfer.types.includes("Files")) return;
    e.preventDefault();
    if (left.contains(e.target) && T.active) dropped(T.active, e.dataTransfer);
  });
  q(".tv-search input").addEventListener("input", (e) => { T.filter = e.target.value; renderTabs(); });
  const fs = q(".tv-fsearch input");
  fs.addEventListener("input", () => searchFiles(fs.value));
  fs.addEventListener("keydown", searchKey);
  const ta = q(".tv-in textarea");
  ta.addEventListener("keydown", inputKey);
  ta.addEventListener("input", () => {
    grow();
    const t = T.active;
    if (t && T.mode === "term" && !T.rich && !ta.value.trim() && tuiMode(t)) handOver(t); // nothing of yours left: the program's turn
  });
  q(".tv-queue").addEventListener("click", queueClick);
  // A picture pasted into the input goes to Claude Code, which takes it from
  // the clipboard (Alt+V) and shows it as [Image #n] in its own prompt.
  ta.addEventListener("paste", (e) => {
    if (!T.active || T.mode === "mark" || imagePaste(T.active, e)) return;
    const text = e.clipboardData.getData("text");
    if (/[\r\n]$/.test(text)) { e.preventDefault(); insert(text.replace(/\r\n?/g, "\n").replace(/\n+$/, "")); } // no empty line at the end
  });
  ta.addEventListener("click", highlight);
  ta.addEventListener("keyup", (e) => { if (e.key.startsWith("Arrow") || e.key === "Home" || e.key === "End") highlight(); });
  ta.addEventListener("blur", highlight);
  loadShellHistory();
  ta.addEventListener("scroll", () => { q(".tv-hl").scrollTop = ta.scrollTop; });
  q(".tv-in").addEventListener("submit", (e) => { e.preventDefault(); submit(); });
  q(".tv-in").addEventListener("mousedown", (e) => { if (!e.target.closest("textarea,button")) { e.preventDefault(); focusInput(); } });
  const qo = q(".tv-qo input");
  qo.addEventListener("input", () => qoSearch(qo.value));
  qo.addEventListener("keydown", (e) => {
    if (e.key === "Escape") { e.preventDefault(); qoClose(); }
    else if (e.key === "ArrowDown" || e.key === "ArrowUp") { e.preventDefault(); qoSel = Math.max(0, Math.min(qoHits.length - 1, qoSel + (e.key === "ArrowDown" ? 1 : -1))); qoRender(); }
    else if (e.key === "Enter") { e.preventDefault(); qoPick(qoSel); }
  });
  q(".tv-qo").addEventListener("mousedown", (e) => {
    const it = e.target.closest("[data-qo]");
    if (it) { e.preventDefault(); return qoPick(+it.dataset.qo); }
    if (e.target.classList.contains("tv-qo")) qoClose();
  });
  setInterval(() => refreshTree(), 4000);
  setInterval(keepShown, 5000);
  addEventListener("focus", () => refreshTree());
  const fi = q(".tv-find input");
  fi.addEventListener("input", () => find(-1, true));
  fi.addEventListener("keydown", (e) => {
    const flag = e.altKey && !e.ctrlKey && { c: "caseSensitive", w: "wholeWord", r: "regex" }[e.key.toLowerCase()];
    if (flag) { e.preventDefault(); q(`[data-find="${flag}"]`).click(); }
    else if (e.key === "Escape") { e.preventDefault(); e.stopPropagation(); closeFind(); }
    else if (e.key === "Enter") { e.preventDefault(); find(e.shiftKey ? 1 : -1); }
  });
  addEventListener("focus", () => { if (T.cur && T.cur.attn) { T.cur.attn = false; renderTabs(); } });
  new ResizeObserver(() => refit()).observe(q(".tv-stack"));
  // Lists are drawn again on every change, and views are hidden and shown: what
  // pulses or turns all follows one clock, so it goes on instead of starting over.
  document.addEventListener("animationstart", (e) => {
    for (const a of e.target.getAnimations()) if (a.effect.getComputedTiming().iterations === Infinity) a.startTime = 0;
  });
  document.addEventListener("keydown", (e) => {
    if (!T.root.offsetParent || e.target.closest(".xterm,.tv-in,.mk-ask,.mk-set,.tv-menu")) return; // those call globalKey themselves
    // In the editor only the view's own shortcuts are taken; the rest is typing.
    if (e.target.closest(".cm-editor") && !(e.ctrlKey && (/^[pP,]$/.test(e.key) || e.key === "Tab" || e.key === "`" || e.code === "Backquote" || (e.shiftKey && /^[tTwWoOhH]$/.test(e.key))))) return;
    if (globalKey(e)) { e.stopPropagation(); e.preventDefault(); }
  }, true);
  addEventListener("beforeunload", (e) => { if (T.editor.hasDirty()) { e.preventDefault(); e.returnValue = ""; } });
}

// ---------- entry ----------
async function mount(el) {
  if (T.mounted) return;
  T.mounted = true;
  T.root = el;
  document.documentElement.style.setProperty("--term-font", FONT);
  const prefs = loadPrefs(api, applyPrefs);
  paint(P.term);
  sizeEditor();
  layout();
  try { await Promise.all([document.fonts.load(`14px "Cascadia Mono"`), document.fonts.load(`14px "Mark Symbols"`, "\uf07b")]); } catch (e) {}
  await prefs;
  paint(P.term);
  let r;
  try { r = await api("/api/term"); } catch (e) { q(".tv-stack").innerHTML = `<div class="tv-off">Terminals are not available: ${esc(e.message)}</div>`; return; }
  HOME = r.home; T.shells = r.shells || [];
  T.editor.home = HOME;
  renderInput();
  T.dirs = r.dirs || [];
  for (const info of r.terms) { const tab = makeTab(); tab.ran = true; bind(tab, info); } // the page reloaded: the terminals are still there (and may hold your output)
  if (!T.tabs.length && r.saved) await restore();
  if (T.tabs.length) activate(T.tabs[T.tabs.length - 1]);
  else await newTab();
  if (T.panel === "files" && T.side) browse((T.active && T.active.info.cwd) || HOME);
}

// keepShown sends Mark what each changed terminal shows, as plain lines with
// their colors, so after a restart the tab opens again with it above. Every
// few seconds: Mark can be stopped hard (an update).
function keepShown() {
  for (const t of T.tabs) {
    if (!t.changed || !t.id || t.info.kind === "claude") continue;
    t.changed = false;
    // From the first command on: the banner the profile prints is printed again
    // when the tab reopens, so it would show twice. Nothing run yet: nothing kept.
    const first = t.blocks.find((b) => b.start && b.marker.line >= 0);
    let data = "";
    if (first) {
      const end = t.term.buffer.active.length - 1;
      try { data = t.serial.serialize({ range: { start: first.marker.line, end }, excludeAltBuffer: true, excludeModes: true }); } catch (e) { continue; }
    }
    fetch(`/api/term/${t.id}/shown`, { method: "POST", headers: { "X-Mark": "1", "Content-Type": "text/plain" }, body: data }).catch(() => {});
  }
}

// restore opens again the tabs that were open when Mark last ran, as Warp does
// on launch: shells in their folders with their earlier output above, Claude
// Code resuming its session.
async function restore() {
  const probe = makeTab();
  showMain("term");
  showPane(probe);
  await frame();
  fitTab(probe);
  const { cols, rows } = probe.term;
  probe.term.dispose(); probe.el.remove();
  const infos = await post("/api/term/restore", { cols, rows }).catch(() => []);
  for (const info of infos) { const tab = makeTab(); tab.ran = true; bind(tab, info); } // their earlier output must not be cleared by a redraw
}

function show() { if (T.mounted) { refit(); setTimeout(focusInput, 0); } }

// focusMark is Ctrl+K in this view: the one input, talking to Mark.
function focusMark() { if (!T.mounted) return; if (T.cur && T.cur.kind === "file" && T.active) activate(T.active); setMode("mark"); }

// text is what the active terminal holds, scrollback included (for tests).
function text() {
  const b = T.active && T.active.term.buffer.active;
  if (!b) return "";
  const out = [];
  for (let i = 0; i < b.length; i++) out.push(b.getLine(i).translateToString(true));
  return { lines: b.length, baseY: b.baseY, viewportY: b.viewportY, cursorY: b.cursorY, rows: T.active.term.rows, off: T.active.off, text: out.join("\n") };
}

// whatsApp is the active terminal's "take it to WhatsApp" state, for Mark's top
// bar: which tab, whether WhatsApp follows it, and whether Claude runs there.
function whatsApp() {
  const t = T.active;
  if (!t || !t.info || !t.id) return null;
  return { title: t.info.title, on: t.info.remote === "whatsapp", claude: t.info.kind === "claude" || !!t.info.claude };
}
function toggleWhatsApp() { const t = T.active; if (t) follow(t, t.info.remote !== "whatsapp"); }
// The other views draw with grain; bgOn, the switch of the animated background, also says if it moves.
// unsaved is whether loading the page again would lose something typed.
function unsaved() { const ta = T.mounted && q(".tv-in textarea"); return !!(T.editor && T.editor.hasDirty()) || !!(ta && ta.value.trim()) || T.tabs.some((t) => t.queue.length); }
window.MarkTerm = { unsaved, cursor: () => !!(T.active && T.active.cursor), grain, settings: openSettings, searchInFiles: () => quickOpen("%"), quickOpen: () => quickOpen(), bgOn: () => load("mark.bg", true), mount, show, openFile, focusMark, text, whatsApp, toggleWhatsApp, activeId: () => (T.active && T.active.id) || null, newTab: (o) => newTab(o), get tabs() { return T.tabs.map((t) => t.info); } };
