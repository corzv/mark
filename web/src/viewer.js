// What the editor shows in place of text: pictures (zoom, drag), PDFs, video,
// audio and rendered Markdown.
import { marked } from "marked";
import { esc } from "./editor.js";
import { extOf } from "./prefs.js";
import { colored } from "./code.js";
import { blockLang } from "./langs.js";

const IMG = /^(png|jpe?g|gif|webp|avif|bmp|ico|svg)$/, VIDEO = /^(mp4|m4v|webm|mov|mkv)$/, AUDIO = /^(mp3|wav|ogg|opus|flac|m4a|aac)$/;
export const isMarkdown = (p) => /^mdx?$|^markdown$/.test(extOf(p));
const raw = (path, stamp) => `/api/fs/raw?path=${encodeURIComponent(path)}&v=${encodeURIComponent(stamp || "")}`;
const kb = (n) => (n < 1024 ? n + " B" : n < 1 << 20 ? (n / 1024).toFixed(1) + " KB" : (n / (1 << 20)).toFixed(1) + " MB");

// view draws f in host. on.status(text) says what it is; on.link(href) opens a
// link of a Markdown page; on.read() gives a Markdown file's text; on.live()
// says whether it is still wanted; on.scroll() that the page moved; on.side:
// it goes beside the text, which keeps the keyboard.
export async function view(host, f, on) {
  const ext = extOf(f.path), url = raw(f.path, f.mtime);
  on.status("");
  if (IMG.test(ext)) return picture(host, url, f, on);
  if (ext === "pdf") { host.innerHTML = `<iframe class="vw-doc" title="${esc(f.path)}" src="${esc(url)}"></iframe>`; return; }
  if (VIDEO.test(ext) || AUDIO.test(ext)) {
    const tag = VIDEO.test(ext) ? "video" : "audio";
    host.innerHTML = `<div class="vw-media"><${tag} controls src="${esc(url)}"></${tag}></div>`;
    host.querySelector(tag).onerror = () => { host.innerHTML = `<div class="vw-no">This file's format doesn't play here. Open it with another app.</div>`; };
    return;
  }
  if (isMarkdown(f.path)) return page(host, f, on);
  host.innerHTML = `<div class="vw-no">No preview for this kind of file.</div>`;
}

function picture(host, url, f, on) {
  host.innerHTML = `<div class="vw-img" tabindex="0"><img alt="${esc(f.path)}" draggable="false"></div>`;
  const box = host.firstChild, img = box.firstChild;
  let k = 0, x = 0, y = 0; // k: 0 fits the window
  const fit = () => Math.min(1, (box.clientWidth - 48) / img.naturalWidth, (box.clientHeight - 48) / img.naturalHeight) || 1;
  const draw = () => {
    const z = k || fit();
    img.style.width = img.naturalWidth * z + "px";
    img.style.transform = `translate(calc(-50% + ${x}px), calc(-50% + ${y}px))`;
    img.classList.toggle("px", z >= 3);
    on.status(`${img.naturalWidth} × ${img.naturalHeight}`, `${Math.round(z * 100)}%`, f.size ? kb(f.size) : "");
  };
  const zoom = (by, cx = 0, cy = 0) => {
    const was = k || fit();
    k = Math.max(0.05, Math.min(40, was * by));
    x = cx - (cx - x) * (k / was); y = cy - (cy - y) * (k / was);
    draw();
  };
  img.onload = draw;
  img.onerror = () => { host.innerHTML = `<div class="vw-no">This picture could not be read.</div>`; };
  img.src = url;
  box.addEventListener("wheel", (e) => { e.preventDefault(); e.stopPropagation(); const r = box.getBoundingClientRect(); zoom(e.deltaY < 0 ? 1.15 : 1 / 1.15, e.clientX - r.left - r.width / 2, e.clientY - r.top - r.height / 2); }, { passive: false });
  box.addEventListener("dblclick", () => { k = k ? 0 : 1; x = y = 0; draw(); });
  box.addEventListener("pointerdown", (e) => {
    if (e.button) return;
    const x0 = e.clientX - x, y0 = e.clientY - y;
    box.setPointerCapture(e.pointerId); box.classList.add("drag");
    box.onpointermove = (m) => { x = m.clientX - x0; y = m.clientY - y0; draw(); };
    box.onpointerup = box.onpointercancel = () => { box.onpointermove = null; box.classList.remove("drag"); };
  });
  box.addEventListener("keydown", (e) => {
    if (e.ctrlKey || e.altKey) return;
    if (e.key === "+" || e.key === "=") zoom(1.25); else if (e.key === "-") zoom(0.8); else if (e.key === "0") { k = x = y = 0; draw(); } else if (e.key === "1") { k = 1; x = y = 0; draw(); } else return;
    e.preventDefault();
  });
  new ResizeObserver(() => { if (img.isConnected && img.naturalWidth && !k) draw(); }).observe(box);
  if (!on.side) box.focus({ preventScroll: true });
}

