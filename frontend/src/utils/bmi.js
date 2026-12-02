import { unitsPerMetric } from "./units";

/**
 * How many days apart a weight and a length may have been measured and still
 * give a BMI.
 *
 * A baby grows too fast for an older length to do. With a length from four
 * weeks earlier, a two-month-old on the median for weight and length comes out
 * near the 92nd percentile for BMI. Three days put the BMI off by about 2% in
 * the first weeks, 1% at two months and less after that.
 */
export const BMI_MAX_DAYS_APART = 3;

/** BMI in kg/m² from a weight and a length in the device's units. */
export function bmiFrom(weight, length, system) {
  const kg = Number(weight) / unitsPerMetric("weight", system);
  const metres = Number(length) / unitsPerMetric("length", system) / 100;
  return kg / (metres * metres);
}

/** The calendar day of "2026-11-01" or "2026-11-01T08:30:00", as a day count. */
function dayNumber(date) {
  const [year, month, day] = String(date).slice(0, 10).split("-").map(Number);
  return Date.UTC(year, month - 1, day) / 86400000;
}

/**
 * One BMI for every weight that has a length measured within
 * BMI_MAX_DAYS_APART days of it, newest first:
 *   [{ date, bmi, weight, height }]
 * where `weight` and `height` are the two entries used and `date` is the
 * weight's day. A weight with no length close to it gets no BMI.
 */
export function pairedBMI(weights, heights, system) {
  const lengths = (heights || [])
    .filter((entry) => entry.date && Number(entry.height) > 0)
    .map((entry) => ({ entry, day: dayNumber(entry.date) }));
  const pairs = [];
  for (const weight of weights || []) {
    if (!weight.date || !(Number(weight.weight) > 0)) continue;
    const day = dayNumber(weight.date);
    let closest = null;
    for (const length of lengths) {
      const apart = Math.abs(length.day - day);
      if (apart <= BMI_MAX_DAYS_APART && (!closest || apart < closest.apart)) closest = { ...length, apart };
    }
    if (!closest) continue;
    pairs.push({
      date: String(weight.date).slice(0, 10),
      bmi: bmiFrom(weight.weight, closest.entry.height, system),
      weight,
      height: closest.entry,
    });
  }
  return pairs.sort((a, b) => (a.date < b.date ? 1 : a.date > b.date ? -1 : 0));
}
