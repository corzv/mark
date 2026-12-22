// A program that asks for what Claude Code asks for (bracketed paste, focus) and
// writes down every byte it gets: node keys.mjs <log> [plain|kitty]
import fs from "fs";
const [log, how] = process.argv.slice(2);
fs.writeFileSync(log, "");
if (process.stdin.isTTY) process.stdin.setRawMode(true);
process.stdin.resume();
if (how !== "plain") process.stdout.write("\x1b[?2004h\x1b[?1004h");
if (how === "kitty") process.stdout.write("\x1b[>1u");
process.stdout.write("READY\r\n");
process.stdin.on("data", (d) => {
  fs.appendFileSync(log, JSON.stringify(d.toString("latin1")) + "\n");
  if (d.toString() === "q") { process.stdout.write("\x1b[?2004l\x1b[?1004l\x1b[<u"); process.exit(0); }
});
