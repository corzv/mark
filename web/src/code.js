// How code looks: each piece in the color of what it does (tk-… classes, which
// take their colors from the palette chosen in the settings), brackets colored
// by how deep they are, parameters told from other names, and indent guides.
import { ViewPlugin, Decoration } from "@codemirror/view";
import { RangeSetBuilder } from "@codemirror/state";
import { HighlightStyle, syntaxTree, syntaxHighlighting, getIndentUnit } from "@codemirror/language";
import { tags as t, highlightCode, tagHighlighter } from "@lezer/highlight";

// kw: keywords and operators; def: what introduces a name (const, func, class);
// fn, type, str, num, param, attr, tag, prop, self, com, pun, esc; b1…b4: brackets.
export const PALETTES = {
  monokai: ["Monokai Pro", { kw: "#ff6188", def: "#78dce8", fn: "#a9dc76", type: "#78dce8", str: "#ffd866", num: "#ab9df2", param: "#fc9867", attr: "#78dce8", tag: "#ff6188", prop: "#fcfcfa", self: "#c1c0c0", com: "#8a878b", pun: "#a19fa2", esc: "#ab9df2", text: "#fcfcfa", b1: "#ffd866", b2: "#ab9df2", b3: "#78dce8", b4: "#fc9867" }],
  spectrum: ["Monokai Spectrum", { kw: "#fc618d", def: "#5ad4e6", fn: "#7bd88f", type: "#5ad4e6", str: "#fce566", num: "#a89df0", param: "#fd9353", attr: "#5ad4e6", tag: "#fc618d", prop: "#f7f1ff", self: "#bab6c0", com: "#8b888f", pun: "#a19ea6", esc: "#a89df0", text: "#f7f1ff", b1: "#fce566", b2: "#a89df0", b3: "#5ad4e6", b4: "#fd9353" }],
  ristretto: ["Monokai Ristretto", { kw: "#fd6883", def: "#85dacc", fn: "#adda78", type: "#85dacc", str: "#f9cc6c", num: "#a8a9eb", param: "#f38d70", attr: "#85dacc", tag: "#fd6883", prop: "#fff1f3", self: "#c3b7b8", com: "#948a8b", pun: "#aa9fa0", esc: "#a8a9eb", text: "#fff1f3", b1: "#f9cc6c", b2: "#a8a9eb", b3: "#85dacc", b4: "#f38d70" }],
  dracula: ["Dracula", { kw: "#ff79c6", def: "#ff79c6", fn: "#50fa7b", type: "#8be9fd", str: "#f1fa8c", num: "#bd93f9", param: "#ffb86c", attr: "#50fa7b", tag: "#ff79c6", prop: "#f8f8f2", self: "#bd93f9", com: "#8292c4", pun: "#c9c9c5", esc: "#ff79c6", text: "#f8f8f2", b1: "#f1fa8c", b2: "#ff79c6", b3: "#8be9fd", b4: "#ffb86c" }],
  modern: ["VS Code Dark Modern", { kw: "#c586c0", def: "#569cd6", fn: "#dcdcaa", type: "#4ec9b0", str: "#ce9178", num: "#b5cea8", param: "#9cdcfe", attr: "#9cdcfe", tag: "#569cd6", prop: "#9cdcfe", self: "#569cd6", com: "#7ba668", pun: "#d4d4d4", esc: "#d7ba7d", text: "#d4d4d4", b1: "#ffd700", b2: "#da70d6", b3: "#179fff", b4: "#ffd700" }],
};

