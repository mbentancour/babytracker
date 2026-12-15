import { afterEach, describe, expect, it, vi } from "vitest";
import { cleanup, fireEvent, render, screen, within } from "@testing-library/react";
import OverviewTab from "./OverviewTab";
import { I18nProvider } from "../utils/i18n";
import { PreferencesProvider } from "../utils/preferences";

afterEach(() => {
  cleanup();
  vi.useRealTimers();
  vi.unstubAllGlobals();
  localStorage.clear();
});

function renderOverview({ sleepEntries = [], weeklySleep = [], temperatures = [], medications = [], onDeleteEntry } = {}) {
  return render(
    <I18nProvider>
      <PreferencesProvider>
        <OverviewTab
          feedings={[]}
          weeklyFeedings={[]}
          sleepEntries={sleepEntries}
          weeklySleep={weeklySleep}
          changes={[]}
          weeklyChanges={[]}
          tummyTimes={[]}
          weeklyTummyTimes={[]}
          pumpingSessions={[]}
          weeklyPumping={[]}
          temperatures={temperatures}
          medications={medications}
          onDeleteEntry={onDeleteEntry}
        />
      </PreferencesProvider>
    </I18nProvider>,
  );
}

function sleepEntry(id, start, end, nap) {
  return {
    id,
    start: start.toISOString(),
    end: end.toISOString(),
    duration: `${String((end - start) / 3600000).padStart(2, "0")}:00:00`,
    nap,
  };
}

describe("OverviewTab sleep controls", () => {
  it("defaults the sleep statistic to today and can switch to the rolling 24 hours", () => {
    vi.useFakeTimers();
    vi.setSystemTime(new Date(2026, 9, 5, 15, 0, 0));
    const yesterday = new Date(2026, 9, 4, 15, 0, 0);
    const lastNightEnd = new Date(2026, 9, 4, 23, 0, 0);
    const todayStart = new Date(2026, 9, 5, 13, 0, 0);
    const todayEnd = new Date(2026, 9, 5, 14, 0, 0);

    renderOverview({
      sleepEntries: [
        sleepEntry(1, yesterday, lastNightEnd, false),
        sleepEntry(2, todayStart, todayEnd, true),
      ],
    });

    expect(screen.getByText("1.0h")).toBeTruthy();
    const periodToggle = screen.getByRole("group", { name: "Sleep period" });
    fireEvent.click(within(periodToggle).getByRole("button", { name: "24h" }));
    expect(screen.getByText("9.0h")).toBeTruthy();
    expect(within(periodToggle).getByRole("button", { name: "24h" }).getAttribute("aria-pressed")).toBe("true");
  });

  it("filters the sleep rhythm timeline by nap or night sleep", () => {
    vi.useFakeTimers();
    vi.setSystemTime(new Date(2026, 9, 5, 15, 0, 0));
    renderOverview({
      sleepEntries: [
        sleepEntry(1, new Date(2026, 9, 5, 13, 0, 0), new Date(2026, 9, 5, 14, 0, 0), true),
        sleepEntry(2, new Date(2026, 9, 5, 9, 0, 0), new Date(2026, 9, 5, 10, 0, 0), false),
      ],
    });

    const typeToggle = screen.getByRole("group", { name: "Sleep type" });
    expect(screen.getByText("1.0h · Nap")).toBeTruthy();
    expect(screen.getByText("1.0h · Night sleep")).toBeTruthy();

    fireEvent.click(within(typeToggle).getByRole("button", { name: "Nap" }));
    expect(screen.getByText("1.0h · Nap")).toBeTruthy();
    expect(screen.queryByText("1.0h · Night sleep")).toBeNull();
    expect(within(typeToggle).getByRole("button", { name: "Nap" }).getAttribute("aria-pressed")).toBe("true");
  });

  it("switches the diaper card between total, wet and solid", () => {
    renderOverview();

    const diaperToggle = screen.getByRole("group", { name: "Diaper filter" });
    const totalButton = within(diaperToggle).getByRole("button", { name: "Total" });
    const solidButton = within(diaperToggle).getByRole("button", { name: "Solid" });
    expect(totalButton.getAttribute("aria-pressed")).toBe("true");

    fireEvent.click(solidButton);
    expect(solidButton.getAttribute("aria-pressed")).toBe("true");
    expect(totalButton.getAttribute("aria-pressed")).toBe("false");
  });
});

