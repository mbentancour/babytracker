import { createHash } from "node:crypto";
import { describe, it, expect } from "vitest";
import { buildWHOCurves } from "./whoPercentiles";
import * as who from "./whoGrowthData";
import {
  WEIGHT_FOR_AGE_BOYS,
  WEIGHT_FOR_AGE_GIRLS,
  HEIGHT_FOR_AGE_BOYS,
  HEIGHT_FOR_AGE_GIRLS,
  HEADCIRC_FOR_AGE_BOYS,
  HEADCIRC_FOR_AGE_GIRLS,
} from "./whoGrowthData";

// [month, L, M, S] copied from the WHO monthly z-score tables (0-5 years):
// wfa_*_0-to-5-years_zscores.xlsx, lhfa_*_zscores.xlsx, hcfa-*-0-5-zscores.xlsx
// https://www.who.int/tools/child-growth-standards/standards
const WHO_ROWS = [
  ["weight-for-age boys", WEIGHT_FOR_AGE_BOYS, [60, -0.1506, 18.3366, 0.13517]],
  ["weight-for-age girls", WEIGHT_FOR_AGE_GIRLS, [36, -0.3201, 13.8503, 0.12919]],
  ["height-for-age boys", HEIGHT_FOR_AGE_BOYS, [18, 1, 82.2587, 0.03279]],
  ["height-for-age girls", HEIGHT_FOR_AGE_GIRLS, [60, 1, 109.4233, 0.04347]],
  ["head-circumference-for-age boys", HEADCIRC_FOR_AGE_BOYS, [12, 1, 46.0661, 0.02789]],
  ["head-circumference-for-age girls", HEADCIRC_FOR_AGE_GIRLS, [6, 1, 42.1995, 0.03087]],
];

describe("WHO LMS reference data", () => {
  it.each(WHO_ROWS)("%s matches the WHO table", (_name, table, expected) => {
    const row = table.find(([month]) => month === expected[0]);
    expect(row).toEqual(expected);
  });

  it("puts the 3rd and 97th head-circumference percentiles for boys at 12 months at 43.65 and 48.48 cm", () => {
    const [point] = buildWHOCurves("headcirc", "male", 12, 12);
    expect(point.p3).toBeCloseTo(43.65, 2);
    expect(point.p97).toBeCloseTo(48.48, 2);
  });
});

// whoGrowthData.js is written by scripts/who-growth-data.mjs from WHO's own
// spreadsheets. These tests are about the file staying that way.
describe("WHO tables as generated", () => {
  const names = Object.keys(who).filter((name) => Array.isArray(who[name])).sort();
  const monthly = names.filter((name) => !name.endsWith("_WEEKS"));
  const weekly = names.filter((name) => name.endsWith("_WEEKS"));

  it("has a monthly and a weekly table for each of the four measures and both sexes", () => {
    expect(monthly).toEqual([
      "BMI_FOR_AGE_BOYS", "BMI_FOR_AGE_GIRLS",
      "HEADCIRC_FOR_AGE_BOYS", "HEADCIRC_FOR_AGE_GIRLS",
      "HEIGHT_FOR_AGE_BOYS", "HEIGHT_FOR_AGE_GIRLS",
      "WEIGHT_FOR_AGE_BOYS", "WEIGHT_FOR_AGE_GIRLS",
    ]);
    expect(weekly).toEqual(monthly.map((name) => `${name}_WEEKS`));
  });

  it("still has the figures the script wrote", () => {
    const sum = createHash("sha256")
      .update(JSON.stringify(names.map((name) => [name, who[name]])))
      .digest("hex");
    expect(
      sum,
      "A figure in whoGrowthData.js was changed by hand. Check the file against WHO's tables with " +
        "`node scripts/who-growth-data.mjs --download`, and rebuild it with --write.",
    ).toBe(who.WHO_TABLES_SHA256);
  });

  it("has a row for every month from 0 to 60 and every week from 0 to 13", () => {
    for (const name of monthly) {
      const months = [...new Set(who[name].map(([month]) => month))];
      expect(months, name).toEqual(Array.from({ length: 61 }, (_, month) => month));
    }
    for (const name of weekly) {
      expect(who[name].map(([week]) => week), name).toEqual(Array.from({ length: 14 }, (_, week) => week));
    }
  });

  it("has two rows at 24 months for length/height and BMI, lying down first, and nowhere else", () => {
    for (const name of monthly) {
      const ages = who[name].map(([month]) => month);
      const twice = ages.filter((age, i) => ages.indexOf(age) !== i);
      expect(twice, name).toEqual(/^(HEIGHT|BMI)_/.test(name) ? [24] : []);
    }
    // Standing comes out 0.7 cm shorter than lying down.
    for (const table of [who.HEIGHT_FOR_AGE_BOYS, who.HEIGHT_FOR_AGE_GIRLS]) {
      const [lying, standing] = table.filter(([month]) => month === 24);
      expect(lying[2] - standing[2]).toBeCloseTo(0.7, 4);
    }
  });

  it("starts each weekly table from the same figures as the monthly one", () => {
    for (const name of monthly) expect(who[`${name}_WEEKS`][0], name).toEqual(who[name][0]);
  });

  it("has sound figures in every row", () => {
    for (const name of names) {
      for (const [age, L, M, S] of who[name]) {
        expect(Number.isInteger(age) && age >= 0, `${name} age ${age}`).toBe(true);
        expect(Number.isFinite(L) && M > 0 && S > 0 && S < 0.2, `${name} at ${age}`).toBe(true);
      }
    }
  });
});
