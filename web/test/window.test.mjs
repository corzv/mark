// Files, links, menus and settings.
import test from "node:test";
import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import { open, sleep } from "./lib.mjs";

const PNG = Buffer.from("iVBORw0KGgoAAAANSUhEUgAAAAoAAAAKCAYAAACNMs+9AAAAFUlEQVR42mP8z8BQz0AEYBxVSF+FABJADveWkH6oAAAAAElFTkSuQmCC", "base64");

test("the editor saves, again and again, and keeps line endings", () => open({ shell: "cmd" }, async ({ page, file, until, focus, shot }) => {
  const a = file("a.go", "package a\n\nfunc b() {\n\treturn\n}\n"), c = file("c.txt", "one\r\ntwo\r\n");
  for (const p of [a, c]) {
    await page.evaluate((p) => MarkTerm.openFile(p), p);
    await until(async () => (await focus()) === "editor");
    for (let i = 0; i < 4; i++) {
      await page.keyboard.type("x");
      await page.keyboard.press("Control+s");
      await until(() => fs.readFileSync(p, "utf8").startsWith("x".repeat(i + 1)), `save ${i + 1} of ${p}`);
      await until(async () => (await page.locator(".ed-status").textContent()).includes("Saved"));
      assert.equal(await page.locator(".ed-banner").isVisible(), false);
    }
  }
  assert.equal(fs.readFileSync(c, "utf8"), "xxxxone\r\ntwo\r\n");
  assert.match(await page.locator(".ed-status").textContent(), /CRLF/);
  fs.writeFileSync(c, "new\r\nlines\r\nhere\r\n"); // someone else's change comes in
  await until(async () => (await page.locator(".cm-content").textContent()).includes("lines"));
  await page.evaluate((p) => MarkTerm.openFile(p, 4, 2), a);
  await until(async () => /Ln 4, Col 2.*Tabs: 4/.test(await page.locator(".ed-status").textContent()));
  await shot("editor");
}));

test("previews, and nothing in a README runs", () => open({ shell: "cmd" }, async ({ page, file, until, shot }) => {
  const png = file("pic.png", PNG);
  const md = file("README.md", '# Title\n\n![p](pic.png) [code](src/x.js)\n\n<script>parent.HACK=1</script><img src=x onerror="parent.HACK=1">\n\n| a | b |\n|---|---|\n| 1 | 2 |\n');
  file("src/x.js", "let x;\n");
  await page.evaluate((p) => MarkTerm.openFile(p), png);
  await until(async () => /10 × 10/.test(await page.locator(".ed-status").textContent()), "the picture and its size");
  await page.evaluate((p) => MarkTerm.openFile(p), md);
  await page.locator(".cm-content").press("Control+Shift+V");
  const doc = page.frameLocator("iframe.vw-md");
  await doc.locator("h1", { hasText: "Title" }).waitFor();
  await doc.locator("td", { hasText: "2" }).waitFor();
  await until(() => page.evaluate(() => document.querySelector("iframe.vw-md").contentDocument.images[0].naturalWidth === 10), "its picture");
  await sleep(200);
  assert.equal(await page.evaluate(() => window.HACK), undefined);
  await shot("markdown");
  await doc.locator("a", { hasText: "code" }).click();
  await until(async () => (await page.locator(".cm-content").textContent()).includes("let x"), "its link opens in the editor");
}));

