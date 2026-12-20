// Mark's terminal view, in the spirit of Warp: vertical tabs on the left (or the
// file explorer), real terminals (shells and Claude Code) split into blocks per
// command, and one input at the bottom, an editor more than a prompt, that
// writes to the terminal or to Mark (Ctrl+I).
import { Terminal } from "@xterm/xterm";
import { FitAddon } from "@xterm/addon-fit";
import { WebglAddon } from "@xterm/addon-webgl";
import { WebLinksAddon } from "@xterm/addon-web-links";
import { Unicode11Addon } from "@xterm/addon-unicode11";
import { SearchAddon } from "@xterm/addon-search";
import "@xterm/xterm/css/xterm.css";
import "./term.css";
import { Editor, esc } from "./editor.js";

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
const join = (dir, name) => dir.replace(/[\\/]+$/, "") + sep(dir) + name;
const enc = new TextEncoder();
let HOME = "";
const tilde = (p) => (HOME && p && p.toLowerCase().startsWith(HOME.toLowerCase()) ? "~" + p.slice(HOME.length) : p || "");
const icon = (id, size = 14) => `<svg class="i" style="width:${size}px;height:${size}px"><use href="#i-${id}"/></svg>`;

// Nerd Font icons (Terminal-Icons, oh-my-posh, starship) come from Mark's own
// symbols font when the PC has no Nerd Font.
const FONT = '"Cascadia Code NF","CaskaydiaCove Nerd Font","CaskaydiaMono Nerd Font","Cascadia Mono","Mark Symbols","Geist Mono",Consolas,monospace';
const THEME = {
  background: "#161616", foreground: "#e6e6e6", cursor: "#e8b86a", cursorAccent: "#161616",
  selectionBackground: "rgba(120,160,255,.28)", selectionInactiveBackground: "rgba(120,160,255,.14)",
  black: "#2a2a2a", red: "#f07178", green: "#9fd67e", yellow: "#e8c46a", blue: "#7aa7ff", magenta: "#c792ea", cyan: "#7fd4e0", white: "#d4d4d4",
  brightBlack: "#6b6b6b", brightRed: "#ff8f95", brightGreen: "#b8eb9a", brightYellow: "#f5d78a", brightBlue: "#9cc0ff", brightMagenta: "#dcb3f5", brightCyan: "#a3e6ef", brightWhite: "#ffffff",
  overviewRulerBorder: "#161616",
  scrollbarSliderBackground: "rgba(120,120,120,.25)", scrollbarSliderHoverBackground: "rgba(150,150,150,.4)", scrollbarSliderActiveBackground: "rgba(170,170,170,.5)",
};

// ---------- state ----------
const T = {
  root: null, tabs: [], active: null, shells: [], mounted: false,
  places: load("mark.places", []), recent: load("mark.recent", []),
  browse: null, follow: true,
  open: new Set(load("mark.tree.open", [])),
  side: load("mark.side", true),
  panel: load("mark.panel", "tabs"), // tabs | files
  mode: "term", // term | mark: where the input sends
  edWidth: load("mark.edWidth", 0.46),
  hist: { shell: load("mark.hist.shell", []), claude: load("mark.hist.claude", []), mark: load("mark.hist.mark", []) },
  filter: "",
  editor: null,
};

// ---------- layout ----------
function layout() {
  T.root.innerHTML = `
  <div class="tv">
    <aside class="tv-side">
      <div class="tv-sidetop">
        <button class="tv-ib" data-t="panel-tabs" title="Pestañas">${icon("bar", 15)}</button>
        <button class="tv-ib" data-t="panel-files" title="Explorador de archivos (Ctrl+B)">${icon("folder", 15)}</button>
        <span class="tv-sp"></span>
        <button class="tv-ib tv-hide" data-t="side" title="Ocultar el panel">${icon("chev", 13)}</button>
      </div>
      <div class="tv-pnl tv-pnl-tabs">
        <div class="tv-search">${icon("search", 13)}<input placeholder="Buscar pestañas…" spellcheck="false" aria-label="Buscar pestañas">
          <button class="tv-ib" data-t="newmenu" title="Shell o Claude Code">${icon("chev", 12)}</button>
          <button class="tv-ib" data-t="new" title="Nueva pestaña (Ctrl+Shift+T)">${icon("plus", 14)}</button></div>
        <div class="tv-vtabs" role="tablist"></div>
      </div>
      <div class="tv-pnl tv-pnl-files">
        <div class="tv-sec">Lugares</div>
        <div class="tv-places"></div>
        <div class="tv-sec tv-dirhead"><span>Carpeta</span><span class="r">
          <button class="tv-ib" data-t="up" title="Subir una carpeta">${icon("chev", 13)}</button>
          <button class="tv-ib" data-t="pin" title="Fijar en lugares">★</button>
          <button class="tv-ib" data-t="follow" title="Seguir a la terminal">${icon("link", 13)}</button></span></div>
        <form class="tv-path" autocomplete="off"><input aria-label="Ir a una ruta" spellcheck="false" placeholder="ruta… (Enter abre, Ctrl+Enter hace cd)"></form>
        <div class="tv-tree" role="tree"></div>
      </div>
    </aside>
    <section class="tv-main">
      <button class="tv-showside" data-t="side" title="Mostrar el panel">${icon("chr", 14)}</button>
      <div class="tv-split">
        <div class="tv-left">
          <div class="tv-stack"></div>
          <div class="tv-find" hidden><input placeholder="Buscar en la terminal" spellcheck="false"><button class="tv-ib" data-t="findx">×</button></div>
          <div class="tv-mark" hidden></div>
          <form class="tv-in" autocomplete="off">
            <div class="tv-chips"></div>
            <textarea rows="1" spellcheck="false" aria-label="Escribir"></textarea>
            <div class="tv-hint"></div>
          </form>
        </div>
        <div class="tv-grip" hidden title="Arrastra para cambiar el ancho"></div>
        <div class="tv-ed" hidden></div>
      </div>
    </section>
  </div>
  <div class="tv-menu" hidden></div>
  <div class="tv-qo" hidden><div class="tv-qo-box"><input spellcheck="false" placeholder="Abrir archivo por nombre…"><div class="tv-qo-list"></div><div class="tv-qo-root"></div></div></div>`;
  T.editor = new Editor(T.root.querySelector(".tv-ed"), api, {
    onEmpty: () => showEditor(false),
    onFocusTerminal: () => focusInput(),
  });
  wire();
  applySide();
}

