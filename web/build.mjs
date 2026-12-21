// Builds the terminal view (xterm.js + CodeMirror) into internal/ui/assets,
// which Mark embeds. Run `npm run build` after changing web/src; the output is
// committed so `go build` needs no Node.
import * as esbuild from "esbuild";

const opts = {
  entryPoints: { term: "src/term.js" },
  bundle: true,
  minify: true,
  format: "iife",
  target: "chrome120",
  outdir: "../internal/ui/assets",
  legalComments: "linked",
  external: ["/fonts/*"], // served by Mark itself
  logLevel: "info",
};
if (process.argv.includes("--watch")) {
  const ctx = await esbuild.context({ ...opts, minify: false, sourcemap: "inline" });
  await ctx.watch();
} else {
  await esbuild.build(opts);
}