// The Temperature and Medications cards list the latest entries, whatever day
// they are from, each with a small "x" at the end of its row.
describe("OverviewTab temperature and medication lists", () => {
  // Local time, so that the day and the hour shown are the same wherever the
  // test runs.
  const at = (day, hour, minute) => new Date(2026, 11, day, hour, minute).toISOString();
  const fever = { id: 5, child: 1, temperature: 38.5, time: at(9, 20, 30) };
  const dose = { id: 9, child: 1, name: "Paracetamol", dosage: "2.5", dosage_unit: "ml", time: at(9, 20, 30) };
  const row = (text) => screen.getByText(text).closest(".entry-clickable");

  function renderLists(answer) {
    const ask = vi.fn(() => answer);
    vi.stubGlobal("confirm", ask);
    const onDeleteEntry = vi.fn();
    renderOverview({ temperatures: [fever], medications: [dose], onDeleteEntry });
    return { ask, onDeleteEntry };
  }

  it.each([
    ["a temperature", "38.5", "temp", 5],
    ["a medication", "Paracetamol", "medication", 9],
  ])("asks before deleting %s from its x, and keeps it on a no", (_, text) => {
    const { ask, onDeleteEntry } = renderLists(false);
    fireEvent.click(within(row(text)).getByTitle("Delete"));
    expect(ask).toHaveBeenCalledWith("Delete this entry?");
    expect(onDeleteEntry).not.toHaveBeenCalled();
  });

  it.each([
    ["a temperature", "38.5", "temp", 5],
    ["a medication", "Paracetamol", "medication", 9],
  ])("deletes %s on a yes", (_, text, type, id) => {
    const { ask, onDeleteEntry } = renderLists(true);
    fireEvent.click(within(row(text)).getByTitle("Delete"));
    expect(ask).toHaveBeenCalledTimes(1);
    expect(onDeleteEntry).toHaveBeenCalledWith(type, id);
    expect(onDeleteEntry).toHaveBeenCalledTimes(1);
  });

  it("does not open the entry when its x is used", () => {
    vi.stubGlobal("confirm", vi.fn(() => false));
    const onEditEntry = vi.fn();
    render(
      <I18nProvider>
        <PreferencesProvider>
          <OverviewTab
            feedings={[]} weeklyFeedings={[]} sleepEntries={[]} weeklySleep={[]} changes={[]} weeklyChanges={[]}
            tummyTimes={[]} weeklyTummyTimes={[]} pumpingSessions={[]} weeklyPumping={[]}
            temperatures={[fever]} medications={[dose]} onEditEntry={onEditEntry} onDeleteEntry={vi.fn()}
          />
        </PreferencesProvider>
      </I18nProvider>,
    );
    fireEvent.click(within(row("38.5")).getByTitle("Delete"));
    fireEvent.click(within(row("Paracetamol")).getByTitle("Delete"));
    expect(onEditEntry).not.toHaveBeenCalled();
  });

  it("shows the day of a medication with its time, written as for a temperature", () => {
    renderLists(false);
    // What the temperature row shows for 9 December, 20:30.
    const shown = row("38.5").textContent.match(/Dec 9,.*PM/)?.[0];
    expect(shown, "the temperature's day and time").toBeTruthy();
    expect(row("Paracetamol").textContent).toContain(shown);
  });

  it("tells medications given on different days apart", () => {
    renderOverview({
      medications: [
        { ...dose, id: 1, name: "Ibuprofen", time: at(12, 8, 15) },
        { ...dose, id: 2, name: "Paracetamol", time: at(9, 8, 15) },
      ],
    });
    expect(row("Ibuprofen").textContent).toContain("Dec 12");
    expect(row("Paracetamol").textContent).toContain("Dec 9");
  });
});
