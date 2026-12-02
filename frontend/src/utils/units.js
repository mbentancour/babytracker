import { createContext, useContext } from "react";

const labels = {
  metric: { volume: "mL", weight: "kg", length: "cm", temp: "°C" },
  imperial: { volume: "oz", weight: "lb", length: "in", temp: "°F" },
};

export const UnitContext = createContext("metric");

export function useUnits() {
  const system = useContext(UnitContext);
  return labels[system] || labels.metric;
}

/** "imperial" or "metric": the unit system this device labels its figures with. */
export function useUnitSystem() {
  return useContext(UnitContext) === "imperial" ? "imperial" : "metric";
}

// Stored weights and lengths carry no unit. Each device labels them with its
// own unit system, so what was typed in pounds is stored as pounds. Anything
// worked out from them, such as a BMI or a comparison with WHO's tables (which
// are in kg and cm), has to convert first.
export const KG_PER_LB = 0.45359237;
export const CM_PER_IN = 2.54;

/**
 * How many of the device's units make one metric unit: pounds in a kilogram
 * for "weight", inches in a centimetre for "length". 1 on a metric device.
 */
export function unitsPerMetric(kind, system) {
  if (system !== "imperial") return 1;
  if (kind === "weight") return 1 / KG_PER_LB;
  if (kind === "length") return 1 / CM_PER_IN;
  return 1;
}
