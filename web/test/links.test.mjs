import test from "node:test";
import assert from "node:assert/strict";
import { findPaths } from "../src/links.js";

const one = (text) => findPaths(text).map((p) => [p.path, p.line, p.col]);
for (const [text, want] of [
  ["src/app.ts:12:5 - error", [["src/app.ts", 12, 5]]],
  ["src/app.ts(12,5): error TS1005", [["src/app.ts", 12, 5]]],
  ["./cmd/main.go:7: undefined", [["./cmd/main.go", 7, 0]]],
  ['  File "C:\\my code\\a.py", line 3, in <module>', [["C:\\my code\\a.py", 3, 0]]],
  ["at run (C:\\x\\y.js:10:22)", [["C:\\x\\y.js", 10, 22]]],
  ["see README.md, go.mod and Makefile.", [["README.md", 0, 0], ["go.mod", 0, 0], ["Makefile", 0, 0]]],
  ["app/(shop)/[id]/page.tsx:4", [["app/(shop)/[id]/page.tsx", 4, 0]]],
  ["(src/a.js)", [["src/a.js", 0, 0]]],
  ["src/a.js#L12-L20", [["src/a.js", 12, 0]]],
  ["a.rs:339:12-789", [["a.rs", 339, 12]]],
  ["file:///C:/a%20b/c.txt", [["C:/a b/c.txt", 0, 0]]],
  ["https://example.com/a/b.js v1.2.3 3/4 --out=x", []],
  ["`internal/ui`", [["internal/ui", 0, 0]]],
  ["wrote dist/term.js…", [["dist/term.js", 0, 0]]],
]) test(text, () => assert.deepEqual(one(text), want));

test("a diff's prefix and spaces are second readings", () => {
  assert.equal(findPaths("+++ b/web/src/x.js").find((p) => p.path.startsWith("b/")).tries[0].path, "web/src/x.js");
  const p = findPaths("C:\\Program Files\\Git\\bin.txt:3 is here")[0];
  assert.ok(p.tries.some((t) => t.path === "C:\\Program Files\\Git\\bin.txt" && t.line === 3), JSON.stringify(p));
});
test("a long line is quick", () => {
  const t = performance.now();
  for (const s of ["a/b(", "\"", "x", "a)", "C:\\x "]) findPaths(s.repeat(12000 / s.length));
  assert.ok(performance.now() - t < 500, String(performance.now() - t));
});
