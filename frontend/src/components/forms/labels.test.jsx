import { describe, it, expect, vi, beforeEach, afterEach } from "vitest";
import { render, screen, cleanup } from "@testing-library/react";
import { I18nProvider } from "../../utils/i18n";

// The field that holds the measurement, in each of the five forms that log
// one. Its label was written in English only, whatever the language.

const api = vi.hoisted(() => ({ getEntityTags: vi.fn(), getTags: vi.fn() }));
vi.mock("../../api", () => ({ api }));

import WeightForm from "./WeightForm";
import HeightForm from "./HeightForm";
import HeadCircumferenceForm from "./HeadCircumferenceForm";
import TemperatureForm from "./TemperatureForm";
import BMIForm from "./BMIForm";

beforeEach(() => {
  api.getEntityTags.mockResolvedValue([]);
  api.getTags.mockResolvedValue({ results: [] });
});

afterEach(() => {
  cleanup();
  localStorage.clear();
});

const labels = () => [...document.querySelectorAll(".form-field-label")].map((label) => label.textContent);

function open(Form, locale) {
  localStorage.setItem("babytracker_locale", locale);
  render(
    <I18nProvider>
      <Form childId={1} onDone={() => {}} onClose={() => {}} />
    </I18nProvider>,
  );
  return labels();
}

describe.each([
  ["weight", WeightForm, "Poids (kg)", "Weight (kg)"],
  ["height", HeightForm, "Taille (cm)", "Height (cm)"],
  ["head circumference", HeadCircumferenceForm, "Périmètre crânien (cm)", "Head Circumference (cm)"],
  ["temperature", TemperatureForm, "Température (°C)", "Temperature (°C)"],
  ["BMI", BMIForm, "IMC", "BMI"],
])("the %s form's own field", (_, Form, french, english) => {
  it("is labelled in French for a French user", () => {
    const shown = open(Form, "fr");
    expect(shown).toContain(french);
    expect(shown).not.toContain(english);
  });

  it("is labelled in English for an English user", () => {
    expect(open(Form, "en")).toContain(english);
  });
});

describe("the temperature form in French", () => {
  it("has no label left in English", () => {
    open(TemperatureForm, "fr");
    expect(screen.getByRole("dialog").getAttribute("aria-label")).toBe("Enregistrer une température");
    expect(labels()).toEqual(["Température (°C)", "Heure", "Notes", "Étiquettes"]);
  });
});
