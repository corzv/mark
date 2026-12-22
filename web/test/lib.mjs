// Opens Mark's window on a throwaway server (test/server) in a real browser.
import { chromium } from "playwright-core";
import { spawn, spawnSync } from "node:child_process";
import readline from "node:readline";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { fileURLToPath } from "node:url";

export const here = path.dirname(fileURLToPath(import.meta.url));
export const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
export const has = (exe) => spawnSync("where", [exe]).status === 0;

let exe = process.env.MARK_TEST_SERVER; // built already
export function server() {
  if (exe) return exe;
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), "mark-web-test-"));
  exe = path.join(dir, "server.exe");
  const r = spawnSync("go", ["build", "-o", exe, "./web/test/server"], { cwd: path.join(here, "../.."), encoding: "utf8" });
  if (r.status) throw new Error(r.stderr);
  process.on("exit", () => { try { fs.rmSync(dir, { recursive: true, force: true }); } catch (e) {} });
  return exe;
}

// open runs f with a window whose terminal is at its first prompt, in a new
// folder, and fails on any page error or browser dialog.
// With data, Mark's folder, its consoles live apart and restart() kills Mark and
// starts another one.
export async function open({ shell = "pwsh", w = 1440, h = 900, wait = "prompt", data = "" }, f) {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), "mark-win-"));
  const opened = [], problems = [], err = [];
  const start = (build) => { const s = spawn(server(), [dir], { env: { ...process.env, MARK_TEST_SHELL: shell, MARK_TEST_DATA: data, MARK_TEST_BUILD: build }, stdio: ["pipe", "pipe", "pipe"] }); s.stderr.on("data", (d) => err.push(String(d))); return s; };
  let srv = start("one");
  let browser;
  try {
    const url = await new Promise((ok, no) => {
      readline.createInterface({ input: srv.stdout }).on("line", (l) => { if (l.startsWith("URL ")) ok(l.slice(4)); if (l.startsWith("OPEN ")) opened.push(l.slice(5)); });
      srv.on("exit", () => no(new Error("the server ended: " + err.join(""))));
    });
    browser = await chromium.launch({
      ...(process.env.MARK_TEST_BROWSER ? { executablePath: process.env.MARK_TEST_BROWSER } : { channel: "msedge" }), headless: true, timeout: 20000,
      args: ["--use-gl=angle", "--use-angle=d3d11", "--enable-gpu-rasterization", "--ignore-gpu-blocklist"],
    });
    const ctx = await browser.newContext({ viewport: { width: w, height: h }, permissions: ["clipboard-read", "clipboard-write"] });
    const page = await ctx.newPage();
    page.setDefaultTimeout(8000);
    page.on("pageerror", (e) => problems.push(e.stack));
    page.on("dialog", (d) => { problems.push("a browser dialog: " + d.message()); d.dismiss(); });
    await page.goto(url, { timeout: 15000 });
    await page.keyboard.press("Escape");
    const until = async (g, what = g.toString(), ms = 15000) => { for (const t = Date.now(); Date.now() - t < ms; await sleep(50)) if (await g()) return; throw new Error("never happened: " + what); };
    const text = () => page.evaluate(() => (MarkTerm.text() || {}).text || "");
    const state = () => page.evaluate(() => (MarkTerm.tabs[0] || {}).state);
    const input = page.locator(".tv-in textarea");
    const x = {
      page, dir, opened, until, text, state, input,
      restart: async (build, away) => { const gone = new Promise((r) => srv.once("exit", r)); srv.kill(); await gone; await sleep(away); srv = start(build); },
      focus: () => page.evaluate(() => { const a = document.activeElement; return a.closest(".xterm") ? "terminal" : a.closest(".tv-in") ? "input" : a.closest(".cm-editor") ? "editor" : a.tagName; }),
      run: async (cmd) => { await input.click(); await page.keyboard.type(cmd); await page.keyboard.press("Enter"); },
      file: (name, data) => { const p = path.join(dir, name); fs.mkdirSync(path.dirname(p), { recursive: true }); fs.writeFileSync(p, data); return p; },
      paste: (t) => page.evaluate((t) => { const d = new DataTransfer(); d.setData("text/plain", t); document.activeElement.dispatchEvent(new ClipboardEvent("paste", { clipboardData: d, bubbles: true, cancelable: true })); }, t),
      shot: (name) => process.env.MARK_TEST_SHOTS ? page.screenshot({ path: path.join(process.env.MARK_TEST_SHOTS, name + ".png") }) : null,
    };
    // keys starts the program that writes down what it gets.
    x.keys = async (how = "") => {
      const log = path.join(dir, "keys.log");
      await x.run(`node "${path.join(here, "keys.mjs").replace(/\\/g, "/")}" "${log.replace(/\\/g, "/")}" ${how}`);
      const got = () => (fs.existsSync(log) ? fs.readFileSync(log, "utf8").split("\n").filter(Boolean).map((l) => JSON.parse(l)).join("") : "");
      return { got, ready: () => until(async () => (await text()).includes("READY"), "the program starts") };
    };
    await page.waitForSelector(".tv-in textarea");
    if (wait) await until(async () => (await state()) === wait, "the first " + wait);
    try { await f(x); } catch (e) { await x.shot("failed-" + shell); throw e; }
    if (problems.length) throw new Error(problems.join("\n"));
  } finally {
    if (browser) await Promise.race([browser.close().catch(() => {}), sleep(5000)]);
    srv.stdin.end();
    await Promise.race([new Promise((r) => (srv.exitCode != null ? r() : srv.on("exit", r))), sleep(6000)]);
    srv.kill();
    try { fs.rmSync(dir, { recursive: true, force: true }); } catch (e) {}
  }
}
