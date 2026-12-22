// The keyboard: what you press reaches who it is for, in every shell.
import test from "node:test";
import assert from "node:assert/strict";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { open, has, sleep } from "./lib.mjs";

for (const shell of ["pwsh", "cmd", "bash"]) {
  test(`${shell}: a program gets every key`, { skip: shell === "pwsh" && !has("pwsh") }, () => open({ shell }, async ({ page, keys, until, focus, state, paste, text, input, shot }) => {
    const p = await keys();
    await p.ready();
    await page.keyboard.press("ArrowDown"); // at once: no waiting for the keyboard to change hands
    await until(async () => (await focus()) === "terminal", "the terminal takes the keyboard");
    await until(() => p.got().includes("\x1b[B"), "the first arrow arrives");
    for (const [key, want] of [["ArrowUp", "\x1b[A"], ["Enter", "\r"], ["Shift+Enter", "\x1b\r"], ["Control+Enter", "\x1b\r"], ["Tab", "\t"], ["Shift+Tab", "\x1b[Z"], ["Escape", "\x1b"], ["Control+i", "\t"], ["Control+p", "\x10"], ["Control+b", "\x02"],
      ["Control+k", "\x0b"], ["Control+j", "\n"], ["Control+r", "\x12"], ["Control+ArrowUp", "\x1b[1;5A"], ["Control+/", "\x1f"], ["Alt+p", "\x1bp"], ["Control+c", "\x03"], ["ñ", "Ã±"]]) {
      const n = p.got().length;
      if (key.length > 1) await page.keyboard.press(key); else await page.keyboard.type(key);
      await until(() => p.got().length >= n + want.length, `${key} arrives`, 2000).catch(() => {});
      assert.equal(JSON.stringify(p.got().slice(n)), JSON.stringify(want), key);
    }
    let n = p.got().length;
    await paste("one\ntwo\n");
    await until(() => p.got().length > n + 5);
    await sleep(100);
    assert.equal(p.got().slice(n), "\x1b[200~one\rtwo\r\x1b[201~", "several lines arrive as one paste");
    await page.keyboard.press("Control+g");
    assert.equal(await focus(), "input", "Ctrl+G is Mark's");
    await page.keyboard.press("Escape");
    n = p.got().length;
    await page.reload();
    await until(async () => (await text()).includes("READY"));
    await until(async () => (await focus()) === "terminal", "the keyboard goes back to the program");
    await sleep(500);
    assert.match(p.got().slice(n), /^(\x1b\[[IO])*$/, "a reload types nothing");
    n = p.got().length;
    await paste("a\nb");
    await until(() => p.got().includes("\x1b[201~", n), "it still pastes whole after a reload");
    await shot("program-" + shell);
    await page.keyboard.press("q");
    await until(async () => (await state()) === "prompt");
    await until(async () => (await focus()) === "input", "the input again");
    assert.equal(await input.inputValue(), "");
    assert.match(await text(), /^(.*[>$] ?)?node "/m, "nothing before the command");
  }));
}

test("kitty keyboard, for programs that ask for it", () => open({ shell: "cmd" }, async ({ page, keys, until }) => {
  const p = await keys("kitty");
  await p.ready();
  await sleep(200);
  const n = p.got().length, pressed = () => p.got().slice(n).replace("\x1b[I", ""); // the terminal took the focus: a report, not a key
  await page.keyboard.press("Shift+Enter");
  await until(() => pressed());
  assert.match(pressed(), /^(\x1b\[13;2u|\x1b\r)$/);
}));

// The screen never shows what you are writing for later, not even for a moment.
const WAIT = { pwsh: "Start-Sleep -Milliseconds 2500", cmd: "ping -n 3 127.0.0.1 >nul", bash: "sleep 2.5" };
const ASK = { pwsh: "$x = Read-Host name; echo \"hi-$x\"", cmd: "set /p x=name: & call echo hi-%^x%", bash: "read -p 'name: ' x; echo hi-$x" };
for (const shell of ["pwsh", "cmd", "bash"]) {
  const skip = shell === "pwsh" && !has("pwsh");
  test(`${shell}: what you write while a command runs stays in the input`, { skip }, () => open({ shell }, async ({ page, run, until, text, state, input, focus, shot }) => {
    await page.evaluate(() => { window.seen = []; setInterval(() => window.seen.push((MarkTerm.text() || {}).text || ""), 15); });
    await run(WAIT[shell]);
    await page.keyboard.type("echo not-yet", { delay: 90 });
    assert.equal(await state(), "running");
    assert.equal(await focus(), "input");
    assert.equal(await input.inputValue(), "echo not-yet");
    await page.locator(".xterm-screen").click(); // you clicked the output: the next letters are still the command's
    await page.keyboard.type("-ok");
    assert.equal(await input.inputValue(), "echo not-yet-ok");
    await until(async () => (await state()) === "prompt");
    await sleep(300);
    assert.equal(await input.inputValue(), "echo not-yet-ok", "the prompt does not touch it");
    assert.ok(!(await page.evaluate(() => window.seen.some((t) => t.includes("not-yet")))), "it was never in the terminal");
    await page.keyboard.press("Enter");
    await until(async () => /^not-yet-ok$/m.test(await text()), "it runs whole");
    // entered while one runs: in line, in sight, in order
    await until(async () => (await state()) === "prompt");
    await run(WAIT[shell]);
    for (const n of ["one", "two", "three"]) { await page.keyboard.type("echo queued-" + n); await page.keyboard.press("Enter"); }
    assert.deepEqual(await page.locator(".tv-q-c").allTextContents(), ["echo queued-one", "echo queued-two", "echo queued-three"]);
    await page.keyboard.type("echo dra");
    await shot("queue-" + shell);
    await page.locator(".tv-q [data-drop]").nth(1).click();
    await page.keyboard.type("ft");
    await until(async () => /^queued-three$/m.test(await text()), "the last one ran");
    const t = await text();
    assert.ok(/^queued-one$/m.test(t) && t.search(/^queued-one$/m) < t.search(/^queued-three$/m), "in order");
    assert.ok(!t.includes("queued-two"), "the removed one did not run");
    assert.equal(await input.inputValue(), "echo draft");
    assert.equal(await page.locator(".tv-q").count(), 0);
  }));

  test(`${shell}: many commands, typed fast`, { skip }, () => open({ shell }, async ({ page, input, until, text, state }) => {
    await input.click();
    for (let i = 1; i <= 8; i++) { await page.keyboard.type(`echo fast-${i}.`); await page.keyboard.press("Enter"); }
    await until(async () => /^fast-8\.$/m.test(await text()));
    await until(async () => (await state()) === "prompt");
    const t = await text();
    assert.deepEqual(t.match(/^fast-\d\.$/gm), [1, 2, 3, 4, 5, 6, 7, 8].map((i) => `fast-${i}.`));
    assert.equal(await input.inputValue(), "");
  }));

  test(`${shell}: a program that asks gets the answer`, { skip }, () => open({ shell }, async ({ page, run, until, text, state, input, focus }) => {
    await run(ASK[shell]);
    await until(async () => (await focus()) === "terminal", "the question takes the keyboard");
    await page.keyboard.type("Ana");
    await page.keyboard.press("Enter");
    await until(async () => /^hi-Ana\s*$/m.test(await text()), "it is answered");
    await until(async () => (await state()) === "prompt" && (await focus()) === "input");
    // what you were writing is not an answer
    await run(ASK[shell]);
    await page.keyboard.type("echo later", { delay: 60 });
    await until(() => page.evaluate(() => MarkTerm.tabs[0].reading), "it asks");
    await page.keyboard.type("!");
    assert.equal(await input.inputValue(), "echo later!");
    assert.doesNotMatch(await text(), /name: *echo/);
    await page.keyboard.press("Enter");
    await until(async () => (await focus()) === "terminal", "in line, and the program's turn");
    await page.keyboard.type("Sam");
    await page.keyboard.press("Enter");
    await until(async () => /^hi-Sam\s*$/m.test(await text()) && /^later!$/m.test(await text()));
  }));

  test(`${shell}: Ctrl+C from the input stops what runs`, { skip }, () => open({ shell }, async ({ page, run, until, state, input, text }) => {
    await run({ pwsh: "Start-Sleep 60", cmd: "ping -n 60 127.0.0.1", bash: "sleep 60" }[shell]);
    await sleep(600);
    await page.keyboard.type("echo in-line");
    await page.keyboard.press("Enter");
    await page.keyboard.type("echo mine");
    await page.keyboard.press("Control+c");
    await until(async () => (await state()) === "prompt", "it stops");
    await sleep(400);
    assert.equal(await input.inputValue(), "echo in-line\necho mine");
    assert.ok(!/^in-line$/m.test(await text()), "what was in line does not run");
  }));

  test(`${shell}: no cursor under the last command`, { skip }, () => open({ shell }, async ({ page, run, until, state, focus, shot }) => {
    const look = () => page.evaluate(() => MarkTerm.cursor());
    assert.equal(await look(), false);
    await run("cd .."); await sleep(600);
    await until(async () => (await state()) === "prompt");
    assert.equal(await look(), false);
    await shot("idle-" + shell);
    await run(ASK[shell]);
    await until(async () => (await focus()) === "terminal");
    assert.equal(await look(), true, "a question shows it");
  }));
}

test("pasting several lines", () => open({ shell: "cmd" }, async ({ page, keys, paste, input, until, focus }) => {
  await page.locator(".xterm-screen").click();
  await until(async () => (await focus()) === "terminal");
  await paste("echo a\necho b\n");
  assert.equal(await input.inputValue(), "echo a\necho b", "at a prompt they wait in the input");
  await input.fill("");
  const p = await keys("plain");
  await p.ready();
  await until(async () => (await focus()) === "terminal");
  let n = p.got().length;
  await paste("one\ntwo");
  await page.locator(".mk-ask").getByText("Paste as one line").click();
  await until(() => p.got().length > n);
  assert.equal(p.got().slice(n), "one two");
  n = p.got().length;
  await paste("just one\n");
  await until(() => p.got().length > n);
  assert.equal(p.got().slice(n), "just one", "one line waits for Enter");
}));

test("a shell that says nothing about itself is a plain terminal", () => open({ shell: process.execPath, wait: "" }, async ({ page, until, text, focus }) => {
  await until(async () => /^> $|^>$/m.test(await text()));
  await until(async () => (await focus()) === "terminal");
  await page.keyboard.type("6*7");
  await page.keyboard.press("Enter");
  await until(async () => /^42$/m.test(await text()));
}));

test("resizing keeps every line", { skip: !has("pwsh") }, () => open({ shell: "pwsh" }, async ({ page, run, until, text }) => {
  await run("1..12 | % { \"L$_-\" + 'abcdefghij' * 14 + \"-end$_\" }");
  await until(async () => (await text()).replace(/\s/g, "").includes("-end12"));
  for (const [width, height] of [[1100, 900], [1300, 900], [1440, 700], [1440, 900]]) {
    await page.setViewportSize({ width, height });
    await sleep(800);
    const t = (await text()).replace(/\s/g, "");
    for (let i = 1; i <= 12; i++) assert.equal(t.split(`L${i}-${"abcdefghij".repeat(14)}-end${i}`).length, 2, `line ${i} at ${width}x${height}`);
  }
}));

// Mark is killed and another one starts while the page is open: nothing the
// terminal was doing, or you were typing, is lost.
for (const shell of ["pwsh", "cmd"].filter(has)) test(`Mark restarts under a terminal in use, ${shell}`, async () => {
  const data = fs.mkdtempSync(path.join(os.tmpdir(), "mark-data-"));
  await open({ shell, data }, async ({ page, dir, keys, run, restart, until, text, input, state }) => {
    const count = (s) => text().then((t) => t.split(s).length - 1);
    await page.evaluate(() => { window.samePage = true; });
    const src = path.join(dir, "steps.mjs");
    fs.writeFileSync(src, "let n = 0; const t = setInterval(() => { console.log('step-' + ++n + '.'); if (n === 12) clearInterval(t); }, 400);");
    await run("node steps.mjs");
    await until(async () => (await text()).includes("step-2."));
    await restart("one", 1500);
    await until(async () => (await text()).includes("step-12."));
    for (let n = 1; n <= 12; n++) if ((await count(`step-${n}.`)) !== 1) throw new Error(`step ${n}: ${await count(`step-${n}.`)} times\n${await text()}`);
    if (shell !== "cmd") await until(async () => (await state()) === "prompt");
    if (!(await page.evaluate(() => window.samePage))) throw new Error("the page was loaded again");
    // a draft survives a new build; without one, the page of the new build comes in
    await input.click();
    await page.keyboard.type("echo dra");
    await restart("two", 300);
    await until(() => page.locator("[data-reload]").count(), "the offer to reload");
    await until(() => page.evaluate(() => MarkTerm.tabs.length === 1));
    await page.keyboard.type("ft-kept");
    await page.keyboard.press("Enter");
    await until(async () => (await text().catch(() => "")).split("\n").some((l) => l.trim() === "draft-kept"));
    await restart("three", 300);
    await until(() => page.evaluate(() => !window.samePage && window.MarkTerm && MarkTerm.tabs.length === 1).catch(() => false), "the new page") // caught while it loads;
    await until(async () => (await text()).includes("draft-kept"));
    await run("echo and-on");
    await until(async () => (await text()).split("\n").some((l) => l.trim() === "and-on"));
  });
  fs.rmSync(data, { recursive: true, force: true, maxRetries: 20, retryDelay: 200 });
});

test("what you type while the banner is drawn again stays whole", { skip: !has("pwsh") }, () => open({ shell: "pwsh" }, async ({ page, until, state, text, input }) => {
  await input.click(); // at the first prompt, just before the window draws the profile again
  const cmd = 'echo "' + "0123456789 ".repeat(11) + '" whole';
  await page.keyboard.type(cmd);
  assert.equal(await input.inputValue(), cmd);
  await page.keyboard.press("Enter");
  await until(async () => (await state()) === "prompt" && /\nwhole/.test(await text()), "the command runs, in one piece");
  assert.equal(await input.inputValue(), "");
}));