const q = (sel) => T.root.querySelector(sel);

function applySide() {
  q(".tv").classList.toggle("noside", !T.side);
  q(".tv-showside").hidden = T.side;
  q(".tv-pnl-tabs").hidden = T.panel !== "tabs";
  q(".tv-pnl-files").hidden = T.panel !== "files";
  q('[data-t="panel-tabs"]').classList.toggle("on", T.panel === "tabs");
  q('[data-t="panel-files"]').classList.toggle("on", T.panel === "files");
  refit();
}
function setPanel(p) {
  if (T.panel === p && T.side) T.side = false; else { T.panel = p; T.side = true; }
  save("mark.panel", T.panel); save("mark.side", T.side);
  applySide();
  // The explorer opens where the terminal is (unless you unlinked it to browse elsewhere).
  if (T.panel === "files" && T.side) browse((T.follow && T.active && T.active.info.cwd) || T.browse || HOME);
}

function showEditor(on) {
  q(".tv-ed").hidden = !on;
  q(".tv-grip").hidden = !on;
  applyEdWidth();
  refit();
}
function applyEdWidth() {
  const ed = q(".tv-ed");
  if (!ed.hidden) ed.style.width = Math.round(T.edWidth * 100) + "%";
}

// ---------- tabs ----------
// A tab's terminal is drawn and measured before its console starts, so programs
// that center things (a profile's banner) see the real width from the start.
function makeTab() {
  const el = document.createElement("div");
  el.className = "tv-pane";
  q(".tv-stack").appendChild(el);
  const term = new Terminal({
    fontFamily: FONT, fontSize: load("mark.fontSize", 14), lineHeight: 1.05, letterSpacing: 0,
    theme: THEME, cursorBlink: true, cursorStyle: "bar", cursorWidth: 2, scrollback: 20000,
    allowProposedApi: true, drawBoldTextInBrightColors: false, minimumContrastRatio: 1,
    windowsPty: { backend: "conpty", buildNumber: 22621 }, overviewRuler: { width: 6 },
    rightClickSelectsWord: false,
  });
  const fit = new FitAddon(), search = new SearchAddon();
  term.loadAddon(fit);
  term.loadAddon(search);
  term.loadAddon(new Unicode11Addon());
  term.unicode.activeVersion = "11";
  term.loadAddon(new WebLinksAddon((e, uri) => { e.preventDefault(); post("/api/open", { target: uri }).catch(() => {}); }));
  term.open(el);
  try { const gl = new WebglAddon(); gl.onContextLoss(() => gl.dispose()); term.loadAddon(gl); } catch (e) { /* DOM renderer */ }
  const tab = { id: null, info: { title: "…", cwd: "", state: "" }, term, fit, search, el, ws: null, blocks: [], closed: false, retry: 0 };
  term.onData((d) => send(tab, enc.encode(d)));
  term.onBinary((d) => send(tab, Uint8Array.from(d, (c) => c.charCodeAt(0))));
  term.onResize(({ cols, rows }) => sendCtl(tab, { type: "resize", cols, rows }));
  term.attachCustomKeyEventHandler((e) => keyInTerminal(tab, e));
  el.addEventListener("contextmenu", (e) => { e.preventDefault(); paneMenu(tab, e); });
  blocks(tab);
  term.registerLinkProvider(pathLinks(tab));
  return tab;
}

function bind(tab, info) {
  tab.id = info.id;
  tab.info = info;
  if (!T.tabs.includes(tab)) T.tabs.push(tab);
  connect(tab);
  renderTabs();
}

