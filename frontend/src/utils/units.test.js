import { describe, it, expect } from "vitest";
import { unitsPerMetric, KG_PER_LB, CM_PER_IN } from "./units";

describe("unitsPerMetric", () => {
  it("is 1 on a metric device, whatever the kind", () => {
    expect(unitsPerMetric("weight", "metric")).toBe(1);
    expect(unitsPerMetric("length", "metric")).toBe(1);
    expect(unitsPerMetric("weight", undefined)).toBe(1);
  });

  it("is pounds in a kilogram and inches in a centimetre on a device set to imperial", () => {
    expect(unitsPerMetric("weight", "imperial")).toBeCloseTo(2.2046226, 6);
    expect(unitsPerMetric("length", "imperial")).toBeCloseTo(0.3937008, 6);
    expect(1 / unitsPerMetric("weight", "imperial")).toBe(KG_PER_LB);
    expect(1 / unitsPerMetric("length", "imperial")).toBeCloseTo(CM_PER_IN, 12);
  });

  it("is 1 for anything that is neither a weight nor a length", () => {
    expect(unitsPerMetric(null, "imperial")).toBe(1);
    expect(unitsPerMetric("volume", "imperial")).toBe(1);
  });
});