const ROLES = [
  [[t.keyword, t.modifier, t.operatorKeyword, t.controlKeyword, t.moduleKeyword, t.operator], "kw"],
  [[t.definitionKeyword], "def"],
  [[t.string, t.special(t.string), t.attributeValue], "str"],
  [[t.escape, t.regexp, t.special(t.brace)], "esc"],
  [[t.number, t.unit, t.bool, t.null, t.atom, t.color, t.constant(t.variableName), t.constant(t.name)], "num"],
  [[t.comment, t.lineComment, t.blockComment, t.docComment], "com"],
  [[t.self, t.standard(t.variableName)], "self"],
  [[t.propertyName, t.labelName], "prop"],
  [[t.function(t.variableName), t.function(t.propertyName), t.function(t.definition(t.variableName)), t.function(t.definition(t.propertyName)), t.macroName], "fn"],
  [[t.typeName, t.className, t.namespace, t.standard(t.typeName), t.definition(t.typeName), t.definition(t.className)], "type"],
  [[t.attributeName], "attr"],
  [[t.tagName], "tag"],
  [[t.angleBracket, t.bracket, t.punctuation, t.separator, t.derefOperator], "pun"],
  [[t.heading], "h"], [[t.link], "link"], [[t.url], "url"], [[t.emphasis], "em"], [[t.strong], "b"], [[t.strikethrough], "s"], [[t.monospace], "mono"], [[t.quote], "quote"],
  [[t.meta, t.processingInstruction, t.contentSeparator], "pun"],
  [[t.invalid], "bad"],
];
// Keys in data (YAML, JSON) and CSS are what one looks for: they stand out.
export const style = HighlightStyle.define(ROLES.map(([tag, c]) => ({ tag, class: "tk-" + c })));
const forPages = tagHighlighter(ROLES.map(([tag, c]) => ({ tag, class: "tk-" + c })));

export const CODE_CSS = `
.tk-kw{color:var(--c-kw)}.tk-def,.tk-type{color:var(--c-type);font-style:var(--c-it)}.tk-def{color:var(--c-def)}
.tk-str{color:var(--c-str)}.tk-esc{color:var(--c-esc)}.tk-num{color:var(--c-num)}.tk-com{color:var(--c-com);font-style:var(--c-it)}
.tk-self{color:var(--c-self);font-style:var(--c-it)}.tk-prop{color:var(--c-prop)}.tk-fn{color:var(--c-fn)}.tk-tag{color:var(--c-tag)}
.tk-attr{color:var(--c-attr);font-style:var(--c-it)}.tk-pun{color:var(--c-pun)}
.keys .tk-prop{color:var(--c-tag);font-style:var(--c-it)}.keys .tk-fn{color:var(--c-fn)}
.tk-h{color:var(--c-str);font-weight:700}.tk-link{color:var(--c-tag)}.tk-url{color:var(--c-fn);text-decoration:underline;text-underline-offset:3px}
.tk-em{font-style:italic}.tk-b{font-weight:700}.tk-s{text-decoration:line-through}.tk-mono{color:var(--c-param)}.tk-quote{color:var(--c-com);font-style:var(--c-it)}
.tk-bad{color:#ff6188;text-decoration:underline wavy}
.cm-content .tk-fn *{color:var(--c-fn)}.cm-content .tk-type *{color:var(--c-type);font-style:var(--c-it)}.cm-content .tk-num *{color:var(--c-num)}
.tk-param,.tk-param *{color:var(--c-param);font-style:var(--c-it)}
body:not(.no-brackets) .tk-b1,body:not(.no-brackets) .tk-b1 *{color:var(--c-b1)}body:not(.no-brackets) .tk-b2,body:not(.no-brackets) .tk-b2 *{color:var(--c-b2)}
body:not(.no-brackets) .tk-b3,body:not(.no-brackets) .tk-b3 *{color:var(--c-b3)}body:not(.no-brackets) .tk-b4,body:not(.no-brackets) .tk-b4 *{color:var(--c-b4)}
body:not(.no-guides) .cm-guided{background-image:repeating-linear-gradient(to right,rgba(252,252,250,.11) 0 1px,transparent 1px var(--gu));background-size:var(--gw) 100%;background-repeat:no-repeat;background-position:6px 0}
`;

export const vars = (name, italics) => Object.entries((PALETTES[name] || PALETTES.monokai)[1]).map(([k, v]) => `--c-${k}:${v}`).join(";") + `;--c-it:${italics === false ? "normal" : "italic"}`;

