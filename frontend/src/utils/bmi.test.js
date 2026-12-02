import { describe, it, expect } from "vitest";
import { bmiFrom, pairedBMI, BMI_MAX_DAYS_APART } from "./bmi";

describe("bmiFrom", () => {
  it("is kg over metres squared on a metric device", () => {
    expect(bmiFrom(7.5, 66, "metric")).toBeCloseTo(17.2176, 4);
  });

  it("converts pounds and inches first on a device set to imperial", () => {
    // 16.5 lb is 7.484 kg and 26 in is 66.04 cm. Taken as kg and cm they
    // would give 244.1.
    expect(bmiFrom(16.5, 26, "imperial")).toBeCloseTo(17.16, 2);
  });

  it("takes figures that arrive as text", () => {
    expect(bmiFrom("7.5", "66", "metric")).toBeCloseTo(17.2176, 4);
  });
});

describe("pairedBMI", () => {
  const weight = (date, value, id = date) => ({ id, date, weight: value });
  const height = (date, value, id = date) => ({ id, date, height: value });

  it("allows three days between the two measurements", () => {
    expect(BMI_MAX_DAYS_APART).toBe(3);
  });

  it("pairs a weight with a length from the same day", () => {
    const pairs = pairedBMI([weight("2026-11-01", 7.5)], [height("2026-11-01", 66)], "metric");
    expect(pairs).toHaveLength(1);
    expect(pairs[0].date).toBe("2026-11-01");
    expect(pairs[0].bmi).toBeCloseTo(17.2176, 4);
    expect(pairs[0].weight.weight).toBe(7.5);
    expect(pairs[0].height.height).toBe(66);
  });

  it("pairs across up to three days, in either direction", () => {
    const heights = [height("2026-11-04", 66)];
    expect(pairedBMI([weight("2026-11-01", 7.5)], heights, "metric")).toHaveLength(1);
    expect(pairedBMI([weight("2026-11-07", 7.5)], heights, "metric")).toHaveLength(1);
  });

  it("gives no BMI when the nearest length is four days away or more", () => {
    const heights = [height("2026-11-05", 66)];
    expect(pairedBMI([weight("2026-11-01", 7.5)], heights, "metric")).toEqual([]);
    expect(pairedBMI([weight("2026-11-09", 7.5)], heights, "metric")).toEqual([]);
    // The case this rule is for: weighed every week, measured a month ago.
    expect(pairedBMI([weight("2026-12-01", 8.1)], [height("2026-11-01", 66)], "metric")).toEqual([]);
  });

  it("uses the closest length when several are within reach", () => {
    const heights = [height("2026-11-03", 67), height("2026-11-01", 66.2), height("2026-10-29", 66)];
    const [pair] = pairedBMI([weight("2026-11-02", 7.5)], heights, "metric");
    // 2026-11-01 and 2026-11-03 are both a day away: the first in the list wins.
    expect(pair.height.height).toBe(67);
    const [exact] = pairedBMI([weight("2026-11-01", 7.5)], heights, "metric");
    expect(exact.height.height).toBe(66.2);
  });

  it("counts calendar days, whatever the time of day and across a change of month", () => {
    const pairs = pairedBMI([weight("2026-12-02T23:30:00", 7.5)], [height("2026-11-29T00:10:00", 66)], "metric");
    expect(pairs).toHaveLength(1);
    expect(pairs[0].date).toBe("2026-12-02");
  });

  it("gives one BMI per paired weight, newest first", () => {
    const weights = [weight("2026-09-01", 6.4), weight("2026-11-01", 7.5), weight("2026-10-01", 7), weight("2026-10-15", 7.2)];
    const heights = [height("2026-11-02", 66), height("2026-10-01", 63.5), height("2026-09-03", 61)];
    expect(pairedBMI(weights, heights, "metric").map((pair) => pair.date)).toEqual(["2026-11-01", "2026-10-01", "2026-09-01"]);
  });

  it("converts on a device set to imperial", () => {
    const [pair] = pairedBMI([weight("2026-11-01", 16.5)], [height("2026-11-01", 26)], "imperial");
    expect(pair.bmi).toBeCloseTo(17.16, 2);
  });

  it("skips entries without a date or with a figure that is not above zero", () => {
    const weights = [weight(null, 7.5), weight("2026-11-01", 0), weight("2026-11-01", "abc")];
    expect(pairedBMI(weights, [height("2026-11-01", 66)], "metric")).toEqual([]);
    expect(pairedBMI([weight("2026-11-01", 7.5)], [height("2026-11-01", 0), height(null, 66)], "metric")).toEqual([]);
  });

  it("copes with no lists at all", () => {
    expect(pairedBMI(undefined, undefined, "metric")).toEqual([]);
    expect(pairedBMI([weight("2026-11-01", 7.5)], [], "metric")).toEqual([]);
  });
});
