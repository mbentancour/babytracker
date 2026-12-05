import { describe, it, expect } from "vitest";
import { getMockData } from "./mockData";
import { pairedBMI } from "./bmi";
import { ageInMonths, whoValueAt } from "./whoPercentiles";

// Demo mode shows this data in place of the server's, so it has to come in
// the shape the server gives and has to look like a real child: the README's
// pictures are taken from it.

// [list, field holding the value, the WHO measure it is compared with]
const GROWTH_LISTS = [
  ["weights", "weight", "weight"],
  ["heights", "height", "height"],
  ["headCircumferences", "head_circumference", "headcirc"],
];

// The outermost lines the Growth tab draws.
const Z_3RD = -1.8808;
const Z_97TH = 1.8808;

const today = () => {
  const now = new Date();
  const pad = (n) => String(n).padStart(2, "0");
  return `${now.getFullYear()}-${pad(now.getMonth() + 1)}-${pad(now.getDate())}`;
};

describe.each([[1, "Emma"], [2, "Liam"]])("the demo data of child %i (%s)", (id, name) => {
  const data = getMockData(id);
  const child = data.children.find((c) => c.id === id);

  it("is that child's, and the child has a sex for WHO's lines", () => {
    expect(child.first_name).toBe(name);
    expect(["female", "male"]).toContain(child.sex);
  });

  it.each(GROWTH_LISTS)("lists %s as the server does: newest first, with numbers", (list, field) => {
    const entries = data[list];
    expect(entries.length).toBeGreaterThanOrEqual(2);
    for (const entry of entries) {
      expect(entry.child).toBe(id);
      expect(entry.date).toMatch(/^\d{4}-\d{2}-\d{2}$/);
      expect(typeof entry[field]).toBe("number");
    }
    const dates = entries.map((entry) => entry.date);
    expect(dates).toEqual([...dates].sort().reverse());
    expect(new Set(dates).size).toBe(dates.length);
    expect(new Set(entries.map((entry) => entry.id)).size).toBe(entries.length);
  });

  it.each(GROWTH_LISTS)("has %s from birth at the earliest to today at the latest", (list) => {
    const dates = data[list].map((entry) => entry.date);
    expect(dates[0]).toBe(today());
    expect(dates[dates.length - 1] >= child.birth_date).toBe(true);
  });

  it.each(GROWTH_LISTS)("keeps %s between WHO's 3rd and 97th percentile lines", (list, field, measure) => {
    for (const entry of data[list]) {
      const age = ageInMonths(child.birth_date, entry.date);
      expect(entry[field], `${list} on ${entry.date}`).toBeGreaterThan(whoValueAt(measure, child.sex, age, Z_3RD));
      expect(entry[field], `${list} on ${entry.date}`).toBeLessThan(whoValueAt(measure, child.sex, age, Z_97TH));
    }
  });

  it("gives calculated BMIs for a chart, the latest from today, all between WHO's lines", () => {
    const pairs = pairedBMI(data.weights, data.heights, "metric");
    expect(pairs.length).toBeGreaterThanOrEqual(3);
    expect(pairs[0].date).toBe(today());
    expect(pairs[0].weight).toBe(data.weights[0]);
    expect(pairs[0].height).toBe(data.heights[0]);
    for (const pair of pairs) {
      const age = ageInMonths(child.birth_date, pair.date);
      expect(pair.bmi, `BMI on ${pair.date}`).toBeGreaterThan(whoValueAt("bmi", child.sex, age, Z_3RD));
      expect(pair.bmi, `BMI on ${pair.date}`).toBeLessThan(whoValueAt("bmi", child.sex, age, Z_97TH));
    }
  });
});

describe("Emma's demo data", () => {
  it("starts at birth, so her charts start where WHO's lines do", () => {
    const data = getMockData(1);
    const birth = data.children[0].birth_date;
    for (const [list] of GROWTH_LISTS) {
      expect(data[list][data[list].length - 1].date, list).toBe(birth);
    }
  });
});