async function newTab(opts = {}) {
  const cur = T.active;
  const cwd = opts.cwd || (cur && cur.info.cwd) || load("mark.lastCwd", "") || HOME;
  const tab = makeTab();
  T.tabs.push(tab);
  showPane(tab);
  fitTab(tab);
  try {
    const info = await post("/api/term", { cwd, shell: opts.shell || "", kind: opts.kind || "shell", cols: tab.term.cols, rows: tab.term.rows, resume: opts.resume || "" });
    bind(tab, info);
    activate(tab);
    return tab;
  } catch (e) {
    T.tabs.splice(T.tabs.indexOf(tab), 1);
    tab.term.dispose(); tab.el.remove();
    if (T.active) showPane(T.active);
    toast("No se pudo abrir la terminal: " + e.message);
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
      if (ev.info) updateInfo(tab, ev.info, ev.type);
      return;
    }
    tab.term.write(new Uint8Array(m.data));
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
  if (type === "exit" && before.state !== "exited") {
    tab.term.write(`\r\n\x1b[2m[proceso terminado · código ${info.exitCode} · Ctrl+Shift+W cierra la pestaña]\x1b[0m\r\n`);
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
  post(`/api/term/${tab.id}/follow`, { on }).then(() => toast(on ? "Te escribí por WhatsApp: ahí sigues esta terminal." : "WhatsApp soltó la terminal.", true)).catch((e) => toast(e.message));
}

function showPane(tab) { for (const t of T.tabs) t.el.classList.toggle("on", t === tab); }

function activate(tab) {
  if (!tab) return;
  T.active = tab;
  showPane(tab);
  renderTabs();
  renderInput();
  requestAnimationFrame(() => { fitTab(tab); focusInput(); });
  if (T.follow && tab.info.cwd && T.panel === "files") browse(tab.info.cwd);
}

async function closeTab(tab) {
  if (!tab) return;
  if (tab.info.state === "running" && !confirm(`"${tab.info.title}" tiene algo corriendo. ¿Cerrar la pestaña y detenerlo?`)) return;
  tab.closed = true;
  try { tab.ws && tab.ws.close(); } catch (e) {}
  if (tab.id) api("/api/term/" + tab.id, { method: "DELETE" }).catch(() => {});
  const i = T.tabs.indexOf(tab);
  T.tabs.splice(i, 1);
  tab.term.dispose();
  tab.el.remove();
  if (T.active === tab) {
    T.active = null;
    const next = T.tabs[Math.min(i, T.tabs.length - 1)];
    if (next) activate(next); else newTab();
  }
  renderTabs();
}

function renderTabs() {
  const list = q(".tv-vtabs");
  if (!list) return;
  const f = T.filter.toLowerCase();
  list.innerHTML = T.tabs.filter((t) => t.id).filter((t) => !f || (t.info.title + " " + t.info.cwd).toLowerCase().includes(f)).map((t) => {
    const on = t === T.active, inf = t.info, claude = inf.kind === "claude";
    const state = inf.state === "exited" ? `<span class="tv-st off" title="terminó"></span>` : inf.state === "running" ? `<span class="tv-st run" title="corriendo"></span>` : "";
    const wa = inf.remote === "whatsapp" ? `<span class="tv-wa" title="WhatsApp sigue esta sesión">wa</span>` : "";
    return `<div class="tv-vtab${on ? " on" : ""}" data-tab="${t.id}" role="tab" aria-selected="${on}" title="${esc(inf.cwd)}">
      <span class="tv-ico${claude ? " cl" : ""}">${claude ? "✻" : "&gt;_"}</span>
      <span class="tv-vt"><span class="tv-vn">${esc(inf.title)}${wa}</span><span class="tv-vp">${esc(tilde(inf.cwd))}</span></span>
      ${state}<span class="tv-x" data-close="${t.id}" aria-label="Cerrar">×</span></div>`;
  }).join("");
}

function fitTab(tab) {
  if (!tab || !tab.el.offsetParent) return;
  try { tab.fit.fit(); } catch (e) {}
}
function refit() { requestAnimationFrame(() => fitTab(T.active)); }
function focusActive() { if (T.active) T.active.term.focus(); }
function focusInput() { const ta = q(".tv-in textarea"); if (ta && !ta.disabled) ta.focus(); else focusActive(); }

// ---------- blocks ----------
// With shell integration each command is a block: a line above it, and how long
// it took next to its folder. Failed ones also show red on the scrollbar.
function blocks(tab) {
  const term = tab.term;
  term.parser.registerOscHandler(133, (data) => {
    const [kind, code] = data.split(";");
    const last = tab.blocks[tab.blocks.length - 1];
    if (kind === "A") {
      const marker = term.registerMarker(0);
      if (!marker) return false;
      const b = { marker, code: null, start: 0, cwd: tab.info.cwd || "" };
      tab.blocks.push(b);
      if (tab.blocks.length > 1) {
        const d = term.registerDecoration({ marker, width: term.cols, layer: "bottom" });
        if (d) d.onRender((el) => el.classList.add("tv-blk"));
      }
      if (tab.blocks.length > 2000) tab.blocks.shift();
    } else if (kind === "C" && last) {
      last.start = performance.now();
    } else if (kind === "D" && last && last.code == null && last.start) {
      last.code = code === undefined ? 0 : +code;
      const secs = (performance.now() - last.start) / 1000;
      const label = "(" + (secs < 10 ? secs.toFixed(3) + "s" : secs < 60 ? secs.toFixed(1) + "s" : Math.floor(secs / 60) + "m " + Math.round(secs % 60) + "s") + ")";
      const header = term.buffer.active.getLine(last.marker.line);
      const used = header ? header.translateToString(true).length : tilde(last.cwd).length;
      const x = Math.min(term.cols - label.length - 1, used + 1);
      const d = term.registerDecoration({ marker: last.marker, x: Math.max(0, x), width: label.length, layer: "top" });
      if (d) d.onRender((el) => { el.textContent = label; el.classList.add("tv-dur"); if (last.code) el.classList.add("bad"); });
      if (last.code) term.registerDecoration({ marker: last.marker, overviewRulerOptions: { color: "#f07178", position: "full" } });
    }
    return false;
  });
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

async function pasteInto(tab) {
  try { const text = await navigator.clipboard.readText(); if (text) tab.term.paste(text); } catch (e) {}
}

function jumpBlock(tab, dir) {
  const top = tab.term.buffer.active.viewportY;
  const lines = tab.blocks.map((b) => b.marker.line).filter((l) => l >= 0);
  const target = dir < 0 ? lines.filter((l) => l < top).pop() : lines.find((l) => l > top);
  if (target != null) tab.term.scrollToLine(target); else if (dir > 0) tab.term.scrollToBottom();
}

function globalKey(e) {
  if (!T.root || !T.root.offsetParent) return false;
  const k = e.key, ctrl = e.ctrlKey, shift = e.shiftKey;
  const idx = T.tabs.indexOf(T.active);
  if (ctrl && shift && (k === "T" || k === "t")) { e.preventDefault(); newTab(); return true; }
  if (ctrl && shift && (k === "W" || k === "w")) { e.preventDefault(); closeTab(T.active); return true; }
  if (ctrl && shift && (k === "F" || k === "f")) { e.preventDefault(); openFind(); return true; }
  if (ctrl && !shift && (k === "p" || k === "P")) { e.preventDefault(); quickOpen(); return true; }
  if (ctrl && !shift && (k === "i" || k === "I")) { e.preventDefault(); setMode(T.mode === "mark" ? "term" : "mark"); return true; }
  if (ctrl && k === "Tab") { e.preventDefault(); const n = T.tabs.length; if (n) activate(T.tabs[(idx + (shift ? n - 1 : 1)) % n]); return true; }
  if (ctrl && !shift && (k === "b" || k === "B") && !e.target.closest(".cm-editor")) { e.preventDefault(); setPanel("files"); return true; }
  if (ctrl && (k === "`" || e.code === "Backquote")) { e.preventDefault(); toggleInputFocus(); return true; }
  if (ctrl && !shift && /^[1-9]$/.test(k) && !e.altKey) { const t = T.tabs[+k - 1]; if (t) { e.preventDefault(); activate(t); return true; } }
  if (ctrl && (k === "=" || k === "+" || k === "-" || k === "0")) { e.preventDefault(); zoom(k); return true; }
  return false;
}

function zoom(k) {
  let s = load("mark.fontSize", 14);
  s = k === "0" ? 14 : Math.min(26, Math.max(9, s + (k === "-" ? -1 : 1)));
  save("mark.fontSize", s);
  for (const t of T.tabs) t.term.options.fontSize = s;
  refit();
}

// ---------- the input ----------
// One input for everything: it types into the active terminal (a command, or a
// message to Claude Code), or, in Mark mode (Ctrl+I), talks to Mark itself.
function setMode(m) {
  T.mode = m;
  renderInput();
  focusInput();
}

function renderInput() {
  const f = q(".tv-in");
  if (!f) return;
  const t = T.active, claude = t && t.info.kind === "claude", mark = T.mode === "mark";
  f.classList.toggle("mark", mark);
  const cwd = t ? tilde(t.info.cwd) : "";
  q(".tv-chips").innerHTML =
    `<span class="tv-chip" title="${esc(t ? t.info.cwd : "")}">${icon("folder", 13)}${esc(cwd || "…")}</span>` +
    (claude ? `<span class="tv-chip cl">✻ claude</span>` : "") +
    (t && t.info.remote === "whatsapp" ? `<span class="tv-chip wa">${icon("wa", 12)} WhatsApp la sigue</span>` : "") +
    `<span class="tv-sp"></span><button type="button" class="tv-chip tv-mode${mark ? " on" : ""}" data-t="mode" title="Ctrl+I">${mark ? "M · Mark" : "&gt;_ terminal"}</button>`;
  const ta = q(".tv-in textarea");
  ta.placeholder = mark ? "Pídele algo a Mark, o empieza con anota para guardar un pendiente"
    : claude ? "Escríbele a Claude… (con el mouse, en varias líneas)"
    : t && t.info.state === "running" ? "Algo corre: lo que escribas le llega a ese programa"
    : "Escribe un comando, o Ctrl+I para pedírselo a Mark";
  ta.disabled = !mark && !!t && t.info.state === "exited";
  q(".tv-hint").innerHTML = mark
    ? `<span class="k">⏎</span> enviar a Mark <span class="k">⇧⏎</span> línea <span class="k">Ctrl</span><span class="k">I</span> volver a la terminal`
    : `<span class="k">⏎</span> ${claude ? "enviar a Claude" : "ejecutar"} <span class="k">⇧⏎</span> línea <span class="k">Ctrl</span><span class="k">I</span> Mark <span class="k">Esc</span> terminal`;
}

function toggleInputFocus() {
  const ta = q(".tv-in textarea");
  if (document.activeElement === ta) focusActive(); else ta.focus();
}

function grow() {
  const ta = q(".tv-in textarea");
  ta.style.height = "auto";
  ta.style.height = Math.min(ta.scrollHeight, 260) + "px";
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
}

function inputKey(e) {
  const ta = e.target, t = T.active;
  if (globalKey(e)) return;
  if (e.key === "Enter" && !e.shiftKey && !e.isComposing) { e.preventDefault(); submit(); return; }
  if (e.key === "Escape") { e.preventDefault(); if (T.mode === "mark") setMode("term"); else focusActive(); return; }
  if (!t || T.mode === "mark") return histKey(e, "mark");
  // Empty: keys a TUI needs (menus, interrupt) go straight to the terminal.
  if (!ta.value) {
    const raw = e.ctrlKey && (e.key === "c" || e.key === "C") && !window.getSelection().toString() ? "\x03"
      : e.ctrlKey && (e.key === "d" || e.key === "D") ? "\x04"
      : e.key === "Tab" && !e.shiftKey ? "\t" : e.key === "Tab" ? "\x1b[Z" : null;
    if (raw) { e.preventDefault(); send(t, enc.encode(raw)); return; }
  }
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
    return showMark(text, (r.replies || []).join("\n\n") || "Listo.", "done");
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
  const st = state === "busy" ? `<span class="tv-mk-st busy">trabajando${tools ? ` · ${tools} herramientas` : ""}…</span>`
    : state === "error" ? `<span class="tv-mk-st bad">error</span>` : `<span class="tv-mk-st ok">listo</span>`;
  q(".tv-mark").innerHTML = `<div class="tv-mk-h"><span class="tv-mk-m">M</span><span class="tv-mk-p">${esc(prompt)}</span>${st}<button class="tv-ib" data-t="markx" title="Cerrar">×</button></div>
    ${reply ? `<div class="tv-mk-r">${esc(reply)}</div>` : ""}`;
}

// ---------- folders ----------
function remember(p) {
  T.recent = [p, ...T.recent.filter((x) => x.toLowerCase() !== p.toLowerCase())].slice(0, 8);
  save("mark.recent", T.recent);
  if (T.panel === "files") renderPlaces();
}

function renderPlaces() {
  const el = q(".tv-places");
  if (!el) return;
  const row = (p, kind) => `<div class="tv-place${T.browse && p.toLowerCase() === T.browse.toLowerCase() ? " on" : ""}" data-place="${esc(p)}" title="${esc(p)}">
    <span class="tv-pk">${kind}</span><span class="tv-pn">${esc(kind === "~" ? "inicio" : base(p))}</span><span class="tv-pp">${kind === "~" ? "" : esc(tilde(p))}</span>
    ${kind === "★" ? `<span class="tv-x" data-unpin="${esc(p)}" title="Quitar">×</span>` : ""}</div>`;
  const pinned = T.places.map((p) => row(p, "★"));
  const recent = T.recent.filter((p) => !T.places.some((x) => x.toLowerCase() === p.toLowerCase()) && p !== HOME).slice(0, 5).map((p) => row(p, "·"));
  el.innerHTML = row(HOME, "~") + pinned.join("") + (recent.length ? `<div class="tv-sub">recientes</div>` + recent.join("") : "");
}

let treeSig = "";
async function refreshTree() {
  if (!T.root || !T.root.offsetParent || document.hidden || !T.browse || !T.side || T.panel !== "files") return;
  const dirs = [T.browse, ...[...T.open].filter((p) => p.startsWith(T.browse.toLowerCase()))].slice(0, 40);
  const sigs = await Promise.all(dirs.map((d) => api("/api/fs/list?path=" + encodeURIComponent(d)).then((r) => d + ":" + r.entries.map((e) => e.name).join("/")).catch(() => d)));
  const sig = sigs.join("|");
  if (treeSig && sig !== treeSig) {
    const tree = q(".tv-tree"), top = tree.scrollTop;
    tree.innerHTML = await treeHTML(T.browse, 0);
    tree.scrollTop = top;
  }
  treeSig = sig;
}

async function browse(dir) {
  if (!dir) return;
  treeSig = "";
  T.browse = dir;
  const input = q(".tv-path input");
  if (input && document.activeElement !== input) input.value = tilde(dir);
  q(`[data-t="pin"]`).classList.toggle("on", T.places.some((p) => p.toLowerCase() === dir.toLowerCase()));
  q(`[data-t="follow"]`).classList.toggle("on", T.follow);
  renderPlaces();
  q(".tv-tree").innerHTML = await treeHTML(dir, 0);
}

async function treeHTML(dir, depth) {
  let r;
  try { r = await api("/api/fs/list?path=" + encodeURIComponent(dir)); }
  catch (e) { return `<div class="tv-row dim" style="--d:${depth}">${esc(e.message)}</div>`; }
  const parts = [];
  const dot = (e) => e.name.startsWith(".");
  r.entries.sort((a, b) => (b.dir - a.dir) || (dot(a) - dot(b)));
  for (const en of r.entries.slice(0, 600)) {
    const p = join(r.path, en.name), open = en.dir && T.open.has(p.toLowerCase());
    const hidden = en.name.startsWith(".") || en.name === "node_modules";
    parts.push(`<div class="tv-row${en.dir ? " dir" : ""}${hidden ? " hid" : ""}" style="--d:${depth}" data-path="${esc(p)}" data-dir="${en.dir ? 1 : ""}" role="treeitem" title="${esc(p)}">
      <span class="tv-tw">${en.dir ? (open ? "▾" : "▸") : ""}</span><span class="tv-fn">${esc(en.name)}</span>
      ${en.dir ? `<span class="tv-ra"><span data-cd="${esc(p)}" title="cd aquí en la terminal">cd</span><span data-here="${esc(p)}" title="Nueva terminal aquí">+</span></span>` : ""}</div>`);
    if (open) parts.push(`<div class="tv-kids">${await treeHTML(p, depth + 1)}</div>`);
  }
  if (r.entries.length > 600) parts.push(`<div class="tv-row dim" style="--d:${depth}">… ${r.entries.length - 600} más</div>`);
  if (!r.entries.length) parts.push(`<div class="tv-row dim" style="--d:${depth}">vacía</div>`);
  return parts.join("");
}

// cd moves the active terminal to dir when it is at the prompt; otherwise it
// opens a new terminal there.
function cd(dir) {
  const t = T.active;
  if (!t || t.info.kind === "claude" || t.info.state === "running" || t.info.state === "exited") return newTab({ cwd: dir });
  const sh = t.info.shell;
  let cmd;
  if (sh === "cmd") cmd = `cd /d "${dir}"`;
  else if (sh === "bash") cmd = `cd '${dir.replace(/^([A-Za-z]):/, (m, d) => "/" + d.toLowerCase()).replace(/\\/g, "/").replace(/'/g, "'\\''")}'`;
  else cmd = `Set-Location -LiteralPath '${dir.replace(/'/g, "''")}'`;
  send(t, enc.encode((sh === "bash" ? "\x15" : "\x1b") + cmd + "\r"));
  focusInput();
}

async function toggleRow(row) {
  const p = row.dataset.path, key = p.toLowerCase();
  if (T.open.has(key)) T.open.delete(key); else T.open.add(key);
  save("mark.tree.open", [...T.open].slice(-300));
  const depth = +getComputedStyle(row).getPropertyValue("--d") || 0;
  const next = row.nextElementSibling;
  if (next && next.classList.contains("tv-kids")) { next.remove(); row.querySelector(".tv-tw").textContent = "▸"; return; }
  row.querySelector(".tv-tw").textContent = "▾";
  const kids = document.createElement("div");
  kids.className = "tv-kids";
  kids.innerHTML = await treeHTML(p, depth + 1);
  row.after(kids);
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

async function openFile(path, line, col) {
  showEditor(true);
  try { await T.editor.openFile(path, line, col); }
  catch (e) { toast("No se pudo abrir: " + e.message); if (!T.editor.open) showEditor(false); }
}

// ---------- quick open (Ctrl+P) ----------
let qoTimer, qoSel = 0, qoHits = [];
function quickOpen() {
  const box = q(".tv-qo"), inp = box.querySelector("input");
  box.hidden = false;
  inp.value = "";
  q(".tv-qo-root").textContent = "en " + tilde(qoRoot());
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
    return `<div class="tv-qo-it${i === qoSel ? " on" : ""}" data-qo="${i}"><span>${esc(h.rel.slice(slash + 1))}</span><span class="dim">${esc(slash > 0 ? h.rel.slice(0, slash) : "")}</span></div>`;
  }).join("") : `<div class="tv-qo-it dim">Nada coincide</div>`;
  const on = q(".tv-qo-it.on");
  if (on) on.scrollIntoView({ block: "nearest" });
}
function qoPick(i) { const h = qoHits[i]; if (!h) return; qoClose(false); openFile(h.path); }

// ---------- find ----------
function openFind() {
  const f = q(".tv-find");
  f.hidden = false;
  const inp = f.querySelector("input");
  inp.focus(); inp.select();
}

// ---------- menus ----------
function menu(x, y, items) {
  const m = T.root.querySelector(".tv-menu");
  m.innerHTML = items.map((it, i) => it === "-" ? `<div class="tv-msep"></div>` : `<button data-mi="${i}">${it.label}${it.hint ? `<span class="dim">${it.hint}</span>` : ""}</button>`).join("");
  m.hidden = false;
  const r = m.getBoundingClientRect();
  m.style.left = Math.min(x, innerWidth - r.width - 8) + "px";
  m.style.top = Math.min(y, innerHeight - r.height - 8) + "px";
  m.onclick = (e) => { const b = e.target.closest("[data-mi]"); if (!b) return; m.hidden = true; items[+b.dataset.mi].run(); };
  setTimeout(() => document.addEventListener("mousedown", function off(e) { if (!m.contains(e.target)) { m.hidden = true; document.removeEventListener("mousedown", off); } }), 0);
}

function newMenu(x, y) {
  const names = { pwsh: "PowerShell 7", powershell: "Windows PowerShell", cmd: "Símbolo del sistema", bash: "Git Bash", wsl: "WSL" };
  menu(x, y, [
    { label: `<span class="tv-claude">✻</span> Claude Code aquí`, hint: "WhatsApp puede seguirla", run: () => newTab({ kind: "claude" }) },
    "-",
    ...T.shells.map((s) => ({ label: names[s] || s, run: () => newTab({ shell: s }) })),
  ]);
}

function paneMenu(tab, e) {
  const sel = tab.term.getSelection();
  menu(e.clientX, e.clientY, [
    ...(sel ? [{ label: "Copiar", hint: "Ctrl+C", run: () => navigator.clipboard.writeText(sel) }] : []),
    { label: "Pegar", hint: "Ctrl+V", run: () => pasteInto(tab) },
    { label: "Buscar", hint: "Ctrl+Shift+F", run: openFind },
    { label: "Limpiar", run: () => tab.term.clear() },
    "-",
    tab.info.remote === "whatsapp"
      ? { label: "Dejar de seguirla por WhatsApp", run: () => follow(tab, false) }
      : { label: "Seguirla por WhatsApp", hint: "me voy", run: () => follow(tab, true) },
    { label: "Renombrar pestaña", run: () => rename(tab) },
    { label: "Nueva terminal aquí", hint: "Ctrl+Shift+T", run: () => newTab({ cwd: tab.info.cwd }) },
    { label: "Claude Code aquí", run: () => newTab({ kind: "claude", cwd: tab.info.cwd }) },
    "-",
    { label: "Cerrar pestaña", hint: "Ctrl+Shift+W", run: () => closeTab(tab) },
  ]);
}

function rename(tab) {
  const name = prompt("Nombre de la pestaña", tab.info.title);
  if (name && name.trim()) post(`/api/term/${tab.id}/title`, { text: name.trim() }).catch(() => {});
}

let toastTimer;
function toast(msg, ok) {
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
  T.root.addEventListener("click", (e) => {
    const t = e.target.closest("[data-t],[data-tab],[data-close],[data-place],[data-unpin],[data-cd],[data-here],.tv-row");
    if (!t) return;
    if (t.dataset.close) { e.stopPropagation(); return closeTab(T.tabs.find((x) => x.id === t.dataset.close)); }
    if (t.dataset.tab) return activate(T.tabs.find((x) => x.id === t.dataset.tab));
    if (t.dataset.unpin) { e.stopPropagation(); T.places = T.places.filter((p) => p !== t.dataset.unpin); save("mark.places", T.places); return browse(T.browse); }
    if (t.dataset.place) { T.follow = false; return browse(t.dataset.place); }
    if (t.dataset.cd) { e.stopPropagation(); return cd(t.dataset.cd); }
    if (t.dataset.here) { e.stopPropagation(); return newTab({ cwd: t.dataset.here }); }
    if (t.classList.contains("tv-row") && t.dataset.path) return t.dataset.dir ? toggleRow(t) : openFile(t.dataset.path);
    switch (t.dataset.t) {
      case "new": return newTab();
      case "newmenu": { const r = t.getBoundingClientRect(); return newMenu(r.left, r.bottom + 4); }
      case "side": T.side = !T.side; save("mark.side", T.side); return applySide();
      case "panel-tabs": return setPanel("tabs");
      case "panel-files": return setPanel("files");
      case "mode": return setMode(T.mode === "mark" ? "term" : "mark");
      case "markx": clearInterval(markPoll); q(".tv-mark").hidden = true; return focusInput();
      case "up": { const p = T.browse && T.browse.replace(/[\\/]+$/, "").replace(/[\\/][^\\/]+$/, ""); if (p && p !== T.browse) { T.follow = false; browse(/^[A-Za-z]:$/.test(p) ? p + "\\" : p); } return; }
      case "pin": {
        const has = T.places.some((p) => p.toLowerCase() === T.browse.toLowerCase());
        T.places = has ? T.places.filter((p) => p.toLowerCase() !== T.browse.toLowerCase()) : [...T.places, T.browse];
        save("mark.places", T.places);
        return browse(T.browse);
      }
      case "follow": T.follow = !T.follow; if (T.follow && T.active) browse(T.active.info.cwd); else browse(T.browse); return;
      case "findx": q(".tv-find").hidden = true; return focusActive();
    }
  });
  T.root.addEventListener("dblclick", (e) => {
    const row = e.target.closest(".tv-row.dir,[data-place]");
    if (row) { e.preventDefault(); return cd(row.dataset.path || row.dataset.place); }
    const tab = e.target.closest("[data-tab]");
    if (tab) rename(T.tabs.find((x) => x.id === tab.dataset.tab));
  });
  T.root.addEventListener("auxclick", (e) => {
    const tab = e.target.closest("[data-tab]");
    if (tab && e.button === 1) closeTab(T.tabs.find((x) => x.id === tab.dataset.tab));
  });
  q(".tv-vtabs").addEventListener("contextmenu", (e) => {
    const el = e.target.closest("[data-tab]");
    if (!el) return;
    e.preventDefault();
    const tab = T.tabs.find((x) => x.id === el.dataset.tab);
    if (tab) paneMenu(tab, e);
  });
  q(".tv-search input").addEventListener("input", (e) => { T.filter = e.target.value; renderTabs(); });
  q(".tv-path").addEventListener("submit", (e) => e.preventDefault());
  q(".tv-path input").addEventListener("keydown", async (e) => {
    if (e.key !== "Enter") return;
    e.preventDefault();
    let p = e.target.value.trim();
    if (p.startsWith("~")) p = HOME + p.slice(1);
    if (!p) return;
    const r = await api(`/api/fs/resolve?cwd=${encodeURIComponent(T.browse || HOME)}&path=${encodeURIComponent(p)}`).catch(() => ({ exists: false }));
    if (!r.exists) return toast("No existe: " + p);
    if (!r.dir) return openFile(r.path);
    if (e.ctrlKey) cd(r.path); else { T.follow = false; browse(r.path); }
  });
  const ta = q(".tv-in textarea");
  ta.addEventListener("keydown", inputKey);
  ta.addEventListener("input", grow);
  q(".tv-in").addEventListener("submit", (e) => { e.preventDefault(); submit(); });
  q(".tv-in").addEventListener("mousedown", (e) => { if (!e.target.closest("textarea,button")) { e.preventDefault(); ta.focus(); } });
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
  setInterval(refreshTree, 4000);
  addEventListener("focus", refreshTree);
  const find = q(".tv-find input");
  find.addEventListener("keydown", (e) => {
    if (e.key === "Escape") { q(".tv-find").hidden = true; focusActive(); return; }
    if (e.key === "Enter" && T.active) {
      const opts = { decorations: { matchOverviewRuler: "#7aa7ff", activeMatchColorOverviewRuler: "#e8b86a", matchBackground: "#24324a", activeMatchBackground: "#5a4520" } };
      if (e.shiftKey) T.active.search.findPrevious(find.value, opts); else T.active.search.findNext(find.value, opts);
    }
  });
  const grip = q(".tv-grip");
  grip.addEventListener("mousedown", (e) => {
    e.preventDefault();
    const split = q(".tv-split").getBoundingClientRect();
    const move = (ev) => { T.edWidth = Math.min(0.8, Math.max(0.2, (split.right - ev.clientX) / split.width)); applyEdWidth(); };
    const up = () => { document.removeEventListener("mousemove", move); document.removeEventListener("mouseup", up); save("mark.edWidth", T.edWidth); refit(); };
    document.addEventListener("mousemove", move);
    document.addEventListener("mouseup", up);
  });
  grip.addEventListener("dblclick", () => { T.edWidth = 0.46; applyEdWidth(); save("mark.edWidth", T.edWidth); refit(); });
  new ResizeObserver(() => refit()).observe(q(".tv-stack"));
  document.addEventListener("keydown", (e) => { if (T.root.offsetParent && !e.target.closest(".xterm,.tv-in,.cm-editor") && globalKey(e)) e.stopPropagation(); }, true);
  addEventListener("beforeunload", (e) => { if (T.editor.hasDirty()) { e.preventDefault(); e.returnValue = ""; } });
}

// ---------- entry ----------
async function mount(el) {
  if (T.mounted) return;
  T.mounted = true;
  T.root = el;
  document.documentElement.style.setProperty("--term-font", FONT);
  layout();
  try { await Promise.all([document.fonts.load(`14px "Cascadia Mono"`), document.fonts.load(`14px "Mark Symbols"`, "\uf07b")]); } catch (e) {}
  let r;
  try { r = await api("/api/term"); } catch (e) { q(".tv-stack").innerHTML = `<div class="tv-off">Las terminales no están disponibles: ${esc(e.message)}</div>`; return; }
  HOME = r.home; T.shells = r.shells || [];
  renderInput();
  for (const info of r.terms) bind(makeTab(), info); // the page reloaded: the terminals are still there
  if (T.tabs.length) activate(T.tabs[T.tabs.length - 1]);
  else await newTab();
  if (T.panel === "files" && T.side) browse((T.active && T.active.info.cwd) || HOME);
}

function show() { if (T.mounted) { refit(); setTimeout(focusInput, 0); } }

// focusMark is Ctrl+K in this view: the one input, talking to Mark.
function focusMark() { if (T.mounted) setMode("mark"); }

window.MarkTerm = { mount, show, openFile, focusMark, newTab: (o) => newTab(o), get tabs() { return T.tabs.map((t) => t.info); } };
