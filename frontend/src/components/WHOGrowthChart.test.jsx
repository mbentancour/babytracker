import { describe, it, expect, afterEach, beforeEach, vi } from "vitest";
import { render, screen, cleanup } from "@testing-library/react";
import WHOGrowthChart from "./WHOGrowthChart";
import { I18nProvider } from "../utils/i18n";
import { UnitContext } from "../utils/units";

// The charting library draws nothing without a size, so stand in for it and
// keep the rows the chart was given.
vi.mock("recharts", () => {
  const Pass = ({ children }) => <div>{children}</div>;
  const Nothing = () => null;
  return {
    ResponsiveContainer: Pass,
    ComposedChart: ({ data, children }) => (
      <div data-testid="chart" data-rows={JSON.stringify(data)}>{children}</div>
    ),
    YAxis: ({ label }) => <span data-testid="unit">{label?.value}</span>,
    Line: Nothing,
    XAxis: Nothing,
    CartesianGrid: Nothing,
    Tooltip: Nothing,
    Legend: Nothing,
  };
});

beforeEach(() => {
  vi.useFakeTimers({ toFake: ["Date"] });
  vi.setSystemTime(new Date("2026-11-01T12:00:00Z"));
});

afterEach(() => {
  cleanup();
  vi.useRealTimers();
});

// A boy born on 1 June and measured on 1 November: 153 days, 5.03 months.
function rows(units, props) {
  render(
    <I18nProvider>
      <UnitContext.Provider value={units}>
        <WHOGrowthChart sex="male" birthDate="2026-06-01" color="#000" {...props} />
      </UnitContext.Provider>
    </I18nProvider>,
  );
  return JSON.parse(screen.getByTestId("chart").dataset.rows);
}

describe("WHOGrowthChart", () => {
  it("draws WHO's lines in kg beside a weight in kg", () => {
    const data = rows("metric", { metric: "weight", valueField: "weight", unit: "kg", entries: [{ date: "2026-11-01", weight: 7.5 }] });
    const child = data.find((row) => row.child !== null);
    expect(child.child).toBe(7.5);
    expect(child.p50).toBeGreaterThan(7.4);
    expect(child.p50).toBeLessThan(7.6);
    expect(screen.getByTestId("unit").textContent).toBe("kg");
  });

  it("draws them in pounds beside a weight in pounds on a device set to imperial", () => {
    // 16.5 lb is 7.48 kg, right on the median. Against lines left in kg it
    // would sit far above the 97th percentile, which is 9.2.
    const data = rows("imperial", { metric: "weight", valueField: "weight", unit: "lb", entries: [{ date: "2026-11-01", weight: 16.5 }] });
    const child = data.find((row) => row.child !== null);
    expect(child.child).toBe(16.5);
    expect(child.p50).toBeGreaterThan(16.4);
    expect(child.p50).toBeLessThan(16.8);
    expect(child.p3).toBeLessThan(16.5);
    expect(child.p97).toBeGreaterThan(16.5);
  });

  it("draws them in inches beside a length or a head circumference in inches", () => {
    const length = rows("imperial", { metric: "height", valueField: "height", unit: "in", entries: [{ date: "2026-11-01", height: 26 }] });
    const child = length.find((row) => row.child !== null);
    expect(child.p50).toBeGreaterThan(25.8);
    expect(child.p50).toBeLessThan(26.2);
    cleanup();
    const head = rows("imperial", { metric: "headcirc", valueField: "head_circumference", unit: "in", entries: [{ date: "2026-11-01", head_circumference: 16.8 }] });
    const point = head.find((row) => row.child !== null);
    expect(point.p50).toBeGreaterThan(16.6);
    expect(point.p50).toBeLessThan(17);
  });

  it("leaves BMI as it is on a device set to imperial", () => {
    const data = rows("imperial", { metric: "bmi", valueField: "bmi", unit: "kg/m²", entries: [{ date: "2026-11-01", bmi: 17.2 }] });
    const child = data.find((row) => row.child !== null);
    expect(child.p50).toBeGreaterThan(17);
    expect(child.p50).toBeLessThan(17.6);
  });

  it("draws the first weeks from WHO's weekly rows", () => {
    const data = rows("metric", { metric: "weight", valueField: "weight", unit: "kg", entries: [] });
    const week = data.find((row) => row.ageMonths === 0.23);
    expect(week.p50).toBeCloseTo(3.488, 2);
  });

  it("says so when it has no lines for the child", () => {
    render(
      <I18nProvider>
        <WHOGrowthChart sex="" birthDate="2026-06-01" metric="weight" valueField="weight" unit="kg" entries={[]} />
      </I18nProvider>,
    );
    expect(screen.getByText("WHO percentile data is not available for this age range.")).toBeTruthy();
  });
});
