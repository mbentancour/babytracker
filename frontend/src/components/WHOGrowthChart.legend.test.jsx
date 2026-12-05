import { describe, it, expect, afterEach, vi } from "vitest";
import { cloneElement } from "react";
import { render, cleanup } from "@testing-library/react";
import WHOGrowthChart from "./WHOGrowthChart";
import { I18nProvider } from "../utils/i18n";
import { UnitContext } from "../utils/units";

// The real charting library this time, so that the legend is the one it
// draws. It is only handed a size, since in a test it has none of its own.
vi.mock("recharts", async (importOriginal) => ({
  ...(await importOriginal()),
  ResponsiveContainer: ({ children }) => cloneElement(children, { width: 600, height: 280 }),
}));

afterEach(cleanup);

describe("WHOGrowthChart's legend", () => {
  it("lists the lines from the 3rd percentile to the 97th, then the child", () => {
    const { container } = render(
      <I18nProvider>
        <UnitContext.Provider value="metric">
          <WHOGrowthChart
            metric="weight"
            sex="female"
            birthDate="2026-06-01"
            entries={[{ date: "2026-11-01", weight: 7 }]}
            valueField="weight"
            unit="kg"
            color="#000"
          />
        </UnitContext.Provider>
      </I18nProvider>,
    );
    const names = [...container.querySelectorAll(".recharts-legend-item-text")].map((item) => item.textContent);
    // Sorted by name, as the library does unless told otherwise, P15 comes first.
    expect(names).toEqual(["P3", "P15", "P50", "P85", "P97", "Your child"]);
  });
});
