// The languages the editor and the previews know, by file name or by the word
// after a code block's ```.
import { StreamLanguage, LanguageSupport } from "@codemirror/language";
import { EditorView } from "@codemirror/view";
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
import { shell } from "@codemirror/legacy-modes/mode/shell";
import { powerShell } from "@codemirror/legacy-modes/mode/powershell";
import { toml } from "@codemirror/legacy-modes/mode/toml";
import { dockerFile } from "@codemirror/legacy-modes/mode/dockerfile";
import { properties } from "@codemirror/legacy-modes/mode/properties";
import { diff } from "@codemirror/legacy-modes/mode/diff";
import { ruby } from "@codemirror/legacy-modes/mode/ruby";
import { lua } from "@codemirror/legacy-modes/mode/lua";
import { swift } from "@codemirror/legacy-modes/mode/swift";
import { xml } from "@codemirror/legacy-modes/mode/xml";
import { c, cpp, csharp, java, kotlin, dart } from "@codemirror/legacy-modes/mode/clike";

const old = (mode) => () => new LanguageSupport(StreamLanguage.define(mode));
const js = (o) => () => javascript(o);
// [name, words it goes by, how to load it, whether its names are keys]
const LIST = [
  ["JavaScript", "js mjs cjs javascript node", js()], ["JavaScript JSX", "jsx", js({ jsx: true })],
  ["TypeScript", "ts mts cts typescript", js({ typescript: true })], ["TypeScript JSX", "tsx", js({ jsx: true, typescript: true })],
  ["Go", "go golang", go], ["Python", "py pyw python", python], ["Rust", "rs rust", rust],
  ["JSON", "json jsonc json5 webmanifest", json, true], ["Markdown", "md mdx markdown", () => markdown({ codeLanguages: (w) => { const l = known(w); return l ? load(l).language : null; } })],
  ["HTML", "html htm", html], ["Svelte", "svelte", html], ["Vue", "vue", html], ["Astro", "astro", html],
  ["CSS", "css", css, true], ["SCSS", "scss", css, true], ["Less", "less", css, true],
  ["YAML", "yaml yml", yaml, true], ["SQL", "sql", () => sql()],
  ["Shell", "sh bash zsh shell console bashrc zshrc profile", old(shell)], ["PowerShell", "ps1 psm1 psd1 powershell pwsh", old(powerShell)],
  ["TOML", "toml", old(toml), true], ["Dockerfile", "dockerfile docker containerfile", old(dockerFile)],
  ["Settings", "ini conf cfg env properties editorconfig npmrc gitconfig", old(properties), true], ["Diff", "diff patch", old(diff)],
  ["C", "c h", old(c)], ["C++", "cc cpp cxx hpp hh", old(cpp)], ["C#", "cs csharp", old(csharp)], ["Java", "java", old(java)],
  ["Kotlin", "kt kts kotlin", old(kotlin)], ["Dart", "dart", old(dart)], ["Ruby", "rb ruby gemfile rakefile", old(ruby)], ["Lua", "lua", old(lua)],
  ["Swift", "swift", old(swift)], ["XML", "xml svg xaml csproj plist", old(xml)],
];
const BY = new Map(LIST.flatMap((l) => l[1].split(" ").map((w) => [w, l])));
const made = new Map();
function load(l) { if (!made.has(l)) made.set(l, l[2]()); return made.get(l); }
const known = (word) => BY.get((word || "").trim().toLowerCase().split(/[\s,{:]/)[0]);

// fileLang is what a file is written in: {name, keys, extension()}.
export function fileLang(path) {
  const n = path.split(/[\\/]/).pop().toLowerCase();
  // Dockerfile.dev and .env.local go by how they start; go.sum does not.
  const hit = BY.get((/^\.?(env|dockerfile)(?=\.|$)/.exec(n) || [])[1]) || BY.get(n.split(".").pop());
  if (!hit) return { name: "Plain text", keys: false, extension: () => [] };
  return { name: hit[0], keys: !!hit[3], extension: () => [load(hit), ...(hit[3] ? [EditorView.editorAttributes.of({ class: "keys" })] : [])] };
}
// blockLang is a code block's, by its word: {keys, support}, or null.
export function blockLang(word) { const l = known(word); return l ? { keys: !!l[3], support: load(l) } : null; }
