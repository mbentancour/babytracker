import { describe, it, expect, vi, beforeEach, afterEach } from "vitest";
import { render, screen, cleanup, fireEvent } from "@testing-library/react";
import { I18nProvider } from "../../utils/i18n";

// The window that opens on a medication, in French. Its delete button was the
// one thing left in English there.

const api = vi.hoisted(() => ({ getEntityTags: vi.fn(), getTags: vi.fn() }));
vi.mock("../../api", () => ({ api }));

import MedicationForm from "./MedicationForm";

const DOSE = { id: 7, child: 1, name: "Vitamine D", dosage: "5", dosage_unit: "gouttes", time: "2026-12-12T19:30:00Z" };

beforeEach(() => {
  localStorage.setItem("babytracker_locale", "fr");
  api.getEntityTags.mockResolvedValue([]);
  api.getTags.mockResolvedValue({ results: [] });
});

afterEach(() => {
  cleanup();
  localStorage.clear();
  vi.unstubAllGlobals();
});

function open(answer) {
  const ask = vi.fn(() => answer);
  vi.stubGlobal("confirm", ask);
  const onDelete = vi.fn();
  render(
    <I18nProvider>
      <MedicationForm childId={1} entry={DOSE} onDone={() => {}} onClose={() => {}} onDelete={onDelete} />
    </I18nProvider>,
  );
  return { ask, onDelete };
}

describe("the medication window in French", () => {
  it("has its delete button in French", () => {
    open(false);
    expect(screen.getByRole("dialog").getAttribute("aria-label")).toBe("Modifier le médicament");
    expect(screen.getByRole("button", { name: "Supprimer l'entrée" })).toBeTruthy();
    expect(screen.queryByText("Delete Entry")).toBeNull();
  });

  it("asks in French, and deletes only on a yes", () => {
    const no = open(false);
    fireEvent.click(screen.getByRole("button", { name: "Supprimer l'entrée" }));
    expect(no.ask).toHaveBeenCalledWith("Supprimer cette entrée ?");
    expect(no.onDelete).not.toHaveBeenCalled();
    cleanup();

    const yes = open(true);
    fireEvent.click(screen.getByRole("button", { name: "Supprimer l'entrée" }));
    expect(yes.onDelete).toHaveBeenCalledTimes(1);
  });
});
