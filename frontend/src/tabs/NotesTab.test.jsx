import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { I18nProvider } from "../utils/i18n";
import { PreferencesProvider } from "../utils/preferences";

// The Journal: milestones, medications and notes, each row ending in a small
// "x" that deletes the entry.

const api = vi.hoisted(() => ({ getTags: vi.fn() }));
vi.mock("../api", () => ({ api }));

import NotesTab from "./NotesTab";

const MILESTONE = { id: 11, child: 1, title: "First smile", category: "social", date: "2026-12-01" };
const MEDICATION = { id: 22, child: 1, name: "Vitamin D", dosage: "5", dosage_unit: "drops", time: "2026-12-12T19:30:00Z" };
const NOTE = { id: 33, child: 1, note: "Slept through the night", time: "2026-12-13T07:00:00Z" };

beforeEach(() => api.getTags.mockResolvedValue({ results: [] }));

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  localStorage.clear();
});

function renderJournal(answer) {
  const ask = vi.fn(() => answer);
  vi.stubGlobal("confirm", ask);
  const onDeleteEntry = vi.fn();
  const onEditEntry = vi.fn();
  render(
    <I18nProvider>
      <PreferencesProvider>
        <NotesTab
          milestones={[MILESTONE]}
          medications={[MEDICATION]}
          notes={[NOTE]}
          onEditEntry={onEditEntry}
          onDeleteEntry={onDeleteEntry}
        />
      </PreferencesProvider>
    </I18nProvider>,
  );
  // One entry of each kind, so one "x" each, in the order of the cards.
  const [milestone, medication, note] = screen.getAllByTitle("Delete");
  return { ask, onDeleteEntry, onEditEntry, x: { milestone, medication, note } };
}

describe.each([
  ["milestone", MILESTONE.id],
  ["medication", MEDICATION.id],
  ["note", NOTE.id],
])("the x on a %s in the Journal", (type, id) => {
  it("asks first, and keeps the entry on a no", () => {
    const { ask, onDeleteEntry, onEditEntry, x } = renderJournal(false);
    fireEvent.click(x[type]);
    expect(ask).toHaveBeenCalledWith("Delete this entry?");
    expect(onDeleteEntry).not.toHaveBeenCalled();
    expect(onEditEntry).not.toHaveBeenCalled();
  });

  it("deletes the entry on a yes", () => {
    const { ask, onDeleteEntry, x } = renderJournal(true);
    fireEvent.click(x[type]);
    expect(ask).toHaveBeenCalledTimes(1);
    expect(onDeleteEntry).toHaveBeenCalledTimes(1);
    expect(onDeleteEntry).toHaveBeenCalledWith(type, id);
  });
});
