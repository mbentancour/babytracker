#!/usr/bin/env node
// Builds src/utils/whoGrowthData.js from WHO's own z-score tables, or checks
// that the file still matches them. No figure in that file is typed by hand.
//
//   node scripts/who-growth-data.mjs --download        check the file against WHO's tables
//   node scripts/who-growth-data.mjs --download --write    rewrite the file from them
//   node scripts/who-growth-data.mjs --from <folder>   use spreadsheets already in a folder
//
// --download fetches the 20 spreadsheets (about 250 KB) from cdn.who.int into
// the folder given with --from, or into a new temporary folder. They are
// linked from https://www.who.int/tools/child-growth-standards/standards.
//
// Run the check whenever a change touches a figure in whoGrowthData.js.

import { createHash } from "node:crypto";
import { existsSync, mkdirSync, mkdtempSync, readFileSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";
import { inflateRawSync } from "node:zlib";

const BASE = "https://cdn.who.int/media/docs/default-source/child-growth/child-growth-standards/indicators";
const OUTPUT = join(dirname(fileURLToPath(import.meta.url)), "..", "src", "utils", "whoGrowthData.js");

// Where each table comes from. A measure with two monthly files has one for
// 0 to 2 years (the child lying down) and one for 2 to 5 years (standing);
// both have a row for 24 months, and both rows are kept, in that order.
// "zcores" is WHO's own spelling of that file's name.
const MEASURES = [
  {
    name: "WEIGHT_FOR_AGE",
    title: "Weight-for-age (kg)",
    folder: "weight-for-age",
    boys: { weeks: "wfa_boys_0-to-13-weeks_zscores.xlsx", months: ["wfa_boys_0-to-5-years_zscores.xlsx"] },
    girls: { weeks: "wfa_girls_0-to-13-weeks_zscores.xlsx", months: ["wfa_girls_0-to-5-years_zscores.xlsx"] },
  },
  {
    name: "HEIGHT_FOR_AGE",
    title: "Length/height-for-age (cm)",
    folder: "length-height-for-age",
    boys: {
      weeks: "lhfa_boys_0-to-13-weeks_zscores.xlsx",
      months: ["lhfa_boys_0-to-2-years_zscores.xlsx", "lhfa_boys_2-to-5-years_zscores.xlsx"],
    },
    girls: {
      weeks: "lhfa_girls_0-to-13-weeks_zscores.xlsx",
      months: ["lhfa_girls_0-to-2-years_zscores.xlsx", "lhfa_girls_2-to-5-years_zscores.xlsx"],
    },
  },
  {
    name: "BMI_FOR_AGE",
    title: "BMI-for-age (kg/m²)",
    folder: "body-mass-index-for-age",
    boys: {
      weeks: "bmi_boys_0-to-13-weeks_zscores.xlsx",
      months: ["bmi_boys_0-to-2-years_zcores.xlsx", "bmi_boys_2-to-5-years_zscores.xlsx"],
    },
    girls: {
      weeks: "bmi_girls_0-to-13-weeks_zscores.xlsx",
      months: ["bmi_girls_0-to-2-years_zscores.xlsx", "bmi_girls_2-to-5-years_zscores.xlsx"],
    },
  },
  {
    name: "HEADCIRC_FOR_AGE",
    title: "Head-circumference-for-age (cm)",
    folder: "head-circumference-for-age",
    boys: { weeks: "hcfa-boys-0-13-zscores.xlsx", months: ["hcfa-boys-0-5-zscores.xlsx"] },
    girls: { weeks: "hcfa-girls-0-13-zscores.xlsx", months: ["hcfa-girls-0-5-zscores.xlsx"] },
  },
];

const SEXES = [
  ["boys", "BOYS"],
  ["girls", "GIRLS"],
];

function fail(message) {
  console.error(message);
  process.exit(1);
}

// ---- Reading a spreadsheet: an .xlsx is a zip of XML files ----------------

function unzip(buffer, wanted) {
  let end = buffer.length - 22;
  while (end >= 0 && buffer.readUInt32LE(end) !== 0x06054b50) end -= 1;
  if (end < 0) throw new Error("not a zip file");
  const count = buffer.readUInt16LE(end + 10);
  let at = buffer.readUInt32LE(end + 16);
  for (let i = 0; i < count; i += 1) {
    if (buffer.readUInt32LE(at) !== 0x02014b50) throw new Error("damaged zip directory");
    const method = buffer.readUInt16LE(at + 10);
    const size = buffer.readUInt32LE(at + 20);
    const nameLength = buffer.readUInt16LE(at + 28);
    const extraLength = buffer.readUInt16LE(at + 30);
    const commentLength = buffer.readUInt16LE(at + 32);
    const local = buffer.readUInt32LE(at + 42);
    if (buffer.toString("utf8", at + 46, at + 46 + nameLength) === wanted) {
      const start = local + 30 + buffer.readUInt16LE(local + 26) + buffer.readUInt16LE(local + 28);
      const data = buffer.subarray(start, start + size);
      if (method === 0) return data.toString("utf8");
      if (method === 8) return inflateRawSync(data).toString("utf8");
      throw new Error(`unsupported compression for ${wanted}`);
    }
    at += 46 + nameLength + extraLength + commentLength;
  }
  return null;
}

const plain = (xml) =>
  xml
    .replace(/&lt;/g, "<")
    .replace(/&gt;/g, ">")
    .replace(/&quot;/g, '"')
    .replace(/&apos;/g, "'")
    .replace(/&amp;/g, "&");

const texts = (xml) => [...xml.matchAll(/<t\b[^>]*>([^<]*)<\/t>/g)].map(([, t]) => plain(t)).join("");

// -> one object per row of the first sheet: { A: "Month", B: "L", ... }
function sheetRows(buffer) {
  const stringsXml = unzip(buffer, "xl/sharedStrings.xml") || "";
  const sheetXml = unzip(buffer, "xl/worksheets/sheet1.xml");
  if (!sheetXml) throw new Error("no first sheet");
  if (/<!DOCTYPE|<!ENTITY/.test(stringsXml + sheetXml)) throw new Error("unexpected DOCTYPE or ENTITY");
  const strings = [...stringsXml.matchAll(/<si\b[^>]*>([\s\S]*?)<\/si>/g)].map(([, si]) => texts(si));
  return [...sheetXml.matchAll(/<row\b[^>]*>([\s\S]*?)<\/row>/g)].map(([, row]) => {
    const cells = {};
    for (const [, attributes, body = ""] of row.matchAll(/<c\b([^>]*?)(?:\/>|>([\s\S]*?)<\/c>)/g)) {
      const column = /\br="([A-Z]+)\d+"/.exec(attributes)?.[1];
      if (!column) continue;
      const value = /<v>([^<]*)<\/v>/.exec(body)?.[1];
      if (/\bt="s"/.test(attributes)) cells[column] = strings[Number(value)];
      else if (/\bt="inlineStr"/.test(attributes)) cells[column] = texts(body);
      else cells[column] = value;
    }
    return cells;
  });
}

// ---- One WHO table --------------------------------------------------------

const label = (value) => String(value ?? "").trim().toLowerCase();

function valueAt(L, M, S, z) {
  return Math.abs(L) < 1e-6 ? M * Math.exp(S * z) : M * (1 + L * S * z) ** (1 / L);
}

// WHO prints L and M with four decimals and S with five. For length and head
// circumference L is exactly 1.
function printed(value, decimals, what) {
  if (value === 1) return "1";
  const text = value.toFixed(decimals);
  if (Math.abs(Number(text) - value) > 1e-9) throw new Error(`${what}: ${value} has more than ${decimals} decimals`);
  return text;
}

// -> [{ age, L, M, S }], after checking the rows against the values WHO
// publishes beside them (the -2, 0 and +2 SD columns, given to one decimal).
function readTable(folder, file, ageLabel, first, last) {
  const rows = sheetRows(readFileSync(join(folder, file)));
  const head = rows.findIndex((cells) => {
    const labels = Object.values(cells).map(label);
    return [ageLabel, "l", "m", "s", "sd2neg", "sd0", "sd2"].every((wanted) => labels.includes(wanted));
  });
  if (head < 0) throw new Error(`${file}: no heading row with ${ageLabel}, L, M, S and the SD columns`);
  const column = {};
  for (const [letter, text] of Object.entries(rows[head])) column[label(text)] = letter;

  const table = [];
  for (const cells of rows.slice(head + 1)) {
    if (label(cells[column[ageLabel]]) === "") continue;
    const number = (name) => {
      const value = Number(cells[column[name]]);
      if (!Number.isFinite(value)) throw new Error(`${file}: ${name} is not a number in ${JSON.stringify(cells)}`);
      return value;
    };
    const row = { age: number(ageLabel), L: number("l"), M: number("m"), S: number("s") };
    for (const [name, z] of [["sd2neg", -2], ["sd0", 0], ["sd2", 2]]) {
      const gap = Math.abs(valueAt(row.L, row.M, row.S, z) - number(name));
      if (gap > 0.0501) throw new Error(`${file}: ${ageLabel} ${row.age}: L, M, S give ${name} ${gap.toFixed(3)} away from the published value`);
    }
    table.push(row);
  }
  const ages = table.map((row) => row.age);
  const expected = Array.from({ length: last - first + 1 }, (_, i) => first + i);
  if (ages.join() !== expected.join()) throw new Error(`${file}: expected ${ageLabel}s ${first} to ${last}, found ${ages.join()}`);
  return table;
}

// ---- All tables -----------------------------------------------------------

function wantedFiles() {
  const files = [];
  for (const measure of MEASURES) {
    for (const [sex] of SEXES) {
      for (const file of [measure[sex].weeks, ...measure[sex].months]) files.push({ folder: measure.folder, file });
    }
  }
  return files;
}

async function download(folder) {
  mkdirSync(folder, { recursive: true });
  for (const { folder: indicator, file } of wantedFiles()) {
    if (existsSync(join(folder, file))) continue;
    const response = await fetch(`${BASE}/${indicator}/${file}`);
    if (!response.ok) throw new Error(`${file}: download failed with status ${response.status}`);
    writeFileSync(join(folder, file), Buffer.from(await response.arrayBuffer()));
  }
}

// -> [{ comment, name, rows: [[age, "L", "M", "S"], ...] }] in the file's order
function buildTables(folder) {
  const tables = [];
  for (const measure of MEASURES) {
    for (const [sex, suffix] of SEXES) {
      const files = measure[sex];
      const monthly = files.months.length === 1
        ? readTable(folder, files.months[0], "month", 0, 60)
        : [...readTable(folder, files.months[0], "month", 0, 24), ...readTable(folder, files.months[1], "month", 24, 60)];
      const weekly = readTable(folder, files.weeks, "week", 0, 13);
      const same = ["L", "M", "S"].every((key) => weekly[0][key] === monthly[0][key]);
      if (!same) throw new Error(`${files.weeks}: week 0 differs from month 0`);
      const text = (rows) =>
        rows.map((row) => {
          const what = `${measure.name}_${suffix} at ${row.age}`;
          return [row.age, printed(row.L, 4, what), printed(row.M, 4, what), printed(row.S, 5, what)];
        });
      tables.push({ comment: `${measure.title}, ${sex}`, name: `${measure.name}_${suffix}`, rows: text(monthly) });
      tables.push({ comment: null, name: `${measure.name}_${suffix}_WEEKS`, rows: text(weekly) });
    }
  }
  return tables;
}

// The same sum the test works out from the file, so that a figure changed by
// hand shows up as a failing test.
function tablesChecksum(tables) {
  const sorted = Object.keys(tables).sort().map((name) => [name, tables[name]]);
  return createHash("sha256").update(JSON.stringify(sorted)).digest("hex");
}

function render(tables) {
  const numbers = Object.fromEntries(tables.map(({ name, rows }) => [name, rows.map((row) => row.map(Number))]));
  const lines = [
    "// WHO Child Growth Standards: L, M and S for weight, length/height, BMI and",
    "// head circumference, from birth to 5 years.",
    "//",
    "// GENERATED by scripts/who-growth-data.mjs from WHO's own z-score tables.",
    "// Do not change a figure by hand. To check this file against WHO's tables:",
    "//   node scripts/who-growth-data.mjs --download",
    "// and to rebuild it from them, add --write.",
    "// Source: https://www.who.int/tools/child-growth-standards/standards",
    "//",
    "// Each row is [age, L, M, S]. The value at a z-score is",
    "//   M * (1 + L * S * z) ^ (1 / L), or M * exp(S * z) when L is 0.",
    "//",
    "// Every measure has two tables for each sex:",
    "//   NAME_BOYS, NAME_GIRLS               one row per month, 0 to 60",
    "//   NAME_BOYS_WEEKS, NAME_GIRLS_WEEKS   one row per week, 0 to 13",
    "//",
    "// Length/height and BMI have two rows for 24 months. WHO measures a child",
    "// lying down up to 24 months and standing from then on, which comes out",
    "// 0.7 cm shorter, and it publishes both. The first row ends the lying-down",
    "// figures and the second starts the standing ones.",
    "",
  ];
  for (const { comment, name, rows } of tables) {
    if (comment) lines.push(`// ---------- ${comment} ----------`, "");
    lines.push(`export const ${name} = [`);
    for (const [age, L, M, S] of rows) lines.push(`  [${String(age).padStart(2)}, ${L}, ${M}, ${S}],`);
    lines.push("];", "");
  }
  lines.push(
    "// A checksum of every figure above. whoGrowthData.test.js works it out",
    "// again from the tables, so a figure changed by hand fails the tests.",
    `export const WHO_TABLES_SHA256 = "${tablesChecksum(numbers)}";`,
    "",
  );
  return lines.join("\n");
}

// ---- Command line ---------------------------------------------------------

async function main() {
  const args = process.argv.slice(2);
  const known = ["--download", "--write", "--from"];
  const from = args.includes("--from") ? args[args.indexOf("--from") + 1] : null;
  const unknown = args.filter((arg, i) => !known.includes(arg) && args[i - 1] !== "--from");
  if (unknown.length || (args.includes("--from") && !from)) {
    fail("usage: node scripts/who-growth-data.mjs [--download] [--from <folder>] [--write]");
  }
  if (!from && !args.includes("--download")) {
    fail("Say where WHO's spreadsheets are with --from <folder>, or pass --download to fetch them.");
  }
  const folder = from || mkdtempSync(join(tmpdir(), "who-growth-"));
  if (args.includes("--download")) await download(folder);
  const missing = wantedFiles().filter(({ file }) => !existsSync(join(folder, file)));
  if (missing.length) {
    fail(`Missing from ${folder}:\n${missing.map(({ folder: indicator, file }) => `  ${BASE}/${indicator}/${file}`).join("\n")}`);
  }

  const built = render(buildTables(folder));
  if (args.includes("--write")) {
    writeFileSync(OUTPUT, built);
    console.log(`Wrote ${OUTPUT}`);
    return;
  }
  const current = existsSync(OUTPUT) ? readFileSync(OUTPUT, "utf8") : "";
  if (current === built) {
    console.log("whoGrowthData.js matches WHO's tables.");
    return;
  }
  const now = current.split("\n");
  const want = built.split("\n");
  const different = want.map((line, i) => (line === now[i] ? null : i)).filter((i) => i !== null);
  console.error(`whoGrowthData.js differs from WHO's tables in ${different.length || Math.abs(now.length - want.length)} line(s):`);
  for (const i of different.slice(0, 20)) console.error(`  line ${i + 1}\n    file: ${now[i] ?? "(missing)"}\n    WHO:  ${want[i]}`);
  if (different.length > 20) console.error(`  ... and ${different.length - 20} more`);
  console.error("Rebuild it with --write.");
  process.exit(1);
}

main().catch((error) => fail(error.message));
