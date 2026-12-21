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
import { Editor, esc, fileIcon, ask } from "./editor.js";
import { startPrism } from "./prism.js";
import { grain } from "./grain.js";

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
  link: '<path d="M10 13a5 5 0 0 0 7.54.54l3-3a5 5 0 0 0-7.07-7.07l-1.72 1.71"/><path d="M14 11a5 5 0 0 0-7.54-.54l-3 3a5 5 0 0 0 7.07 7.07l1.71-1.71"/>',
};
const li = (n, size = 15, sw = 1.7) => `<svg class="li" viewBox="0 0 24 24" width="${size}" height="${size}" fill="none" stroke="currentColor" stroke-width="${sw}" stroke-linecap="round" stroke-linejoin="round">${LI[n]}</svg>`;
const frame = () => new Promise((r) => requestAnimationFrame(() => r()));

// Nerd Font icons (Terminal-Icons, oh-my-posh, starship) come from Mark's own
// symbols font when the PC has no Nerd Font.
const FONT = '"Cascadia Code NF","CaskaydiaCove Nerd Font","CaskaydiaMono Nerd Font","Cascadia Mono","Mark Symbols","Geist Mono",Consolas,monospace';
const THEME = {
  background: "rgba(0,0,0,0)", // the prism shows through foreground: "#e6e6e6", cursor: "#e8b86a", cursorAccent: "#161616",
  selectionBackground: "rgba(120,160,255,.28)", selectionInactiveBackground: "rgba(120,160,255,.14)",
  black: "#2a2a2a", red: "#f07178", green: "#9fd67e", yellow: "#e5c07b", blue: "#7aa7ff", magenta: "#c792ea", cyan: "#7fd4e0", white: "#d4d4d4",
  brightBlack: "#6b6b6b", brightRed: "#ff8f95", brightGreen: "#b8eb9a", brightYellow: "#f0d49a", brightBlue: "#9cc0ff", brightMagenta: "#dcb3f5", brightCyan: "#a3e6ef", brightWhite: "#ffffff",
  overviewRulerBorder: "#161616",
  scrollbarSliderBackground: "rgba(120,120,120,.25)", scrollbarSliderHoverBackground: "rgba(150,150,150,.4)", scrollbarSliderActiveBackground: "rgba(170,170,170,.5)",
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
          <button class="tv-ib" data-t="newmenu" title="Choose a shell or Claude Code">${li("sliders")}</button>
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
        <div class="tv-find" hidden><input placeholder="Find in the terminal" spellcheck="false"><button class="tv-ib" data-t="findx">×</button></div>
        <div class="tv-mark" hidden></div>
        <form class="tv-in" autocomplete="off">
          <div class="tv-chips"></div>
          <div class="tv-edit"><pre class="tv-hl" aria-hidden="true"></pre><textarea rows="1" spellcheck="false" aria-label="Type"></textarea></div>
          <div class="tv-hint"></div>
        </form>
      </div>
      <div class="tv-ed" hidden></div>
    </section>
  </div>
  <div class="tv-menu" hidden></div>
  <div class="tv-qo" hidden><div class="tv-qo-box"><input spellcheck="false" placeholder="Open a file by name…"><div class="tv-qo-list"></div><div class="tv-qo-root"></div></div></div>`;
  T.editor = new Editor(T.root.querySelector(".tv-ed"), api, {
    onChange: (closed) => { if (closed) dropItem(closed); renderTabs(); },
    onFocusTerminal: () => { if (T.active) activate(T.active); },
  });
  // The panel button and the switch go up to Mark's top bar, so hiding the
  // panel moves nothing; without one (a bare page) they stay in the panel.
  const head = document.getElementById("term-head");
  if (head) { head.appendChild(T.root.querySelector(".tv-sidetop")); T.head = head; }
  wire();
  applySide();
  T.prism = startPrism(q(".tv-bg"), { fps: 20 });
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
  const term = new Terminal({
    fontFamily: FONT, fontSize: load("mark.fontSize", FONT_SIZE), lineHeight: 1.15, letterSpacing: 0,
    theme: THEME, cursorBlink: true, cursorStyle: "bar", cursorWidth: 2, scrollback: 20000,
    allowProposedApi: true, drawBoldTextInBrightColors: false, minimumContrastRatio: 1,
    overviewRuler: { width: 6 },
    // ConPTY reflows and repaints the screen itself on a resize; xterm must not
    // reflow it too, or lines get doubled and cut (VS Code sets the same).
    windowsPty: { backend: "conpty", buildNumber: 22621 },
    rightClickSelectsWord: false, allowTransparency: true,
  });
  const fit = new FitAddon(), search = new SearchAddon(), serial = new SerializeAddon();
  term.loadAddon(fit);
  term.loadAddon(serial);
  term.loadAddon(search);
  term.loadAddon(new Unicode11Addon());
  term.unicode.activeVersion = "11";
  term.loadAddon(new WebLinksAddon((e, uri) => { e.preventDefault(); post("/api/open", { target: uri }).catch(() => {}); }));
  term.open(el);
  try { const gl = new WebglAddon(); gl.onContextLoss(() => gl.dispose()); term.loadAddon(gl); } catch (e) { /* DOM renderer */ }
  const tab = { kind: "term", id: null, info: { title: "…", cwd: "", state: "" }, term, fit, search, serial, el, ws: null, blocks: [], closed: false, retry: 0 };
  term.onData((d) => send(tab, enc.encode(d)));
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
  el.addEventListener("contextmenu", (e) => { e.preventDefault(); paneMenu(tab, e); });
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
    tab.drawnCols = tab.term.cols;
    tab.redrawing = true;
    typeLine(tab, "__MarkRedraw");
  }, 350);
}

// typeLine clears what is half typed at the prompt and runs line. The clearing
// key goes first, on its own: Esc glued to the next letter reads as Alt+letter.
function typeLine(tab, line) {
  send(tab, enc.encode(tab.info.shell === "bash" ? "\x15" : "\x1b"));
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
      if (ev.type === "hello") { tab.term.reset(); tab.blocks = []; tab.retry = 0; }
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
    if (tab.retry++ < 40) setTimeout(() => connect(tab), Math.min(250 * tab.retry, 3000));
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
    // A program that keeps running gets the keyboard, as in Warp.
    setTimeout(() => { if (tab === T.active && tab.info.state === "running") { const had = document.activeElement === q(".tv-in textarea") && !q(".tv-in textarea").value; renderInput(); if (had && !T.rich && T.mode !== "mark") focusActive(); } }, 320);
  }
  if (info.state === "prompt" && before.state === "running" && tab === T.active) {
    T.rich = false;
    setTimeout(() => { if (T.mode !== "mark") q(".tv-in textarea").focus(); }, 0);
  }
  if (type === "exit" && before.state !== "exited") {
    tab.term.write(`\r\n\x1b[2m[process ended with code ${info.exitCode}, Ctrl+Shift+W closes the tab]\x1b[0m\r\n`);
  }
  if (info.cwd && info.cwd !== before.cwd) {
    remember(info.cwd);
    if (tab === T.active) { save("mark.lastCwd", info.cwd); if (T.follow && T.panel === "files" && T.side) browse(info.cwd); }
  }
  renderTabs();
  if (tab === T.active) renderInput();
}

function follow(tab, on) {
  if (!tab) return;
  post(`/api/term/${tab.id}/follow`, { on }).then(() => toast(on ? "I wrote to you on WhatsApp: follow this terminal there." : "WhatsApp let go of the terminal.", true)).catch((e) => toast(e.message));
}

function showPane(tab) { for (const t of T.tabs) t.el.classList.toggle("on", t === tab); }
function showMain(kind) { q(".tv-left").hidden = kind !== "term"; q(".tv-ed").hidden = kind !== "file"; }

// ---------- items: terminals and files ----------
function activate(item, line, col) {
  if (!item) return;
  T.cur = item;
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
  T.tabs.splice(T.tabs.indexOf(tab), 1);
  tab.term.dispose();
  tab.el.remove();
  if (T.active === tab) T.active = T.tabs[T.tabs.length - 1] || null;
  dropItem(tab);
  renderTabs();
}

// Files that are not text open in their default app (Windows decides which).
const NOT_TEXT = /\.(png|jpe?g|gif|webp|bmp|ico|tiff?|svgz|heic|avif|pdf|mp4|mov|avi|mkv|webm|mp3|wav|ogg|flac|m4a|zip|7z|rar|gz|tar|docx?|xlsx?|pptx?|odt|ods|psd|ai|fig|sketch|ttf|otf|woff2?|exe|msi|dll)$/i;
function openOutside(path) {
  const host = window.chrome && window.chrome.webview;
  if (!host) return post("/api/open", { target: path }).catch((e) => toast("Could not open: " + e.message));
  // In Mark's window the window opens it, so the app comes up in front.
  post("/api/open", { target: path, check: true })
    .then((r) => host.postMessage(JSON.stringify({ open: r.path })))
    .catch((e) => toast("Could not open: " + e.message));
}

async function openFile(path, line, col) {
  if (NOT_TEXT.test(path)) return openOutside(path);
  try {
    const f = await T.editor.open(path);
    if (!T.order.includes(f)) {
      const i = T.cur ? T.order.indexOf(T.cur) : -1; // next to what you were looking at
      T.order.splice(i + 1, 0, f);
    }
    activate(f, line, col);
  } catch (e) {
    if (/binary file|too big/.test(e.message)) return openOutside(path); // not text after all
    toast("Could not open: " + e.message);
  }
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
        <span class="tv-x${dirty ? " dirty" : ""}" data-close="${esc(it.id)}" aria-label="Close">${dirty ? "●" : "×"}</span></div>`;
    }
    const inf = it.info, claude = inf.kind === "claude";
    const state = inf.state === "exited" ? `<span class="tv-st off" title="ended"></span>` : inf.state === "running" ? `<span class="tv-st run" title="running"></span>` : "";
    const wa = inf.remote === "whatsapp" ? `<span class="tv-wa" title="WhatsApp follows this session">wa</span>` : "";
    const color = TAB_COLORS[inf.color] || "";
    return `<div class="tv-vtab${on ? " on" : ""}${color ? " colored" : ""}" data-item="t:${it.id}" role="tab" aria-selected="${on}"${color ? ` style="--tc:${color}"` : ""}>
      <span class="tv-ico${claude ? " cl" : ""}">${claude ? "✻" : li("terminal", 15, 2)}</span>
      <span class="tv-vt"><span class="tv-vn">${inf.pinned ? `<span class="tv-pin" title="Pinned">📌</span>` : ""}${esc(inf.title)}${wa}</span><span class="tv-vp">${esc(tilde(inf.cwd))}</span>${inf.branch ? `<span class="tv-vb">${li("branch", 11, 2)}${esc(inf.branch)}</span>` : ""}</span>
      ${state}<span class="tv-acts"><span class="tv-more" data-tmenu="t:${it.id}" aria-label="More options">${li("more", 15, 2.2)}</span><span class="tv-x" data-close="t:${it.id}" aria-label="Close">${li("x", 13, 2)}</span></span></div>`;
  }).join("");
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
      <span class="ft-i">${t.info.kind === "claude" ? "✻" : li("terminal", 14, 2)}</span><span class="ft-n">${esc(t.info.title)}</span></div>${files.length ? `<span class="ft-sep"></span>` : ""}` : "";
  bar.innerHTML = term + files.map((f) => {
    const on = f === T.cur, dirty = T.editor.dirty(f);
    return `<div class="ft${on ? " on" : ""}" data-item="${esc(f.id)}" title="${esc(f.path)}" role="tab" aria-selected="${on}">
      <span class="ft-i">${fileIcon(base(f.path))}</span><span class="ft-n">${esc(base(f.path))}</span>
      <span class="ft-x${dirty ? " dirty" : ""}" data-close="${esc(f.id)}" aria-label="Close">${dirty ? "●" : li("x", 12, 2)}</span></div>`;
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
    if (kind === "A") {
      const marker = term.registerMarker(0);
      if (!marker) return false;
      const b = { marker, code: null, start: 0, cwd: tab.info.cwd || "", decos: [], rule: tab.blocks.length > 0, label: "" };
      tab.blocks.push(b);
      decorate(tab, b);
      if (tab.blocks.length > 2000) tab.blocks.shift();
    } else if (kind === "C" && last) {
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
  if (b.code) { const r = term.registerDecoration({ marker: b.marker, overviewRulerOptions: { color: "#f07178", position: "full" } }); if (r) b.decos.push(r); }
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
function keyInTerminal(tab, e) {
  if (e.type !== "keydown") return true;
  const k = e.key, ctrl = e.ctrlKey, shift = e.shiftKey;
  if (e.altKey && !ctrl && /^[1-6]$/.test(k)) return false; // Mark's views (Alt+1…6)
  if (ctrl && !shift && (k === "c" || k === "C") && tab.term.hasSelection()) {
    navigator.clipboard.writeText(tab.term.getSelection()).catch(() => {});
    tab.term.clearSelection();
    return false;
  }
  if (ctrl && (k === "v" || k === "V")) { pasteInto(tab); e.preventDefault(); return false; }
  if (ctrl && !shift && (k === "ArrowUp" || k === "ArrowDown")) { jumpBlock(tab, k === "ArrowUp" ? -1 : 1); return false; }
  if (globalKey(e)) return false;
  return true;
}

// pasteInto pastes the clipboard's text. With a picture and no text, and
// Claude Code running there, it sends Alt+V instead: Claude reads the image
// from the clipboard itself (that is its image paste key on Windows).
async function pasteInto(tab) {
  let text = "";
  try { text = await navigator.clipboard.readText(); } catch (e) {}
  if (text) { tab.term.paste(text); return; }
  if (claudeIn(tab)) send(tab, enc.encode("\x1bv"));
}
// Claude Code in the tab: its own tab, or started in a shell (the hook told
// Mark its session) and still running. Any running program counts as well:
// the hook may not have spoken yet, and Alt+V means nothing to most others.
const claudeIn = (tab) => !!tab && (tab.info.kind === "claude" || tab.info.state === "running");

function jumpBlock(tab, dir) {
  const top = tab.term.buffer.active.viewportY;
  const lines = tab.blocks.map((b) => b.marker.line).filter((l) => l >= 0);
  const target = dir < 0 ? lines.filter((l) => l < top).pop() : lines.find((l) => l > top);
  if (target != null) tab.term.scrollToLine(target); else if (dir > 0) tab.term.scrollToBottom();
}

function globalKey(e) {
  if (!T.root || !T.root.offsetParent) return false;
  const k = e.key, ctrl = e.ctrlKey, shift = e.shiftKey;
  const idx = T.order.indexOf(T.cur);
  if (ctrl && shift && (k === "T" || k === "t")) { e.preventDefault(); newTab(); return true; }
  if (ctrl && shift && (k === "W" || k === "w")) { e.preventDefault(); closeItem(T.cur); return true; }
  if (ctrl && shift && (k === "F" || k === "f")) { e.preventDefault(); openFind(); return true; }
  if (ctrl && !shift && (k === "p" || k === "P")) { e.preventDefault(); quickOpen(); return true; }
  if (ctrl && !shift && (k === "g" || k === "G") && tuiMode(T.active) && T.cur === T.active) { e.preventDefault(); rich(!T.rich); return true; }
  if (ctrl && !shift && (k === "i" || k === "I") && !e.target.closest(".cm-editor")) { e.preventDefault(); if (T.cur && T.cur.kind === "file" && T.active) activate(T.active); setMode(T.mode === "mark" ? "term" : "mark"); return true; }
  if (ctrl && k === "Tab") { e.preventDefault(); const n = T.order.length; if (n) activate(T.order[(idx + (shift ? n - 1 : 1)) % n]); return true; }
  if (ctrl && !shift && (k === "b" || k === "B") && !e.target.closest(".cm-editor")) { e.preventDefault(); if (T.side && T.panel === "files") { T.side = false; save("mark.side", false); applySide(); } else setPanel("files"); return true; }
  if (ctrl && (k === "`" || e.code === "Backquote")) { e.preventDefault(); if (T.cur && T.cur.kind === "file" && T.active) return activate(T.active), true; toggleInputFocus(); return true; }
  if (ctrl && !shift && /^[1-9]$/.test(k) && !e.altKey) { const t = T.order[+k - 1]; if (t) { e.preventDefault(); activate(t); return true; } }
  if (ctrl && (k === "=" || k === "+" || k === "-" || k === "0")) { e.preventDefault(); zoom(k); return true; }
  return false;
}

