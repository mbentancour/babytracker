import { describe, it, expect } from "vitest";
import {
  buildWHOCurves,
  buildWHOChartRows,
  ageInMonths,
  mapMeasurementsToAge,
  whoPercentilesAt,
  whoSteps,
  whoUnitScale,
  whoValueAt,
  METRIC_TABLES,
} from "./whoPercentiles";

describe("ageInMonths", () => {
  it("computes ~0 at birth", () => {
    expect(ageInMonths("2026-01-01", "2026-01-01")).toBeCloseTo(0, 5);
  });

  it("computes ~12 months after a year", () => {
    // 365 / 30.4375 ≈ 11.99 months
    expect(ageInMonths("2025-01-01", "2026-01-01")).toBeCloseTo(11.99, 1);
  });

  it("accepts Date objects as well as strings", () => {
    const b = new Date("2026-01-01");
    const m = new Date("2026-02-01");
    expect(ageInMonths(b, m)).toBeCloseTo(31 / 30.4375, 5);
  });
});

describe("buildWHOCurves", () => {
  it("returns empty for unknown metric or missing sex", () => {
    expect(buildWHOCurves("bogus", "male", 0, 24)).toEqual([]);
    expect(buildWHOCurves("weight", "", 0, 24)).toEqual([]);
  });

  it("produces monotonically increasing percentiles at each age", () => {
    const curves = buildWHOCurves("weight", "male", 0, 24);
    expect(curves.length).toBeGreaterThan(0);
    for (const point of curves) {
      // p3 < p15 < p50 < p85 < p97 must always hold — a broken LMS/z mapping
      // would cross these.
      expect(point.p3).toBeLessThan(point.p15);
      expect(point.p15).toBeLessThan(point.p50);
      expect(point.p50).toBeLessThan(point.p85);
      expect(point.p85).toBeLessThan(point.p97);
    }
  });

  it("p50 equals the table's M value at an exact table age", () => {
    // At z=0 the LMS formula collapses to M, so the median curve must equal
    // the raw M parameter at any age that's a table row.
    const table = METRIC_TABLES.weight.boys;
    const [ageMonths, , M] = table[6]; // some interior row
    const curves = buildWHOCurves("weight", "male", ageMonths, ageMonths, 1);
    const pt = curves.find((p) => p.ageMonths === ageMonths);
    expect(pt).toBeDefined();
    expect(pt.p50).toBeCloseTo(M, 2);
  });

  it("gives boys a higher median weight than girls at 12 months", () => {
    const boys = buildWHOCurves("weight", "male", 12, 12);
    const girls = buildWHOCurves("weight", "female", 12, 12);
    expect(boys[0].p50).toBeGreaterThan(girls[0].p50);
  });
});

describe("mapMeasurementsToAge", () => {
  it("returns empty without a birth date", () => {
    expect(mapMeasurementsToAge([{ date: "2026-01-01", weight: 5 }], "weight", null)).toEqual([]);
  });

  it("drops entries missing the value or date, and out-of-range ages", () => {
    const birth = "2026-01-01";
    const entries = [
      { date: "2026-02-01", weight: 5 }, // ~1mo — kept
      { date: "2026-02-01", weight: null }, // no value — dropped
      { weight: 6 }, // no date — dropped
      { date: "2035-01-01", weight: 20 }, // >60mo — dropped
    ];
    const out = mapMeasurementsToAge(entries, "weight", birth);
    expect(out).toHaveLength(1);
    expect(out[0].weight).toBe(5);
    expect(out[0].ageMonths).toBeGreaterThan(0);
    expect(out[0].ageMonths).toBeLessThan(2);
  });
});