test("the preview beside a README", () => open({ shell: "cmd" }, async ({ page, file, until, shot }) => {
  file("a b/dark.png", PNG); file("light.png", "not a picture");
  const md = file("README.md", '---\nx: 1\n---\n<p align="center"><picture><source media="(prefers-color-scheme: dark)" srcset="a%20b/dark.png"><img src="light.png" width="50"></picture></p>\n\n' + Array.from({ length: 80 }, (_, i) => `## Part ${i}\n\nText ${i}\n\n- one\n- two\n\n`).join(""));
  await page.evaluate((p) => MarkTerm.openFile(p), md);
  await page.locator(".ed-pv").click();
  const doc = page.frameLocator("iframe.vw-md");
  await doc.locator("h2", { hasText: "Part 0" }).waitFor();
  await until(() => page.evaluate(() => document.querySelector("iframe.vw-md").contentDocument.images[0].naturalWidth === 10), "the dark picture");
  const [a, b] = await Promise.all([page.locator(".ed-host").boundingBox(), page.locator(".ed-view").boundingBox()]);
  assert.ok(a.width > 400 && b.width > 400 && Math.abs(a.x + a.width - b.x) < 4 && Math.abs(a.y - b.y) < 3, "side by side");
  // what you type shows, the page stays the same one, and nothing in it runs
  await page.evaluate(() => { document.querySelector("iframe.vw-md").mine = 1; });
  await page.locator(".cm-content").press("Control+End");
  await page.keyboard.type('Typed **now** <img src=x onerror="parent.HACK=1">');
  await doc.locator("strong", { hasText: "now" }).waitFor();
  await sleep(200);
  assert.equal(await page.evaluate(() => window.HACK), undefined);
  assert.equal(await page.evaluate(() => document.querySelector("iframe.vw-md").mine), 1, "not drawn again");
  // both halves scroll together
  const first = () => page.evaluate(() => { const d = document.querySelector("iframe.vw-md").contentDocument; return +[...d.querySelectorAll("h2")].find((h) => h.getBoundingClientRect().bottom > 0).textContent.slice(5); });
  const text = () => page.evaluate(() => { const top = document.querySelector(".cm-scroller").getBoundingClientRect().top; const l = [...document.querySelectorAll(".cm-line")].find((x) => x.getBoundingClientRect().bottom > top && /^## Part/.test(x.textContent)); return +l.textContent.slice(8); });
  const near = async () => Math.abs((await first()) - (await text())) <= 1;
  await page.locator(".cm-scroller").hover(); await page.mouse.wheel(0, -4000); await sleep(400);
  assert.ok((await text()) < 70); await until(near, "the page follows the text", 4000);
  await page.locator("iframe.vw-md").hover(); await page.mouse.wheel(0, -3000); await sleep(400);
  await until(near, "the text follows the page", 4000);
  await shot("side");
  assert.equal(await page.locator(".ed-sn").textContent(), "Preview README.md");
  await page.locator(".ed-sh [data-e=close]").click();
  await until(async () => !(await page.locator(".ed-view").isVisible()), "it closes");
  // asked for from anywhere, it is the same panel and never another tab
  const tabs = await page.locator("[data-close]").count();
  await page.evaluate((p) => MarkTerm.openFile(p, 0, 0, "preview"), md);
  await doc.locator("h2", { hasText: "Part 0" }).waitFor();
  assert.ok(await page.locator(".cm-content").isVisible());
  assert.equal(await page.locator("[data-close]").count(), tabs);
}));

test("links in the output", () => open({ shell: "cmd", w: 900 }, async ({ page, dir, file, run, until, text, state, opened, shot }) => {
  file("src/deep/some-long-folder-name/another-long-folder-name/main.go", "1\n2\n3\n4\n");
  const long = path.join(dir, "src\\deep\\some-long-folder-name\\another-long-folder-name\\main.go");
  await run(`echo see ${long}:3:1 and https://example.com/a?b=1 end`);
  await until(async () => (await text()).split("https://ex").length > 1 && (await state()) === "prompt" && /^see /m.test(await text()), "the output, not just the command");
  await sleep(300);
  // where a piece of the output is on the screen
  const at = (s) => page.evaluate((s) => {
    const t = MarkTerm.text(), rows = t.text.split("\n"), y = rows.findLastIndex((r) => r.includes(s)), b = document.querySelector(".tv-pane.on .xterm-screen").getBoundingClientRect();
    const cols = MarkTerm.tabs[0].cols, r = document.querySelector(".tv-pane.on");
    return { x: b.left + (rows[y].indexOf(s) + 2) * (b.width / +r.dataset.cols), y: b.top + (y - t.viewportY + 0.5) * (b.height / t.rows) };
  }, s);
  const click = async (s, o) => { const p = await at(s); await page.mouse.move(p.x - 3, p.y); await page.mouse.move(p.x, p.y); await sleep(350); await page.mouse.click(p.x, p.y, o); };
  await click("https://ex");
  await until(() => opened.includes("https://example.com/a?b=1"), "the address opens: " + opened);
  await click("main.go:3", { button: "right" }).catch(() => click("end", { button: "right" }));
  await page.locator(".tv-menu", { hasText: "Open file" }).waitFor();
  assert.equal(await page.locator(".tv-ed").isVisible(), false, "the right button only opens the menu");
  await shot("link-menu");
  await page.keyboard.press("o"); await page.keyboard.press("Enter");
  await until(async () => /Ln 3, Col 1/.test(await page.locator(".ed-status").textContent()), "the file, at its line");
}));

test("choosing what opens a kind of file", () => open({ shell: "cmd" }, async ({ page, dir, file, until, opened, shot }) => {
  const exe = file("my app.exe", "MZ"), log = file("x.log", "hi\n");
  await page.keyboard.press("Control+,");
  await page.locator(".mk-set").waitFor();
  await page.locator('[data-f="app"] [name=label]').fill("My app");
  await page.locator('[data-f="app"] [name=exe]').fill(exe);
  await page.locator('[data-f="app"] button').click();
  await page.locator('[data-f="ext"] [name=ext]').fill(".log");
  await page.locator('[data-f="ext"] button').click();
  await page.locator('[data-k="ext:log"]').selectOption({ label: "My app" });
  await shot("settings");
  await until(async () => (await page.evaluate(() => fetch("/api/prefs").then((r) => r.json()))).openers.log?.startsWith("custom:"));
  await page.keyboard.press("Escape");
  await page.evaluate((p) => MarkTerm.openFile(p), log);
  await until(() => opened.includes(`${exe} | ${log}`), "it opens in the app: " + opened);
  await page.reload(); // kept
  await page.waitForSelector(".tv-in textarea");
  await sleep(600);
  await page.evaluate((p) => MarkTerm.openFile(p), log);
  await until(() => opened.filter((o) => o === `${exe} | ${log}`).length === 2);
}));

test("menus with the keyboard, find, search in files, tooltips, drops", () => open({ shell: "cmd" }, async ({ page, file, run, until, text, input, focus, shot }) => {
  file("notes.txt", "alpha\nthe needle is here\n");
  const own = file("with space.txt", "x");
  await run("echo needle Needle needle");
  await until(async () => /^needle Needle/m.test(await text()));
  await page.keyboard.press("Control+Shift+F");
  await page.keyboard.type("needle");
  await until(async () => /of 6|of 5/.test(await page.locator(".tv-fcount").textContent()), "matches are counted");
  await page.keyboard.press("Alt+c");
  await until(async () => /of 4/.test(await page.locator(".tv-fcount").textContent()), "with its case");
  await shot("find");
  await page.keyboard.press("Escape");
  await until(async () => (await focus()) === "input");
  await page.keyboard.press("Control+Shift+H");
  await page.keyboard.type("needle is");
  await page.locator(".tv-qo-it", { hasText: "notes.txt:2" }).waitFor();
  await shot("search");
  await page.keyboard.press("Enter");
  await until(async () => /Ln 2, Col 5/.test(await page.locator(".ed-status").textContent()));
  await page.keyboard.press("Control+`");
  await page.locator(".xterm-screen").click({ button: "right", position: { x: 300, y: 300 } });
  await page.locator(".tv-menu").waitFor();
  await page.keyboard.press("ArrowDown");
  assert.equal(await page.locator(".tv-menu .on").count(), 1);
  await page.keyboard.press("Escape");
  assert.equal(await page.locator(".tv-menu").count(), 0);
  await page.locator('[data-t="new"]').hover();
  await page.locator("#tip.on", { hasText: "New tab" }).waitFor();
  await page.evaluate((p) => { const d = new DataTransfer(); d.setData("text/x-mark-path", p); document.querySelector(".tv-left").dispatchEvent(new DragEvent("drop", { dataTransfer: d, bubbles: true, cancelable: true })); }, own);
  assert.equal(await input.inputValue(), `"${own}" `);
  await input.fill("");
  await page.evaluate(() => { const d = new DataTransfer(); d.items.add(new File(["hi"], "from outside.txt")); document.querySelector(".tv-left").dispatchEvent(new DragEvent("drop", { dataTransfer: d, bubbles: true, cancelable: true })); });
  await until(async () => /dropped.*from outside\.txt/.test(await input.inputValue()));
}));

test("what programs say: progress, messages, the clipboard, a flood", () => open({ shell: "cmd" }, async ({ page, file, run, until, text, state, shot }) => {
  const js = file("say.mjs", `const w = (s) => process.stdout.write(s);
w("\\x1b]9;4;1;40\\x07\\x1b]52;c;" + Buffer.from("copied ñ").toString("base64") + "\\x07");
setTimeout(() => w("\\x1b]777;notify;Build;it is done\\x07\\x07"), 1200); setTimeout(() => {}, 1800);`);
  await run(`node "${js}"`);
  await until(() => page.evaluate(() => { const p = document.querySelector(".tv-prog"); return p && !p.hidden && p.style.getPropertyValue("--p") === "40%"; }), "progress on the tab");
  await until(async () => (await page.evaluate(() => navigator.clipboard.readText())) === "copied ñ", "text for the clipboard");
  await page.keyboard.press("Control+Shift+T"); // look at something else
  await until(async () => (await page.locator(".tv-vtab").count()) === 2);
  await page.locator(".tv-st.attn").waitFor();
  await page.locator(".nt", { hasText: "it is done" }).waitFor();
  await shot("attention");
  await page.locator(".tv-vtab").first().click();
  await until(async () => (await state()) === "prompt");
  assert.equal(await page.locator(".tv-st.attn").count(), 0);
  let sockets = 0;
  page.on("websocket", () => sockets++);
  const flood = file("flood.mjs", "let s=''; for (let i=1;i<=150000;i++) s+='line '+i+' '+'x'.repeat(60)+'\\n'; process.stdout.write(s+'FLOOD-END\\n');");
  await run(`node "${flood}"`);
  await until(async () => /^FLOOD-END/m.test((await text()).slice(-3000)), "10 MB arrive", 40000);
  assert.equal(sockets, 0, "without starting over");
  const got = (await text()).match(/^line \d+/gm).map((l) => +l.slice(5));
  assert.ok(got.length > 15000 && got.every((n, i) => !i || n === got[i - 1] + 1), "in order, none missing");
}));

test("code is told apart by color, and the settings change it", () => open({ shell: "cmd" }, async ({ page, file, until }) => {
  const go = file("a.go", "package a\n\nfunc Greet(name string) {\n\tfmt.Println(name, []int{1})\n}\n"), yml = file("b.yaml", "key: \"value\"\n"), sh = file("run.sh", "if true; then echo \"hi\"; fi\n");
  const open1 = (p) => page.evaluate((p) => MarkTerm.openFile(p), p);
  const look = (word) => page.evaluate((word) => { const w = document.createTreeWalker(document.querySelector(".cm-content"), NodeFilter.SHOW_TEXT); let n; while ((n = w.nextNode())) if (n.data.trim() === word) { const s = getComputedStyle(n.parentElement); return s.color + " " + s.fontStyle; } return null; }, word);
  const is = (word, want) => until(async () => (await look(word)) === want, `${word} is ${want}`, 4000).catch(async (e) => { throw new Error(`${e.message}, not ${await look(word)}`); });
  const pink = "rgb(255, 97, 136)", green = "rgb(169, 220, 118)", orange = "rgb(252, 152, 103)", yellow = "rgb(255, 216, 102)", cyan = "rgb(120, 220, 232)";
  await open1(go);
  await is("package", pink + " normal"); await is("Greet", green + " normal"); await is("Println", green + " normal"); await is("name", orange + " italic"); await is("string", cyan + " italic");
  const brackets = await page.$$eval(".tk-b1,.tk-b2,.tk-b3", (l) => new Set(l.map((x) => x.className)).size);
  assert.ok(brackets > 1, "nested brackets differ");
  await until(() => page.evaluate(() => !!document.querySelector(".cm-guided")), "indent guides");
  await open1(yml); await is("key", pink + " italic"); await is('"value"', yellow + " normal");
  await open1(sh); await is("if", pink + " normal");
  const px = (q) => page.evaluate((q) => parseFloat(getComputedStyle(document.querySelector(q)).fontSize), q);
  assert.equal(await px(".cm-editor"), 16);
  assert.equal(await px(".tv-in textarea"), 18);
  await open1(go);
  await page.evaluate(() => MarkTerm.settings());
  await page.locator('[data-k="t:codeColors"]').selectOption("dracula"); await is("Greet", "rgb(80, 250, 123) normal");
  await page.locator('[data-k="t:italics"]').click(); await is("string", "rgb(139, 233, 253) normal");
}));

test("animations go on when tabs and views change", () => open({ shell: "cmd" }, async ({ page, file, run, until, state }) => {
  await run(`node "${file("wait.mjs", "setTimeout(() => {}, 60000);")}"`);
  await until(async () => (await state()) === "running");
  await page.keyboard.press("Control+Shift+T");
  await until(async () => (await page.locator(".tv-vtab").count()) === 2);
  // the pulse of a running tab follows one clock, though the list is drawn again
  const clock = () => page.evaluate(() => { const l = [...document.querySelectorAll(".tv-vtabs .tv-st.run")].flatMap((e) => e.getAnimations()); return l.length > 0 && l.every((a) => a.startTime === 0); });
  for (const i of [0, 1, 0]) { await page.locator(".tv-vtab").nth(i).click(); await until(clock, "the pulse goes on"); }
  // the background is not emptied and made anew: that would reset its context
  await page.evaluate(() => { document.querySelector(".tv-bg").getContext("2d").lineWidth = 7; });
  await page.evaluate(() => show("hilo")); await sleep(300);
  await page.evaluate(() => show("terminal")); await sleep(300);
  assert.equal(await page.evaluate(() => document.querySelector(".tv-bg").getContext("2d").lineWidth), 7);
}));
