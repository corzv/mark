// Finds the files a terminal's output talks about. Kept apart from the view, and
// free of the page, so web/test can check it on its own.
//
// Tools print positions in many ways (the ones VS Code reads too):
//   a.go:12:5   a.go:12:5-9   a.go(12,5)   a.go#L12   "a.go", line 12, col 5   a.go on line 12
const SUFFIX = [
  /^:(\d+)(?:[:.](\d+))?(?:-\d+(?:[:.]\d+)?)?/,
  /^\((\d+)(?:[,:]\s?(\d+))?\)/,
  /^\[(\d+)(?:[,:]\s?(\d+))?\]/,
  /^#L?(\d+)(?:C(\d+))?(?:-L?\d+(?:C\d+)?)?/,
  /^,? (?:on )?line:? (\d+)(?:,? (?:col(?:umn)?|char(?:acter)?):? (\d+))?/i,
];
const KNOWN = /^(?:Makefile|Dockerfile|Containerfile|LICENSE|README|CHANGELOG|Gemfile|Rakefile|Procfile|Jenkinsfile|CODEOWNERS|\.[a-z][\w-]*(?:rc|ignore|attributes|config|env))$/;
const PAIRS = { ")": "(", "]": "[", "}": "{" };
const count = (s, c) => s.split(c).length - 1;

function suffix(rest) {
  for (const re of SUFFIX) {
    const m = re.exec(rest);
    if (m) return { length: m[0].length, line: +m[1], col: +(m[2] || 0) };
  }
  return { length: 0, line: 0, col: 0 };
}

const fromURL = (p) => { if (!/^file:\/\//i.test(p)) return p; try { return decodeURIComponent(p.replace(/^file:\/\/(?:localhost)?\/?(?=[A-Za-z]:)/i, "").replace(/^file:\/\//i, "")); } catch (e) { return p; } };

function pathLike(p) {
  if (!/[\w]/.test(p) || p.length > 1000 || /^[a-z][a-z0-9+.-]*:\/\//i.test(p) && !/^file:/i.test(p)) return false;
  if (/^v?\d+(?:\.\d+)*$/.test(p) || /^\d+[\\/]\d+([\\/]\d+)?$/.test(p)) return false; // versions, 3/4, dates
  if (/^-/.test(p)) return false; // a flag
  return /[\\/]/.test(p) || KNOWN.test(p) || /^[^@]*[\w)\]-]\.[A-Za-z][A-Za-z0-9]{0,9}$/.test(p);
}

// findPaths lists what may be a file in text: {index, length, path, line, col,
// tries}. tries are other readings (a git diff's a/ and b/, a path with spaces
// not in quotes), used when path does not exist; each may cover more text.
export function findPaths(text) {
  if (text.length > 12000) return [];
  const out = [], taken = [];
  const free = (a, b) => !taken.some(([x, y]) => a < y && b > x);
  const add = (index, end, path, s, tries = []) => { out.push({ index, length: end - index, path: fromURL(path), line: s.line, col: s.col, tries }); taken.push([index, end]); };
  for (const m of text.matchAll(/[a-z][a-z0-9+.-]{0,30}:\/\/[^\s"'<>`]+/gi)) if (!/^file:/i.test(m[0])) taken.push([m.index, m.index + m[0].length]);
  for (const m of text.matchAll(/(["'`])((?:(?!\1).){2,400})\1/g)) {
    const p = m[2];
    if (!pathLike(p) || /^\s|\s$|[<>|*?"]/.test(p) || /\s/.test(p) && !/[\\/]/.test(p) || !free(m.index, m.index + m[0].length)) continue;
    const inner = /^(.+?)(:\d+(?::\d+)?)$/.exec(p);
    if (inner) { add(m.index + 1, m.index + 1 + p.length, inner[1], suffix(inner[2])); continue; }
    const end = m.index + m[0].length, s = suffix(text.slice(end));
    add(m.index + 1, s.length ? end + s.length : end - 1, p, s);
  }
  const re = /(?:file:\/\/\/?)?(?:[A-Za-z]:(?=[\\/]))?(?:(?![([{][A-Za-z]:[\\/])[^\s"'`<>|?*:,;=])+/gi;
  for (let m; (m = re.exec(text));) {
    let start = m.index, tok = m[0];
    // file.ts(12,5) and file.ts[12]: the position is not part of the name.
    const pos = /^(.*?[\w)\]])(?=\(\d+(?:,|\)|$)|\[\d+(?:,|\]$))/.exec(tok), hash = /^(.+?\w)#L?\d/.exec(tok);
    if (pos) tok = pos[1]; else if (hash) tok = hash[1];
    while (/^[([{]/.test(tok) && !tok.includes({ "(": ")", "[": "]", "{": "}" }[tok[0]])) { tok = tok.slice(1); start++; }
    if (/^[([{].*[)\]}]$/.test(tok) && !/[\\/]/.test(tok[1])) { tok = tok.slice(1, -1); start++; }
    let cut = tok.length;
    for (;;) {
      const c = tok[cut - 1];
      if (cut > 1 && (/[.!…]/.test(c) || PAIRS[c] && count(tok.slice(0, cut), c) > count(tok.slice(0, cut), PAIRS[c]))) cut--; else break;
    }
    tok = tok.slice(0, cut);
    if (!tok || !pathLike(tok) || !free(start, start + tok.length)) continue;
    const s = suffix(text.slice(start + tok.length)), end = start + tok.length + s.length;
    const tries = [];
    if (/^[ab]\//.test(tok)) tries.push({ path: tok.slice(2), length: end - start, line: s.line, col: s.col });
    // C:\Program Files\x: try the longest reading first.
    if (/^(?:[A-Za-z]:[\\/]|~[\\/]|\.{1,2}[\\/])/.test(tok)) {
      const more = /^[^"'`<>|?*:]+/.exec(text.slice(start + 2));
      const whole = more ? text.slice(start, start + 2 + more[0].length).trimEnd() : tok;
      const ends = [...whole.matchAll(/\S(?=\s|$)/g)].map((x) => x.index + 1).filter((e) => e > tok.length).slice(0, 5).reverse();
      for (const e of ends) { const p = whole.slice(0, e).replace(/[.,;)]+$/, ""), q = suffix(text.slice(start + p.length)); tries.push({ path: p, length: p.length + q.length, line: q.line, col: q.col }); }
    }
    add(start, end, tok, s, tries);
    re.lastIndex = Math.max(re.lastIndex, end);
  }
  return out.sort((a, b) => a.index - b.index).slice(0, 24);
}

// joined reads the whole line that row y (0-based) is part of, however many rows
// it wrapped over, and where on the screen each of its characters is.
export function joined(buf, y) {
  let from = y, to = y;
  while (from > 0 && y - from < 20 && buf.getLine(from) && buf.getLine(from).isWrapped) from--;
  while (to - y < 20 && buf.getLine(to + 1) && buf.getLine(to + 1).isWrapped) to++;
  let text = "";
  const at = []; // for each character: [column, row], 1-based
  for (let r = from; r <= to; r++) {
    const l = buf.getLine(r);
    if (!l) break;
    for (let x = 0; x < l.length; x++) {
      const c = l.getCell(x);
      if (!c || !c.getWidth()) continue; // the second half of a wide character
      const ch = c.getChars() || " ";
      for (let i = 0; i < ch.length; i++) at.push([x + 1, r + 1, c.getWidth()]);
      text += ch;
    }
  }
  return { text: text.trimEnd(), at };
}