// What WHO prints beside L, M and S in its z-score tables: the value at -2 SD,
// the median and the value at +2 SD, to one decimal. Copied from the
// spreadsheets by a script. They are a second form of the same standard, so
// they check the figures, the formula and the choice of row together.
const WEEK = 7 / 30.4375;
const AFTER = 0.001;
const PUBLISHED = [
  ["weight", "male", "week 1", 1 * WEEK, 2.6, 3.5, 4.6],
  ["weight", "male", "week 2", 2 * WEEK, 2.8, 3.8, 4.9],
  ["weight", "male", "week 6", 6 * WEEK, 3.8, 4.9, 6.3],
  ["weight", "male", "6 months", 6, 6.4, 7.9, 9.8],
  ["weight", "male", "12 months", 12, 7.7, 9.6, 12.0],
  ["weight", "male", "18 months", 18, 8.8, 10.9, 13.7],
  ["weight", "male", "24 months", 24, 9.7, 12.2, 15.3],
  ["weight", "male", "36 months", 36, 11.3, 14.3, 18.3],
  ["weight", "male", "60 months", 60, 14.1, 18.3, 24.2],
  ["weight", "female", "week 1", 1 * WEEK, 2.5, 3.3, 4.4],
  ["weight", "female", "week 2", 2 * WEEK, 2.7, 3.6, 4.7],
  ["weight", "female", "week 6", 6 * WEEK, 3.5, 4.6, 6.0],
  ["weight", "female", "6 months", 6, 5.7, 7.3, 9.3],
  ["weight", "female", "12 months", 12, 7.0, 8.9, 11.5],
  ["weight", "female", "18 months", 18, 8.1, 10.2, 13.2],
  ["weight", "female", "24 months", 24, 9.0, 11.5, 14.8],
  ["weight", "female", "36 months", 36, 10.8, 13.9, 18.1],
  ["weight", "female", "60 months", 60, 13.7, 18.2, 24.9],
  ["height", "male", "week 1", 1 * WEEK, 47.3, 51.1, 54.9],
  ["height", "male", "week 2", 2 * WEEK, 48.5, 52.3, 56.2],
  ["height", "male", "week 6", 6 * WEEK, 52.3, 56.2, 60.2],
  ["height", "male", "6 months", 6, 63.3, 67.6, 71.9],
  ["height", "male", "12 months", 12, 71.0, 75.7, 80.5],
  ["height", "male", "18 months", 18, 76.9, 82.3, 87.7],
  ["height", "male", "24 months, lying down", 24, 81.7, 87.8, 93.9],
  ["height", "male", "24 months, standing", 24 + AFTER, 81.0, 87.1, 93.2],
  ["height", "male", "36 months", 36, 88.7, 96.1, 103.5],
  ["height", "male", "60 months", 60, 100.7, 110.0, 119.2],
  ["height", "female", "week 1", 1 * WEEK, 46.6, 50.3, 54.1],
  ["height", "female", "week 2", 2 * WEEK, 47.7, 51.5, 55.3],
  ["height", "female", "week 6", 6 * WEEK, 51.1, 55.1, 59.0],
  ["height", "female", "6 months", 6, 61.2, 65.7, 70.3],
  ["height", "female", "12 months", 12, 68.9, 74.0, 79.2],
  ["height", "female", "18 months", 18, 74.9, 80.7, 86.5],
  ["height", "female", "24 months, lying down", 24, 80.0, 86.4, 92.9],
  ["height", "female", "24 months, standing", 24 + AFTER, 79.3, 85.7, 92.2],
  ["height", "female", "36 months", 36, 87.4, 95.1, 102.7],
  ["height", "female", "60 months", 60, 99.9, 109.4, 118.9],
  ["bmi", "male", "week 1", 1 * WEEK, 10.8, 13.3, 16.1],
  ["bmi", "male", "week 2", 2 * WEEK, 11.2, 13.6, 16.4],
  ["bmi", "male", "week 6", 6 * WEEK, 13.0, 15.6, 18.6],
  ["bmi", "male", "6 months", 6, 14.7, 17.3, 20.5],
  ["bmi", "male", "12 months", 12, 14.4, 16.8, 19.8],
  ["bmi", "male", "18 months", 18, 13.9, 16.1, 19.0],
  ["bmi", "male", "24 months, lying down", 24, 13.6, 15.7, 18.5],
  ["bmi", "male", "24 months, standing", 24 + AFTER, 13.8, 16.0, 18.9],
  ["bmi", "male", "36 months", 36, 13.4, 15.6, 18.4],
  ["bmi", "male", "60 months", 60, 12.9, 15.2, 18.3],
  ["bmi", "female", "week 1", 1 * WEEK, 10.7, 13.2, 15.9],
  ["bmi", "female", "week 2", 2 * WEEK, 11.0, 13.5, 16.2],
  ["bmi", "female", "week 6", 6 * WEEK, 12.5, 15.1, 18.2],
  ["bmi", "female", "6 months", 6, 14.1, 16.9, 20.3],
  ["bmi", "female", "12 months", 12, 13.8, 16.4, 19.6],
  ["bmi", "female", "18 months", 18, 13.3, 15.7, 18.8],
  ["bmi", "female", "24 months, lying down", 24, 13.1, 15.4, 18.4],
  ["bmi", "female", "24 months, standing", 24 + AFTER, 13.3, 15.7, 18.7],
  ["bmi", "female", "36 months", 36, 13.1, 15.4, 18.4],
  ["bmi", "female", "60 months", 60, 12.7, 15.3, 18.8],
  ["headcirc", "male", "week 1", 1 * WEEK, 32.7, 35.2, 37.6],
  ["headcirc", "male", "week 2", 2 * WEEK, 33.5, 35.9, 38.2],
  ["headcirc", "male", "week 6", 6 * WEEK, 35.7, 38.1, 40.4],
  ["headcirc", "male", "6 months", 6, 40.9, 43.3, 45.8],
  ["headcirc", "male", "12 months", 12, 43.5, 46.1, 48.6],
  ["headcirc", "male", "18 months", 18, 44.7, 47.4, 50.0],
  ["headcirc", "male", "24 months", 24, 45.5, 48.3, 51.0],
  ["headcirc", "male", "36 months", 36, 46.6, 49.5, 52.3],
  ["headcirc", "male", "60 months", 60, 47.7, 50.7, 53.7],
  ["headcirc", "female", "week 1", 1 * WEEK, 32.2, 34.6, 36.9],
  ["headcirc", "female", "week 2", 2 * WEEK, 32.9, 35.2, 37.5],
  ["headcirc", "female", "week 6", 6 * WEEK, 34.9, 37.3, 39.6],
  ["headcirc", "female", "6 months", 6, 39.6, 42.2, 44.8],
  ["headcirc", "female", "12 months", 12, 42.2, 44.9, 47.6],
  ["headcirc", "female", "18 months", 18, 43.5, 46.2, 49.0],
  ["headcirc", "female", "24 months", 24, 44.4, 47.2, 50.0],
  ["headcirc", "female", "36 months", 36, 45.7, 48.5, 51.3],
  ["headcirc", "female", "60 months", 60, 47.1, 49.9, 52.8],
];

