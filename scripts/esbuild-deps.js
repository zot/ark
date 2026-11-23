// CRC: crc-CLI.md | R4018
// esbuild-deps.js METAFILE TARGET... prints a make dependency file for the
// targets: they depend on every input esbuild read (from its --metafile), and
// each input gets an empty rule, so a deleted input is a change, not a "no rule
// to make target" error (gcc -MP). Inputs under node_modules/ are left out; the
// component's node_modules install stamp covers them. Paths are relative to the
// directory esbuild ran in, which is the component directory make runs in.
"use strict";
const fs = require("fs");

const [meta, ...targets] = process.argv.slice(2);
if (!meta || targets.length === 0) {
  process.stderr.write("usage: esbuild-deps.js METAFILE TARGET...\n");
  process.exit(2);
}
const inputs = Object.keys(JSON.parse(fs.readFileSync(meta, "utf8")).inputs)
  .filter((p) => !p.split("/").includes("node_modules") && !p.includes(":"))
  .sort();
const lines = [`${targets.join(" ")}: ${inputs.join(" ")}`, ""];
for (const p of inputs) lines.push(`${p}:`);
process.stdout.write(lines.join("\n") + "\n");