const PAGE = `body{margin:0;padding:28px 40px 80px;max-width:860px;font:15px/1.65 "Segoe UI",system-ui,sans-serif;color:#e3e2e2;background:#2d2a2e;overflow-wrap:break-word}
h1,h2,h3,h4{color:#fcfcfa;line-height:1.3;margin:1.5em 0 .6em}h1,h2{border-bottom:1px solid #4b484c;padding-bottom:.3em}h1{margin-top:.2em}a{color:#78dce8}img{max-width:100%}
code{font:.9em Consolas,monospace;background:#413e42;border-radius:4px;padding:.15em .35em}pre{background:#262327;border:1px solid #454246;border-radius:8px;padding:14px 16px;overflow:auto}pre code{background:none;padding:0}
blockquote{margin:0;padding:0 1em;border-left:3px solid #5e5b5f;color:#b9b6ba}table{border-collapse:collapse;display:block;overflow:auto}td,th{border:1px solid #555256;padding:6px 12px}hr{border:0;border-top:1px solid #4b484c}
::-webkit-scrollbar{width:10px;height:10px}::-webkit-scrollbar-thumb{background:#555256;border-radius:5px}`;

// page renders Markdown in a frame where nothing runs: a README may carry HTML,
// and Mark's own page can type into the terminals.
async function page(host, f, on) {
  const all = await on.read(), text = all.replace(/^---\r?\n[\s\S]*?\r?\n---\r?\n/, "");
  if (!on.live()) return;
  const old = host.querySelector("iframe.vw-md"), mine = old && old.dataset.path === f.path, top = mine && old.contentWindow ? old.contentWindow.scrollY : 0;
  // Each block is preceded by a mark with its line, to scroll along with the text.
  let line = all.slice(0, all.length - text.length).split("\n").length, html = "";
  for (const t of marked.lexer(text, { gfm: true })) { html += `<i data-l="${line}"></i>` + marked.parser([t]); line += t.raw.split("\n").length - 1; }
  const el = document.createElement("iframe");
  el.className = "vw-doc vw-md"; el.title = f.path; el.dataset.path = f.path;
  el.setAttribute("sandbox", "allow-same-origin"); // no scripts; the links are followed from here
  const doc = new DOMParser().parseFromString(html, "text/html");
  doc.querySelectorAll("script,iframe,object,embed,base,meta,link,form").forEach((n) => n.remove());
  doc.querySelectorAll("*").forEach((n) => { for (const a of [...n.attributes]) if (/^on/i.test(a.name)) n.removeAttribute(a.name); });
  const dir = f.path.replace(/[\\/][^\\/]+$/, "");
  const local = (s) => {
    if (/^(https?:|data:|\/\/)/i.test(s)) return s;
    let p = s.replace(/[?#].*$/, "");
    try { p = decodeURIComponent(p); } catch (e) {}
    return raw(/^([A-Za-z]:|[\\/])/.test(p) ? p : dir + "\\" + p.replace(/\//g, "\\"));
  };
  doc.querySelectorAll("img[src]").forEach((i) => i.setAttribute("src", local(i.getAttribute("src"))));
  // The page is dark whatever Windows says: a picture's dark version is the one.
  doc.querySelectorAll("source[media*='prefers-color-scheme']").forEach((s) => (/dark/.test(s.media) ? s.removeAttribute("media") : s.remove()));
  doc.querySelectorAll("img[srcset],source[srcset]").forEach((i) => i.setAttribute("srcset", i.getAttribute("srcset").split(/,\s+/).map((x) => { const [u, ...size] = x.trim().split(/\s+/); return [local(u), ...size].join(" "); }).join(", ")));
  const used = {}; // headings get the anchors GitHub gives them
  doc.querySelectorAll("h1,h2,h3,h4,h5,h6").forEach((h) => { const id = h.textContent.trim().toLowerCase().replace(/[^\p{L}\p{N}\s_-]/gu, "").replace(/\s/g, "-"); h.id = id in used ? id + "-" + ++used[id] : ((used[id] = 0), id); });
  doc.querySelectorAll("pre>code[class*='language-']").forEach((c) => {
    const l = blockLang(/language-(\S+)/.exec(c.className)[1]);
    if (l) { c.innerHTML = colored(c.textContent, l.support); c.classList.toggle("keys", l.keys); }
  });
  if (mine && old.ready) { patch(old.contentDocument.body, doc.body); return; }
  el.srcdoc = `<!doctype html><meta charset="utf-8"><style>${PAGE}</style><style id="code-colors">${(document.getElementById("code-colors") || {}).textContent || ""}</style><body>${doc.body.innerHTML}`;
  el.onload = () => {
    const d = el.contentDocument;
    if (!d) return;
    el.contentWindow.scrollTo(0, top);
    el.ready = true;
    if (on.scroll) { d.addEventListener("scroll", () => on.scroll(el)); on.drawn(el); }
    d.addEventListener("click", (e) => {
      const a = e.target.closest && e.target.closest("a[href]");
      if (!a) return;
      e.preventDefault();
      const href = a.getAttribute("href");
      if (href.startsWith("#")) { let id = href.slice(1); try { id = decodeURIComponent(id); } catch (x) {} const t = d.getElementById(id); if (t) t.scrollIntoView(); } else on.link(href);
    });
    d.addEventListener("keydown", (e) => { if (e.ctrlKey || e.altKey) { const c = new KeyboardEvent("keydown", { key: e.key, code: e.code, ctrlKey: e.ctrlKey, shiftKey: e.shiftKey, altKey: e.altKey, bubbles: true, cancelable: true }); if (!host.dispatchEvent(c)) e.preventDefault(); } });
  };
  host.replaceChildren(el);
}

// patch changes in a drawn page only the blocks that differ, so nothing blinks
// and the scroll stays while you type.
function patch(now, next) {
  const a = [...now.childNodes], b = [...next.childNodes];
  const mark = (n) => n.nodeName === "I" && n.dataset.l;
  const same = (x, y) => { if (mark(x) && mark(y)) { x.dataset.l = y.dataset.l; return true; } return x.isEqualNode(y); };
  let i = 0, j = 0;
  while (i < a.length && i < b.length && same(a[i], b[i])) i++;
  while (j < a.length - i && j < b.length - i && same(a[a.length - 1 - j], b[b.length - 1 - j])) j++;
  a.slice(i, a.length - j).forEach((n) => n.remove());
  const before = a[a.length - j] || null;
  b.slice(i, b.length - j).forEach((n) => now.insertBefore(now.ownerDocument.importNode(n, true), before));
}

// Where a line of the text is on its page, and which line is at a height.
const marks = (el) => { const d = el.contentDocument, y = el.contentWindow.scrollY; return [[1, 0], ...[...d.querySelectorAll("i[data-l]")].map((m) => [+m.dataset.l, m.getBoundingClientRect().top + y])]; };
function between(list, v, from, to) {
  let i = list.length - 1;
  while (i > 0 && list[i][from] > v) i--;
  const a = list[i], b = list[i + 1];
  return !b || b[from] <= a[from] ? a[to] : a[to] + ((v - a[from]) / (b[from] - a[from])) * (b[to] - a[to]);
}
export const pageTop = (el, line) => between(marks(el), line, 0, 1);
export const pageLine = (el, top) => between(marks(el), top, 1, 0);