describe("the lines against the values WHO publishes", () => {
  it.each(PUBLISHED)("%s, %s, at %s", (metric, sex, _when, age, low, median, high) => {
    expect(Math.abs(whoValueAt(metric, sex, age, -2) - low)).toBeLessThanOrEqual(0.0501);
    expect(Math.abs(whoValueAt(metric, sex, age, 0) - median)).toBeLessThanOrEqual(0.0501);
    expect(Math.abs(whoValueAt(metric, sex, age, 2) - high)).toBeLessThanOrEqual(0.0501);
  });

  it("is null outside birth to 5 years and for a measure or sex it does not know", () => {
    expect(whoValueAt("weight", "male", -0.1, 0)).toBeNull();
    expect(whoValueAt("weight", "male", 60.1, 0)).toBeNull();
    expect(whoValueAt("bogus", "male", 12, 0)).toBeNull();
    expect(whoValueAt("weight", "", 12, 0)).toBeNull();
    expect(whoPercentilesAt("weight", "male", 61)).toBeNull();
  });
});

describe("the first weeks", () => {
  it("follows WHO's weekly rows instead of a straight line from birth to one month", () => {
    // WHO's median for a boy is 3.3464 kg at birth, 3.4879 kg at one week and
    // 4.4709 kg at one month. A straight line from birth to one month passes
    // 3.605 kg at one week, about 0.12 kg too high.
    expect(whoValueAt("weight", "male", WEEK, 0)).toBeCloseTo(3.4879, 4);
    expect(whoValueAt("weight", "male", 0, 0)).toBeCloseTo(3.3464, 4);
    expect(whoValueAt("weight", "male", 1, 0)).toBeCloseTo(4.4709, 4);
  });

  it("has a row for each of the first 13 weeks in every table", () => {
    for (const metric of Object.keys(METRIC_TABLES)) {
      for (const sex of ["boys", "girls"]) {
        const ages = METRIC_TABLES[metric][sex].map(([age]) => age);
        for (let week = 1; week <= 13; week += 1) {
          expect(ages.some((age) => Math.abs(age - week * WEEK) < 1e-9), `${metric} ${sex} week ${week}`).toBe(true);
        }
        expect(ages, `${metric} ${sex}`).toEqual([...ages].sort((a, b) => a - b));
      }
    }
  });
});

describe("the step at 24 months", () => {
  it("is in length/height and BMI, and in nothing else", () => {
    for (const sex of ["male", "female"]) {
      expect(whoSteps("height", sex)).toEqual([24]);
      expect(whoSteps("bmi", sex)).toEqual([24]);
      expect(whoSteps("weight", sex)).toEqual([]);
      expect(whoSteps("headcirc", sex)).toEqual([]);
    }
    expect(whoSteps("bogus", "male")).toEqual([]);
  });

  it("gives the lying-down figures up to 24 months and the standing ones after", () => {
    // WHO, boys: 87.8161 cm lying down and 87.1161 cm standing at 24 months.
    expect(whoValueAt("height", "male", 24, 0)).toBeCloseTo(87.8161, 4);
    expect(whoValueAt("height", "male", 24 + AFTER, 0)).toBeCloseTo(87.1161, 2);
    // Just before, the line is still heading for the lying-down figure.
    expect(whoValueAt("height", "male", 23.99, 0)).toBeGreaterThan(87.8);
    // BMI steps the other way: 15.7356 lying down, 16.0189 standing.
    expect(whoValueAt("bmi", "male", 24, 0)).toBeCloseTo(15.7356, 4);
    expect(whoValueAt("bmi", "male", 24 + AFTER, 0)).toBeCloseTo(16.0189, 3);
  });
});

