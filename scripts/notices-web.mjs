// Print the THIRD_PARTY_NOTICES.md sections for the npm packages in the web UI
// bundle, after checking their licences, for scripts/notices.sh to add.
import { readdirSync, readFileSync } from "node:fs";
import { dirname, join, resolve } from "node:path";

const allowed = [
  "MIT",
  "BSD-2-Clause",
  "BSD-3-Clause",
  "Apache-2.0",
  "ISC",
  "0BSD",
  "MPL-2.0",
];

if (process.argv.length !== 3) {
  console.error("usage: node scripts/notices-web.mjs <dir of *.js.map files>");
  process.exit(2);
}

const maps = (dir) =>
  readdirSync(dir, { recursive: true })
    .filter((f) => f.endsWith(".js.map"))
    .map((f) => join(dir, f));

// The last node_modules/<name> in a source path is the package's directory;
// under pnpm it is inside node_modules/.pnpm, not at node_modules/<name>.
const dirs = new Map();
for (const map of maps(process.argv[2])) {
  for (const source of JSON.parse(readFileSync(map, "utf8")).sources) {
    const path = resolve(dirname(map), source);
    const found = [
      ...path.matchAll(/\/node_modules\/((?:@[^/]+\/)?[^/]+)/g),
    ].pop();
    if (!found) continue;
    const dir = path.slice(0, found.index + found[0].length);
    dirs.set(found[1], (dirs.get(found[1]) ?? new Set()).add(dir));
  }
}

// An SPDX expression passes when one side of every OR is on the list.
const permitted = (licence) =>
  licence
    .replace(/[()]/g, "")
    .split(/\s+OR\s+/)
    .some((side) =>
      side.split(/\s+AND\s+/).every((id) => allowed.includes(id)),
    );

const byte = (a, b) => (a < b ? -1 : a > b ? 1 : 0);
const packages = [];
const bad = [];
for (const name of [...dirs.keys()].sort(byte)) {
  // Every bundled version must pass; the first is printed.
  for (const dir of [...dirs.get(name)].sort(byte)) {
    const licence =
      JSON.parse(readFileSync(join(dir, "package.json"), "utf8")).license ??
      "none";
    const file = readdirSync(dir).find((f) => /^licen[cs]e(\.|$)/i.test(f));
    if (typeof licence !== "string" || !permitted(licence))
      bad.push(`  ${name}: ${licence}`);
    else if (!file) bad.push(`  ${name}: no licence file`);
    else if (packages.at(-1)?.name !== name)
      packages.push({ name, dir, licence, file });
  }
}
if (bad.length) {
  console.error(
    "scripts/notices-web.mjs: licences not allowed or not found (see allowed in this script):",
  );
  console.error(bad.join("\n"));
  process.exit(1);
}
if (!packages.length) {
  console.error("scripts/notices-web.mjs: no npm packages in the source maps");
  process.exit(1);
}

// The fence is longer than any run of backticks inside.
const block = (path) => {
  const text = readFileSync(path, "utf8")
    .replace(/\r$/gm, "")
    .replace(/^\s*\n|\s+$/g, "");
  const run = Math.max(2, ...(text.match(/`+/g) ?? []).map((r) => r.length));
  const fence = "`".repeat(run + 1);
  return `${fence}text\n${text}\n${fence}`;
};

// Named without the version, so a dependency bump alone changes nothing here.
const parts = [];
for (const { name, dir, licence, file } of packages) {
  parts.push(
    "",
    `## \`${name}\` (${licence})`,
    "",
    `From <https://www.npmjs.com/package/${name}>:`,
  );
  parts.push("", block(join(dir, file)));
  for (const notice of readdirSync(dir).filter((f) =>
    /^notice(\.txt|\.md)?$/i.test(f),
  )) {
    parts.push("", `Its ${notice} file:`, "", block(join(dir, notice)));
  }
}
process.stdout.write(parts.slice(1).join("\n") + "\n");
