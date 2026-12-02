import { describe, it, expect, afterEach, vi } from "vitest";
import { render, screen, cleanup, fireEvent } from "@testing-library/react";
import GrowthTab from "./GrowthTab";
import { I18nProvider } from "../utils/i18n";
import { PreferencesProvider } from "../utils/preferences";
import { UnitContext } from "../utils/units";
import { getDisplayLocale } from "../utils/formatters";

// The WHO chart draws with a charting library that has no size in a test.
// What matters here is what the Growth tab hands it.
const whoCharts = [];
vi.mock("../components/WHOGrowthChart", () => ({
  default: (props) => {
    whoCharts.push(props);
    return <div data-testid="who-chart" />;
  },
}));

afterEach(() => {
  cleanup();
  localStorage.clear();
  whoCharts.length = 0;
});

const BOY = { id: 1, birth_date: "2026-06-01", sex: "male" };
const shortDate = (date) => new Date(date).toLocaleDateString(getDisplayLocale());

function renderTab({ weights = [], heights = [], bmiEntries = [], units = "metric", prefs } = {}) {
  if (prefs) localStorage.setItem("babytracker_preferences", JSON.stringify(prefs));
  render(
    <I18nProvider>
      <PreferencesProvider>
        <UnitContext.Provider value={units}>
          <GrowthTab
            weights={weights}
            heights={heights}
            headCircumferences={[]}
            bmiEntries={bmiEntries}
            monthlyFeedings={[]}
            monthlySleep={[]}
            monthlyPumping={[]}
            child={BOY}
          />
        </UnitContext.Provider>
      </PreferencesProvider>
    </I18nProvider>,
  );
  // The BMI tile at the top: its label, its figure and the line under it.
  const tile = screen.getAllByText("BMI").map((el) => el.closest(".stat-card")).find(Boolean);
  return tile.textContent;
}

describe("the calculated BMI", () => {
  it("comes from a weight and a height measured the same day, and says which and when", () => {
    const tile = renderTab({
      weights: [{ id: 1, date: "2026-11-01", weight: 7.5 }],
      heights: [{ id: 1, date: "2026-11-01", height: 66 }],
    });
    expect(tile).toContain("17.2");
    expect(tile).toContain(`Calculated from 7.5 kg / 66 cm · ${shortDate("2026-11-01")}`);
  });

  it("converts pounds and inches on a device set to imperial", () => {
    // Taken as kg and cm these two figures would give 244.1.
    const tile = renderTab({
      units: "imperial",
      weights: [{ id: 1, date: "2026-11-01", weight: 16.5 }],
      heights: [{ id: 1, date: "2026-11-01", height: 26 }],
    });
    expect(tile).toContain("17.2");
    expect(tile).not.toContain("244");
    expect(tile).toContain("Calculated from 16.5 lb / 26 in");
  });

  it("does not pair a new weight with a height from a month before", () => {
    // 8.1 kg with the 66 cm of a month earlier would read 18.6.
    const tile = renderTab({
      weights: [{ id: 2, date: "2026-12-01", weight: 8.1 }, { id: 1, date: "2026-11-01", weight: 7.5 }],
      heights: [{ id: 1, date: "2026-11-01", height: 66 }],
    });
    expect(tile).toContain("17.2");
    expect(tile).not.toContain("18.6");
    expect(tile).toContain(`Calculated from 7.5 kg / 66 cm · ${shortDate("2026-11-01")}`);
  });

  it("says what is missing when no weight and height were taken within three days of each other", () => {
    const tile = renderTab({
      weights: [{ id: 1, date: "2026-12-01", weight: 8.1 }],
      heights: [{ id: 1, date: "2026-11-01", height: 66 }],
    });
    expect(tile).toContain("—");
    expect(tile).toContain("Weight and height are more than 3 days apart");
  });

  it("only says there is no data when either measurement is missing altogether", () => {
    const tile = renderTab({ weights: [{ id: 1, date: "2026-12-01", weight: 8.1 }] });
    expect(tile).toContain("No data yet");
    expect(tile).not.toContain("days apart");
  });

  it("is not calculated when that is switched off in the settings", () => {
    const tile = renderTab({
      prefs: { autoCalculateBMI: false },
      weights: [{ id: 1, date: "2026-11-01", weight: 7.5 }],
      heights: [{ id: 1, date: "2026-11-01", height: 66 }],
    });
    expect(tile).not.toContain("17.2");
    expect(tile).toContain("No data yet");
  });

  it("gives way to a BMI entered by hand", () => {
    const tile = renderTab({
      weights: [{ id: 1, date: "2026-11-01", weight: 7.5 }],
      heights: [{ id: 1, date: "2026-11-01", height: 66 }],
      bmiEntries: [{ id: 1, date: "2026-10-20", bmi: 16.4 }],
    });
    expect(tile).toContain("16.4");
    expect(tile).toContain("Doctor value");
  });
});

describe("the BMI chart against WHO's lines", () => {
  const openWho = () => {
    for (const button of screen.getAllByTitle("Toggle WHO growth percentile overlay")) fireEvent.click(button);
    return whoCharts.filter((props) => props.metric === "bmi").pop();
  };

  it("is given the entered and the calculated figures, each with its day", () => {
    renderTab({
      weights: [{ id: 2, date: "2026-11-01", weight: 7.5 }, { id: 1, date: "2026-10-01", weight: 7 }],
      heights: [{ id: 2, date: "2026-11-01", height: 66 }, { id: 1, date: "2026-10-01", height: 63.5 }],
      bmiEntries: [{ id: 1, date: "2026-09-01", bmi: 16.4 }],
    });
    expect(openWho().entries).toEqual([
      { date: "2026-09-01", bmi: 16.4 },
      { date: "2026-10-01", bmi: 17.4 },
      { date: "2026-11-01", bmi: 17.2 },
    ]);
  });

  it("shows the entered figure alone on a day that has both", () => {
    renderTab({
      weights: [{ id: 1, date: "2026-11-01", weight: 7.5 }],
      heights: [{ id: 1, date: "2026-11-01", height: 66 }],
      bmiEntries: [{ id: 1, date: "2026-11-01", bmi: 16.9 }],
    });
    expect(openWho().entries).toEqual([{ date: "2026-11-01", bmi: 16.9 }]);
  });

  it("leaves out a weight that has no height close to it", () => {
    renderTab({
      weights: [{ id: 2, date: "2026-12-01", weight: 8.1 }, { id: 1, date: "2026-11-01", weight: 7.5 }],
      heights: [{ id: 1, date: "2026-11-01", height: 66 }],
    });
    expect(openWho().entries).toEqual([{ date: "2026-11-01", bmi: 17.2 }]);
  });
});