// paint puts the choices in effect, in everything open.
export function paint({ codeColors, italics, brackets, guides }) {
  let el = document.getElementById("code-colors");
  if (!el) { el = document.createElement("style"); el.id = "code-colors"; document.head.append(el); }
  el.textContent = `:root{${vars(codeColors, italics)}}${CODE_CSS}`;
  document.body.classList.toggle("no-brackets", brackets === false);
  document.body.classList.toggle("no-guides", guides === false);
  for (const f of document.querySelectorAll("iframe.vw-md")) { const s = f.contentDocument && f.contentDocument.getElementById("code-colors"); if (s) s.textContent = el.textContent; }
}

const esc = (s) => s.replace(/[&<>"]/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;" }[c]));
// colored is code as HTML, for a page with no editor.
export function colored(code, support) {
  const lang = support && support.language;
  if (!lang || code.length > 200000) return esc(code);
  let out = "";
  highlightCode(code, lang.parser.parse(code), forPages, (s, c) => { out += c ? `<span class="${c}">${esc(s)}</span>` : esc(s); }, () => { out += "\n"; });
  return out;
}

// ---------- structure ----------
const OPEN = { "(": ")", "[": "]", "{": "}", "#{": "}", "${": "}", InterpolationStart: "InterpolationEnd" }, CLOSE = new Set(["}", ")", "]", "InterpolationEnd"]);
const FUNCS = new Set(["FunctionDeclaration", "FunctionExpression", "ArrowFunction", "MethodDeclaration", "FunctionDecl", "MethodDecl", "FunctionLiteral", "FunctionDefinition", "LambdaExpression", "FunctionItem", "ClosureExpression"]);
const PARAMS = ["ParamList", "Parameters"];
const NAMES = new Set(["VariableName", "VariableDefinition", "DefName", "Identifier", "BoundIdentifier"]);
const CALLS = new Set(["CallExpr", "CallExpression"]), MEMBERS = new Set(["SelectorExpr", "MemberExpression", "FieldExpression", "ScopedIdentifier"]);
const NAMED = new Set([...NAMES, "PropertyName", "PropertyDefinition", "FieldName", "FieldIdentifier"]);
const mark = {}, cls = (c) => mark[c] || (mark[c] = Decoration.mark({ class: c }));

// calledOf is the name a call uses, and namedOf the one a method is given.
function calledOf(call) { let n = call.firstChild; if (n && MEMBERS.has(n.name)) n = n.lastChild; return n && NAMED.has(n.name) ? n : null; }
const namedOf = (fn) => fn.getChild("PropertyDefinition") || fn.getChild("FieldName") || fn.getChild("DefName");

// paramsOf are the names a function takes. A default value or a type is not one.
function paramsOf(fn, doc) {
  const out = new Set();
  for (const kind of PARAMS) for (const list of fn.getChildren(kind)) {
    const python = !list.getChild("VariableDefinition") && fn.type.name !== "FunctionItem" && list.getChildren("VariableName");
    if (python) for (const n of python) { if (!n.prevSibling || n.prevSibling.name !== "AssignOp") out.add(doc.sliceString(n.from, n.to)); }
    list.cursor().iterate((n) => { if (n.name === "VariableDefinition" || n.name === "DefName" || n.name === "BoundIdentifier") out.add(doc.sliceString(n.from, n.to)); else if (FUNCS.has(n.name)) return false; });
  }
  return out;
}
const bracketed = (n) => { for (let c = n.firstChild, i = 0; c && i < 4; c = c.nextSibling, i++) if (OPEN[c.name]) return true; return false; };