// zoom changes the type size of the terminals and the file editor (Ctrl+= / Ctrl+- / Ctrl+0, Ctrl+wheel),
// between 9 and 26 px; the window itself never zooms.
const FONT_SIZE = 17;
function zoom(k) {
  const was = load("mark.fontSize", FONT_SIZE);
  const s = k === "0" ? FONT_SIZE : Math.min(26, Math.max(9, was + (k === "-" ? -1 : 1)));
  if (s === was && k !== "0") return;
  save("mark.fontSize", s);
  sizeEditor();
  for (const t of T.tabs) t.term.options.fontSize = s;
  refit();
  requestAnimationFrame(() => { for (const t of T.tabs) { anchor(t); redecorate(t); } });
}

// The file editor reads at the terminals' size.
function sizeEditor() {
  document.documentElement.style.setProperty("--term-size", load("mark.fontSize", FONT_SIZE) + "px");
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

// tuiMode: a program runs in the terminal (Claude Code, vim, a dev server…).
// As in Warp, the input steps aside: the program gets the keyboard and the
// whole area, and a slim bar stays with the folder and the shortcuts. Ctrl+G
// opens the rich input (mouse, several lines) to write to the program.
function tuiMode(t) {
  if (!t) return false;
  if (t.info.kind === "claude") return true;
  return t.info.state === "running" && (!t.runningSince || performance.now() - t.runningSince > 300); // not for a quick ls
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
  menu(r.left, r.top, list.map((a) => {
    const d = acctDir(a), on = d.toLowerCase() === cur;
    return { label: `<span class="tv-acm">${on ? li("check", 13, 2.2) : ""}</span>${esc(a.name)}`, hint: esc(a.email || (a.signedIn ? "" : "signed out")), run: () => useAccount(t, a.name, d) };
  }));
  // Above the chip, not over the input.
  const m = q(".tv-menu"), h = m.getBoundingClientRect().height;
  m.style.top = Math.max(8, r.top - h - 6) + "px";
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
  const tui = tuiMode(t), slim = tui && !mark && !T.rich;
  f.classList.toggle("mark", mark);
  f.classList.toggle("slim", slim);
  const cwd = t ? tilde(t.info.cwd) : "";
  const kbd = (k, label, act) => `<button type="button" class="tv-key" data-t="${act}"><span>${label}</span><span class="k">Ctrl</span><span class="k">${k}</span></button>`;
  q(".tv-chips").innerHTML =
    `<span class="tv-chip" title="${esc(t ? t.info.cwd : "")}">${icon("folder", 13)}${esc(cwd || "…")}</span>` +
    (t && t.info.branch ? `<span class="tv-chip br" title="Git branch">${li("branch", 13, 2)}${esc(t.info.branch)}</span>` : "") +
    accountChip(t) +
    (!claude && tui ? `<span class="tv-chip run">● running</span>` : "") +
    (t && t.info.remote === "whatsapp" ? `<span class="tv-chip wa">${icon("wa", 12)} On WhatsApp</span>` : "") +
    `<span class="tv-sp"></span>` +
    (tui && !mark ? kbd("G", T.rich ? "Close input" : "Rich input", "rich") : "") +
    (true ? `<button type="button" class="tv-chip tv-mode${mark ? " on" : ""}" data-t="mode" title="Ctrl+I"><b>M</b>&nbsp; ${mark ? "Mark" : "Ctrl+I"}</button>` : "");
  const ta = q(".tv-in textarea");
  ta.placeholder = mark ? "Ask Mark something, or start with anota to save a to-do"
    : claude ? "Write to Claude with the mouse, on several lines… (⏎ sends)"
    : tui ? "Write to the program… (⏎ sends)"
    : "Type a command, or Ctrl+I to ask Mark";
  ta.disabled = !mark && !!t && t.info.state === "exited";
  highlight();
  q(".tv-hint").innerHTML = mark
    ? `<span class="k">⏎</span> send to Mark <span class="k">⇧⏎</span> new line <span class="k">Esc</span> back`
    : tui ? `<span class="k">⏎</span> send <span class="k">⇧⏎</span> new line <span class="k">Esc</span> close`
    : `<span class="k">⏎</span> run <span class="k">⇧⏎</span> new line <span class="k">Ctrl</span><span class="k">I</span> Mark <span class="k">Esc</span> terminal`;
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
  if (document.activeElement === ta) focusActive(); else ta.focus();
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
  const t = T.active, shell = T.mode === "term" && t && t.info.kind !== "claude" && !tuiMode(t);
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
  if (!text.trim()) { send(t, enc.encode("\r")); return; }
  const kind = t.info.kind === "claude" ? "claude" : "shell";
  pushHist(kind, text);
  T.histPos = null;
  ta.value = ""; grow();
  await post(`/api/term/${t.id}/input`, { text, submit: true }).catch((e) => toast(e.message));
  t.term.scrollToBottom();
  if (T.rich) rich(false); // back to the program
}

function inputKey(e) {
  const ta = e.target, t = T.active;
  if (globalKey(e)) return;
  if (e.key === "Enter" && !e.shiftKey && !e.isComposing) { e.preventDefault(); submit(); return; }
  if (e.key === "Escape") { e.preventDefault(); if (T.mode === "mark") setMode("term"); else if (T.rich) rich(false); else focusActive(); return; }
  if (!t || T.mode === "mark") return histKey(e, "mark");
  // Empty: keys a TUI needs (menus, interrupt) go straight to the terminal.
  if (!ta.value) {
    const raw = e.ctrlKey && (e.key === "c" || e.key === "C") && !window.getSelection().toString() ? "\x03"
      : e.ctrlKey && (e.key === "d" || e.key === "D") ? "\x04"
      : e.key === "Tab" && !e.shiftKey ? "\t" : e.key === "Tab" ? "\x1b[Z" : null;
    if (raw) { e.preventDefault(); send(t, enc.encode(raw)); return; }
  }
  // Tab or → at the end takes the grey suggestion.
  if ((e.key === "Tab" && !e.shiftKey || e.key === "ArrowRight" && !e.shiftKey && !e.ctrlKey) && t.info.kind !== "claude" && takeSuggestion()) { e.preventDefault(); return; }
  // Tab with text in a shell: hand the line to the shell's own completion.
  if (e.key === "Tab" && ta.value && t.info.kind !== "claude") {
    e.preventDefault();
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
      if (Date.now() - sent > 6000) { clearInterval(markPoll); showMark(text, "Hecho.", "done"); } // a note or an approval answer: no run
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
  q(".tv-mark").innerHTML = `<div class="tv-mk-h"><span class="tv-mk-m">M</span><span class="tv-mk-p">${esc(prompt)}</span>${st}<button class="tv-ib" data-t="markx" title="Close">×</button></div>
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
    parts.push(`<div class="${cls}" style="--d:${depth}" data-path="${esc(p)}" data-dir="${en.dir ? 1 : ""}" role="treeitem" title="${esc(p)}">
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
    { html: `<div class="tv-mq"><b>Delete ${esc(base(p))}${isDir ? " and everything in it" : ""}?</b><span>It goes to the Recycle Bin, where you can get it back.${dirty ? " It has unsaved changes in the editor." : ""}</span></div>`, run: () => {} },
    "-",
    { label: `<span class="tv-danger">Move to the Recycle Bin</span>`, hint: "Enter", run: () => remove(p) },
    { label: "Cancel", hint: "Esc", run: () => q(".tv-tree").focus() },
  ]);
  const m = T.root.querySelector(".tv-menu");
  m.tabIndex = -1;
  m.focus();
  m.onkeydown = (e) => {
    if (e.key === "Enter") { e.preventDefault(); m.hidden = true; remove(p); }
    else if (e.key === "Escape") { e.preventDefault(); m.hidden = true; q(".tv-tree").focus(); }
  };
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
  const copy = (t) => navigator.clipboard.writeText(t);
  menu(x, y, [
    ...(isDir ? [
      { label: "New file…", run: () => { select(p); create(false); } },
      { label: "New folder…", run: () => { select(p); create(true); } },
      "-",
      { label: "cd here", hint: "double click", run: () => cd(p) },
      { label: "New terminal here", run: () => newTab({ cwd: p }) },
      { label: "Claude Code here", run: () => newTab({ kind: "claude", cwd: p }) },
      { label: "Open as root", run: () => { T.follow = false; browse(p); } },
    ] : [
      { label: "Open", run: () => openFile(p) },
      { label: "Open with the default app", run: () => openOutside(p) },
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
  else if (e.shiftKey && e.altKey && (k === "C" || k === "c")) { e.preventDefault(); navigator.clipboard.writeText(T.sel); }
  else if (k === "Enter") { e.preventDefault(); if (row.dataset.dir) toggleRow(row); else openFile(T.sel); }
  else if (k === "ArrowDown" || k === "ArrowUp") {
    e.preventDefault();
    const rows = [...q(".tv-tree").querySelectorAll(".tv-row[data-path]")];
    const i = rows.indexOf(row), next = rows[Math.max(0, Math.min(rows.length - 1, i + (k === "ArrowDown" ? 1 : -1)))];
    if (next) { select(next.dataset.path); next.scrollIntoView({ block: "nearest" }); }
  }
}

// ---------- links to files in the output ----------
const PATH_RE = /(?:[A-Za-z]:[\\/]|\.{1,2}[\\/]|~[\\/]|[\\/])?(?:[\w@.+-]+[\\/])*[\w@+-][\w@.+-]*\.[A-Za-z0-9]{1,10}(?:(?::\d+){1,2}|\(\d+(?:,\d+)?\))?/g;

function pathLinks(tab) {
  const cache = new Map();
  return {
    provideLinks(y, cb) {
      const line = tab.term.buffer.active.getLine(y - 1);
      if (!line) return cb(undefined);
      const text = line.translateToString(true);
      const cands = [];
      for (const m of text.matchAll(PATH_RE)) {
        if (/^\d+(\.\d+)+$/.test(m[0]) || /^https?:/.test(text.slice(Math.max(0, m.index - 8), m.index + 1))) continue;
        cands.push(m);
      }
      if (!cands.length) return cb(undefined);
      const cwd = tab.info.cwd || HOME;
      Promise.all(cands.map(async (m) => {
        const key = cwd + "|" + m[0];
        let r = cache.get(key);
        if (!r) {
          r = api(`/api/fs/resolve?cwd=${encodeURIComponent(cwd)}&path=${encodeURIComponent(m[0])}`).catch(() => ({ exists: false }));
          cache.set(key, r);
          if (cache.size > 500) cache.delete(cache.keys().next().value);
        }
        const res = await r;
        if (!res.exists) return null;
        return {
          range: { start: { x: m.index + 1, y }, end: { x: m.index + m[0].length, y } },
          text: m[0],
          decorations: { underline: true, pointerCursor: true },
          activate: (e) => {
            if (res.dir) { if (e.ctrlKey) cd(res.path); else { T.follow = false; T.panel = "files"; T.side = true; applySide(); browse(res.path); } }
            else openFile(res.path, res.line, res.col);
          },
        };
      })).then((links) => cb(links.filter(Boolean)));
    },
  };
}

// ---------- quick open (Ctrl+P) ----------
let qoTimer, qoSel = 0, qoHits = [];
function quickOpen() {
  const box = q(".tv-qo"), inp = box.querySelector("input");
  box.hidden = false;
  inp.value = "";
  q(".tv-qo-root").textContent = "in " + tilde(qoRoot());
  inp.focus();
  qoSearch("");
}
function qoRoot() { return (T.active && T.active.info.cwd) || T.browse || HOME; }
function qoClose(refocus = true) { q(".tv-qo").hidden = true; if (refocus) focusInput(); }
function qoSearch(text) {
  clearTimeout(qoTimer);
  qoTimer = setTimeout(async () => {
    const r = await api(`/api/fs/find?root=${encodeURIComponent(qoRoot())}&q=${encodeURIComponent(text)}`).catch(() => null);
    if (!r) return;
    qoHits = r.hits; qoSel = 0;
    qoRender();
  }, text ? 90 : 0);
}
function qoRender() {
  q(".tv-qo-list").innerHTML = qoHits.length ? qoHits.map((h, i) => {
    const slash = h.rel.lastIndexOf("/");
    return `<div class="tv-qo-it${i === qoSel ? " on" : ""}" data-qo="${i}">${fileIcon(h.rel.slice(slash + 1))}<span>${esc(h.rel.slice(slash + 1))}</span><span class="dim">${esc(slash > 0 ? h.rel.slice(0, slash) : "")}</span></div>`;
  }).join("") : `<div class="tv-qo-it dim">No matches</div>`;
  const on = q(".tv-qo-it.on");
  if (on) on.scrollIntoView({ block: "nearest" });
}
function qoPick(i) { const h = qoHits[i]; if (!h) return; qoClose(false); openFile(h.path); }

// ---------- find ----------
function openFind() {
  if (!T.cur || T.cur.kind !== "term") return;
  const f = q(".tv-find");
  f.hidden = false;
  const inp = f.querySelector("input");
  inp.focus(); inp.select();
}

// ---------- menus ----------
function menu(x, y, items) {
  const m = T.root.querySelector(".tv-menu");
  m.innerHTML = items.map((it, i) => it === "-" ? `<div class="tv-msep"></div>` : it.html ? `<div class="tv-mrow" data-mi="${i}">${it.html}</div>` : `<button data-mi="${i}">${it.label}${it.hint ? `<span class="dim">${it.hint}</span>` : ""}</button>`).join("");
  m.hidden = false;
  const r = m.getBoundingClientRect();
  m.style.left = Math.min(x, innerWidth - r.width - 8) + "px";
  m.style.top = Math.min(y, innerHeight - r.height - 8) + "px";
  m.onclick = (e) => { const b = e.target.closest("[data-mi]"); if (!b) return; m.hidden = true; items[+b.dataset.mi].run(e); };
  setTimeout(() => document.addEventListener("mousedown", function off(e) { if (!m.contains(e.target)) { m.hidden = true; document.removeEventListener("mousedown", off); } }), 0);
}

function newMenu(x, y) {
  const names = { pwsh: "PowerShell 7", powershell: "Windows PowerShell", cmd: "Command Prompt", bash: "Git Bash", wsl: "WSL" };
  menu(x, y, [
    { label: `<span class="tv-claude">✻</span> Claude Code here`, hint: "WhatsApp can follow it", run: () => newTab({ kind: "claude" }) },
    "-",
    ...T.shells.map((s) => ({ label: names[s] || s, run: () => newTab({ shell: s }) })),
    "-",
    { label: load("mark.bg", true) ? "Turn off the animated background" : "Turn on the animated background", run: () => { save("mark.bg", !load("mark.bg", true)); applyBg(); } },
  ]);
}

function paneMenu(tab, e) {
  const sel = tab.term.getSelection();
  menu(e.clientX, e.clientY, [
    ...(sel ? [{ label: "Copy", hint: "Ctrl+C", run: () => navigator.clipboard.writeText(sel) }] : []),
    { label: "Paste", hint: "Ctrl+V", run: () => pasteInto(tab) },
    { label: "Find", hint: "Ctrl+Shift+F", run: openFind },
    { label: "Clear", run: () => tab.term.clear() },
    "-",
    tab.info.remote === "whatsapp"
      ? { label: "Stop following on WhatsApp", run: () => follow(tab, false) }
      : { label: "Follow on WhatsApp", hint: "I'm leaving", run: () => follow(tab, true) },
    { label: "Rename tab", run: () => rename(tab) },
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
const TAB_COLORS = { red: "#c4605c", orange: "#c98a4e", yellow: "#c4ad5a", green: "#6aa874", blue: "#6588c4", magenta: "#9a7cc6", gray: "#7d8a87" };

function tabMenu(tab, x, y) {
  const terms = T.order.filter((it) => it.kind === "term");
  const i = T.order.indexOf(tab);
  const dots = `<span class="tv-dots"><button data-color="" title="No color">⃠</button>${Object.entries(TAB_COLORS).map(([k, c]) => `<button data-color="${k}" style="background:${c}"${tab.info.color === k ? ' class="on"' : ""} title="${COLOR_NAME[k] || k}"></button>`).join("")}</span>`;
  menu(x, y, [
    { label: tab.info.pinned ? "Unpin tab" : "Pin tab", run: () => look(tab, { pinned: !tab.info.pinned }) },
    "-",
    { label: "Copy name", run: () => navigator.clipboard.writeText(tab.info.title) },
    { label: "Copy folder", run: () => navigator.clipboard.writeText(tab.info.cwd) },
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
    const state = inf.state === "running" ? `<span class="hc-st run"></span>running${t.runningSince ? " for " + Math.max(1, Math.round((Date.now() - t.runningSince) / 1000)) + " s" : ""}`
      : inf.state === "exited" ? `<span class="hc-st off"></span>ended${inf.exitCode != null ? " with code " + inf.exitCode : ""}` : "";
    card.innerHTML = `<div class="hc-p">${esc(tilde(inf.cwd))}</div>
      <div class="hc-n">${esc(inf.title)}</div>
      <div class="hc-k">${claude ? `<span class="hc-cl">✻</span> Claude Code` : `${li("terminal", 12, 2)} ${esc(inf.shell || "terminal")}`}${inf.remote === "whatsapp" ? `<i class="sep"></i><span class="hc-wa">On WhatsApp</span>` : ""}</div>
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
    const t = e.target.closest("[data-t],[data-tmenu],[data-item],[data-close],[data-cd],[data-here],[data-hit],.tv-row");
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
      case "findx": q(".tv-find").hidden = true; return focusActive();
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
  addEventListener("resize", () => { const m = q(".tv-menu"); if (m) m.hidden = true; hoverCard(null); });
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
  q(".tv-search input").addEventListener("input", (e) => { T.filter = e.target.value; renderTabs(); });
  const fs = q(".tv-fsearch input");
  fs.addEventListener("input", () => searchFiles(fs.value));
  fs.addEventListener("keydown", searchKey);
  const ta = q(".tv-in textarea");
  ta.addEventListener("keydown", inputKey);
  ta.addEventListener("input", grow);
  // A picture pasted into the input goes to Claude Code, which takes it from
  // the clipboard (Alt+V) and shows it as [Image #n] in its own prompt.
  ta.addEventListener("paste", (e) => {
    const t = T.active, d = e.clipboardData;
    if (!t || T.mode === "mark" || !d || d.getData("text")) return;
    if (![...d.items].some((it) => it.type.startsWith("image/"))) return;
    e.preventDefault();
    if (!claudeIn(t)) return toast("Pictures paste into Claude Code: start claude in this tab first.");
    send(t, enc.encode("\x1bv"));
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
  const find = q(".tv-find input");
  find.addEventListener("keydown", (e) => {
    if (e.key === "Escape") { q(".tv-find").hidden = true; focusActive(); return; }
    if (e.key === "Enter" && T.active) {
      const opts = { decorations: { matchOverviewRuler: "#7aa7ff", activeMatchColorOverviewRuler: "#e8b86a", matchBackground: "#24324a", activeMatchBackground: "#5a4520" } };
      if (e.shiftKey) T.active.search.findPrevious(find.value, opts); else T.active.search.findNext(find.value, opts);
    }
  });
  new ResizeObserver(() => refit()).observe(q(".tv-stack"));
  document.addEventListener("keydown", (e) => {
    if (!T.root.offsetParent || e.target.closest(".xterm,.tv-in")) return; // those call globalKey themselves
    // In the editor only the view's own shortcuts are taken; the rest is typing.
    if (e.target.closest(".cm-editor") && !(e.ctrlKey && (/^[pP]$/.test(e.key) || e.key === "Tab" || e.key === "`" || e.code === "Backquote" || (e.shiftKey && /^[tTwW]$/.test(e.key))))) return;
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
  sizeEditor();
  layout();
  try { await Promise.all([document.fonts.load(`14px "Cascadia Mono"`), document.fonts.load(`14px "Mark Symbols"`, "\uf07b")]); } catch (e) {}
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
window.MarkTerm = { grain, bgOn: () => load("mark.bg", true), mount, show, openFile, focusMark, text, whatsApp, toggleWhatsApp, activeId: () => (T.active && T.active.id) || null, newTab: (o) => newTab(o), get tabs() { return T.tabs.map((t) => t.info); } };