describe("units", () => {
  it("leaves WHO's figures alone on a metric device and for BMI", () => {
    expect(whoUnitScale("weight", "metric")).toBe(1);
    expect(whoUnitScale("height", "metric")).toBe(1);
    expect(whoUnitScale("bmi", "imperial")).toBe(1);
  });

  it("turns kg into pounds and cm into inches on a device set to imperial", () => {
    expect(whoUnitScale("weight", "imperial")).toBeCloseTo(2.20462, 5);
    expect(whoUnitScale("height", "imperial")).toBeCloseTo(0.393701, 6);
    expect(whoUnitScale("headcirc", "imperial")).toBeCloseTo(0.393701, 6);
    // A boy's median at 5 months: 7.5105 kg is 16.558 lb, 65.9026 cm is 25.946 in.
    expect(whoPercentilesAt("weight", "male", 5, whoUnitScale("weight", "imperial")).p50).toBeCloseTo(16.558, 3);
    expect(whoPercentilesAt("height", "male", 5, whoUnitScale("height", "imperial")).p50).toBeCloseTo(25.946, 3);
    expect(buildWHOCurves("weight", "male", 5, 5, 1, whoUnitScale("weight", "imperial"))[0].p50).toBeCloseTo(16.558, 3);
  });
});

describe("buildWHOChartRows", () => {
  const rows = (options) => buildWHOChartRows({ metric: "height", sex: "male", maxAge: 36, valueField: "height", ...options });

  it("returns nothing for an unknown measure or a missing sex", () => {
    expect(buildWHOChartRows({ metric: "bogus", sex: "male", maxAge: 12 })).toEqual([]);
    expect(buildWHOChartRows({ metric: "weight", sex: "", maxAge: 12 })).toEqual([]);
  });

  it("has a row every step, in order of age, each with the five lines", () => {
    const ages = rows().map((row) => row.ageMonths);
    expect(ages).toEqual([...ages].sort((a, b) => a - b));
    for (let month = 0; month <= 36; month += 1) expect(ages).toContain(month);
    for (const row of rows()) {
      expect(row.p3).toBeLessThan(row.p15);
      expect(row.p15).toBeLessThan(row.p50);
      expect(row.p50).toBeLessThan(row.p85);
      expect(row.p85).toBeLessThan(row.p97);
      expect(row.child).toBeNull();
    }
  });

  it("has a row for each of WHO's first 13 weeks", () => {
    const ages = rows().map((row) => row.ageMonths);
    for (let week = 1; week <= 13; week += 1) expect(ages).toContain(Math.round(week * WEEK * 1000) / 1000);
  });

  it("draws the step: a row at 24 months and one just after it", () => {
    const at = rows().find((row) => row.ageMonths === 24);
    const after = rows().find((row) => row.ageMonths === 24.001);
    expect(at.p50).toBeCloseTo(87.816, 3);
    expect(after.p50).toBeCloseTo(87.117, 3);
  });

  it("has no row after the step when the chart ends at 24 months or before", () => {
    expect(rows({ maxAge: 24 }).some((row) => row.ageMonths > 24)).toBe(false);
    expect(rows({ maxAge: 12 }).some((row) => row.ageMonths > 12)).toBe(false);
  });

  it("puts each of the child's measurements on a row of its own, at its exact age", () => {
    const childPoints = [
      { ageMonths: 3.417, height: 62.5 },
      { ageMonths: 24.3, height: 88 },
    ];
    const withChild = rows({ childPoints }).filter((row) => row.child !== null);
    expect(withChild.map((row) => [row.ageMonths, row.child])).toEqual([[3.417, 62.5], [24.3, 88]]);
    // Its lines are WHO's at that age, not a blend of the rows around it: at
    // 24.3 months that is the standing figure, well under the lying-down one.
    expect(withChild[1].p50).toBeCloseTo(whoValueAt("height", "male", 24.3, 0), 3);
    expect(withChild[1].p50).toBeLessThan(87.5);
  });

  it("leaves out a measurement beyond the end of the chart", () => {
    const withChild = rows({ maxAge: 12, childPoints: [{ ageMonths: 13, height: 77 }] });
    expect(withChild.every((row) => row.child === null)).toBe(true);
  });

  it("converts the lines, and not the child's own value, with the scale", () => {
    const childPoints = [{ ageMonths: 5, weight: 16.5 }];
    const [row] = buildWHOChartRows({
      metric: "weight", sex: "male", maxAge: 12, childPoints, valueField: "weight", scale: whoUnitScale("weight", "imperial"),
    }).filter((r) => r.child !== null);
    expect(row.child).toBe(16.5);
    expect(row.p50).toBeCloseTo(16.558, 3);
  });
});
