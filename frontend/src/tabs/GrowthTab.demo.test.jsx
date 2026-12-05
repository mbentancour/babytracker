import { describe, it, expect, afterEach, vi } from "vitest";
import { render, screen, cleanup } from "@testing-library/react";
import GrowthTab from "./GrowthTab";
import { I18nProvider } from "../utils/i18n";
import { PreferencesProvider } from "../utils/preferences";
import { UnitContext } from "../utils/units";
import { getMockData } from "../utils/mockData";

// The Growth tab on what demo mode gives it. The tiles read the first entry
// of each list as the latest, so this fails if the demo data is ever listed
// oldest first again, as it was until the README's picture showed it.

// The WHO chart draws with a charting library that has no size in a test.
vi.mock("../components/WHOGrowthChart", () => ({
  default: () => <div data-testid="who-chart" />,
}));

afterEach(() => {
  cleanup();
  localStorage.clear();
});

function renderDemo(id) {
  const data = getMockData(id);
  render(
    <I18nProvider>
      <PreferencesProvider>
        <UnitContext.Provider value="metric">
          <GrowthTab
            weights={data.weights}
            heights={data.heights}
            headCircumferences={data.headCircumferences}
            bmiEntries={[]}
            monthlyFeedings={data.monthlyFeedings}
            monthlySleep={data.monthlySleep}
            monthlyPumping={[]}
            child={data.children.find((child) => child.id === id)}
          />
        </UnitContext.Provider>
      </PreferencesProvider>
    </I18nProvider>,
  );
  // A tile at the top, by its label: the label, the figure and the line under it.
  const tile = (label) => screen.getAllByText(label).map((el) => el.closest(".stat-card")).find(Boolean).textContent;
  // The entry with the latest date, wherever it is in the list.
  const newest = (list) => data[list].reduce((a, b) => (b.date > a.date ? b : a));
  return { tile, newest };
}

describe.each([[1, "Emma"], [2, "Liam"]])("the Growth tab on the demo data of child %i (%s)", (id) => {
  it("shows the latest weight, height and head circumference in its tiles", () => {
    const { tile, newest } = renderDemo(id);
    expect(tile("Weight")).toContain(`${newest("weights").weight} kg`);
    expect(tile("Height")).toContain(`${newest("heights").height} cm`);
    expect(tile("Head Circ.")).toContain(`${newest("headCircumferences").head_circumference} cm`);
  });

  it("calculates the BMI from that weight and that height", () => {
    const { tile, newest } = renderDemo(id);
    const weight = newest("weights").weight;
    const height = newest("heights").height;
    expect(tile("BMI")).toContain((weight / (height / 100) ** 2).toFixed(1));
    expect(tile("BMI")).toContain(`Calculated from ${weight} kg / ${height} cm`);
  });

  it("offers WHO's lines on all four growth charts", () => {
    renderDemo(id);
    expect(screen.getAllByTitle("Toggle WHO growth percentile overlay")).toHaveLength(4);
  });
});