const structure = ViewPlugin.fromClass(class {
  constructor(view) { this.tree = null; this.draw(view); }
  update(u) { if (u.docChanged || u.viewportChanged || syntaxTree(u.state) !== this.tree) this.draw(u.view); }
  draw(view) {
    const tree = this.tree = syntaxTree(view.state), doc = view.state.doc, found = [], depths = new Map();
    const depth = (n) => { // how many brackets are around what is inside n
      if (!n) return 0;
      const k = n.from + ":" + n.to + ":" + n.name;
      if (!depths.has(k)) { depths.set(k, 0); depths.set(k, depth(n.parent) + (bracketed(n) ? 1 : 0)); }
      return depths.get(k);
    };
    for (const { from, to } of view.visibleRanges) {
      const fns = [];
      tree.iterate({
        from, to,
        enter: (n) => {
          const add = (x, c) => { if (x) found.push([x.from, x.to, c]); };
          if (FUNCS.has(n.name)) { fns.push(paramsOf(n.node, doc)); add(namedOf(n.node), "tk-fn"); }
          else if (CALLS.has(n.name)) add(calledOf(n.node), "tk-fn");
          else if (n.name === "NewExpression") add(n.node.getChild("VariableName") || (n.node.getChild("InstantiationExpression") || n.node).getChild("VariableName"), "tk-type");
          else if (n.name === "TypeDef") for (const x of n.node.getChildren("VariableName")) add(x, "tk-type"); // Python's
          else if (n.name === "ClassDeclaration") add(n.node.getChild("VariableName"), "tk-type"); // what it extends
          else if (OPEN[n.name] || CLOSE.has(n.name)) found.push([n.from, n.to, "tk-b" + ((Math.max(1, depth(n.node.parent)) - 1) % 4 + 1)]);
          else if (NAMES.has(n.name) && n.to - n.from < 80) { const s = doc.sliceString(n.from, n.to); if (fns.some((p) => p.has(s))) add(n, "tk-param"); else if (/^[A-Z][A-Z0-9_]+$/.test(s)) add(n, "tk-num"); }
        },
        leave: (n) => { if (FUNCS.has(n.name)) fns.pop(); },
      });
    }
    found.sort((a, b) => a[0] - b[0] || a[1] - b[1]);
    const b = new RangeSetBuilder();
    let last = -1;
    for (const [from, to, c] of found) if (from >= last && to > from) { b.add(from, to, cls(c)); last = to; }
    this.decorations = b.finish();
  }
}, { decorations: (v) => v.decorations });

// guides draws a thin line at each level of indentation, through blank lines too.
const lineAt = {};
const guides = ViewPlugin.fromClass(class {
  constructor(view) { this.draw(view); }
  update(u) { if (u.docChanged || u.viewportChanged || u.startState.tabSize !== u.state.tabSize || getIndentUnit(u.startState) !== getIndentUnit(u.state)) this.draw(u.view); }
  draw(view) {
    const { doc, tabSize } = view.state, unit = Math.max(1, getIndentUnit(view.state)), b = new RangeSetBuilder();
    const wide = (s) => { let n = 0; for (const c of s) { if (c === " ") n++; else if (c === "\t") n += tabSize - n % tabSize; else return n; } return -1; };
    const near = (i, step) => { for (let k = 0; k < 200 && i >= 1 && i <= doc.lines; k++, i += step) { const w = wide(doc.line(i).text); if (w >= 0) return w; } return 0; };
    let done = 0;
    for (const { from, to } of view.visibleRanges) {
      for (let i = Math.max(done + 1, doc.lineAt(from).number); i <= doc.lines; i++) {
        const l = doc.line(i);
        if (l.from > to) break;
        done = i;
        let w = l.length > 5000 ? 0 : wide(l.text);
        if (w < 0) w = Math.min(near(i - 1, -1), near(i + 1, 1));
        const n = Math.ceil(w / unit);
        if (n > 0) { const k = n + "/" + unit; b.add(l.from, l.from, lineAt[k] || (lineAt[k] = Decoration.line({ class: "cm-guided", attributes: { style: `--gw:${n * unit}ch;--gu:${unit}ch` } }))); }
      }
    }
    this.decorations = b.finish();
  }
}, { decorations: (v) => v.decorations });

export const codeLook = [syntaxHighlighting(style), structure, guides];
