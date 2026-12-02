import * as who from "./whoGrowthData";
import { unitsPerMetric } from "./units";

// The percentile lines drawn, as standard z-scores.
export const WHO_PERCENTILES = [
  { label: "3rd",  z: -1.8808, color: "#e74c3c" },
  { label: "15th", z: -1.0364, color: "#f39c12" },
  { label: "50th", z:  0,       color: "#00b894" },
  { label: "85th", z:  1.0364, color: "#f39c12" },
  { label: "97th", z:  1.8808, color: "#e74c3c" },
];

// WHO counts a month as 30.4375 days.
const DAYS_PER_MONTH = 30.4375;

// How long after a step in the lines the next point is drawn, in months.
const AFTER_STEP = 0.001;

/**
 * Convert a value at a given z-score using LMS method.
 * If L == 0, use exponential form.
 */
function lmsValue(L, M, S, z) {
  if (Math.abs(L) < 1e-6) {
    return M * Math.exp(S * z);
  }
  return M * Math.pow(1 + L * S * z, 1 / L);
}

/**
 * Interpolate LMS parameters at a given age in months from a sorted LMS table.
 * Returns [L, M, S] or null if outside the table range.
 *
 * A table may have two rows for one age, where its lines step. At that age
 * the first of the two answers, and after it the second.
 */
function interpolateLMS(table, ageMonths) {
  if (!table.length) return null;
  if (ageMonths < table[0][0] || ageMonths > table[table.length - 1][0]) {
    return null;
  }
  // Find bracket
  for (let i = 0; i < table.length - 1; i++) {
    const [a0, L0, M0, S0] = table[i];
    const [a1, L1, M1, S1] = table[i + 1];
    if (ageMonths >= a0 && ageMonths <= a1) {
      if (a1 === a0) return [L0, M0, S0];
      const f = (ageMonths - a0) / (a1 - a0);
      return [
        L0 + (L1 - L0) * f,
        M0 + (M1 - M0) * f,
        S0 + (S1 - S0) * f,
      ];
    }
  }
  return null;
}

/**
 * One table by age in months from WHO's two: its weekly rows for the first 13
 * weeks, which follow a newborn's first days far better than a straight line
 * from birth to one month, and its monthly rows. Rows for the same age keep
 * their order, which matters at 24 months (see whoGrowthData.js).
 */
function byAge(monthly, weekly) {
  const weeks = weekly.slice(1).map(([week, L, M, S]) => [(week * 7) / DAYS_PER_MONTH, L, M, S]);
  return [...monthly, ...weeks].sort((a, b) => a[0] - b[0]);
}

export const METRIC_TABLES = {
  weight: {
    boys: byAge(who.WEIGHT_FOR_AGE_BOYS, who.WEIGHT_FOR_AGE_BOYS_WEEKS),
    girls: byAge(who.WEIGHT_FOR_AGE_GIRLS, who.WEIGHT_FOR_AGE_GIRLS_WEEKS),
  },
  height: {
    boys: byAge(who.HEIGHT_FOR_AGE_BOYS, who.HEIGHT_FOR_AGE_BOYS_WEEKS),
    girls: byAge(who.HEIGHT_FOR_AGE_GIRLS, who.HEIGHT_FOR_AGE_GIRLS_WEEKS),
  },
  headcirc: {
    boys: byAge(who.HEADCIRC_FOR_AGE_BOYS, who.HEADCIRC_FOR_AGE_BOYS_WEEKS),
    girls: byAge(who.HEADCIRC_FOR_AGE_GIRLS, who.HEADCIRC_FOR_AGE_GIRLS_WEEKS),
  },
  bmi: {
    boys: byAge(who.BMI_FOR_AGE_BOYS, who.BMI_FOR_AGE_BOYS_WEEKS),
    girls: byAge(who.BMI_FOR_AGE_GIRLS, who.BMI_FOR_AGE_GIRLS_WEEKS),
  },
};

// What each measure's table is in: kg, cm, or a ratio that has no unit to convert.
const METRIC_KIND = { weight: "weight", height: "length", headcirc: "length", bmi: null };

function tableFor(metric, sex) {
  const tables = METRIC_TABLES[metric];
  if (!tables || !sex) return null;
  return sex === "male" ? tables.boys : tables.girls;
}

/**
 * What to multiply WHO's figures by to put them in the device's units: the
 * tables are in kg and cm, and a device set to imperial shows pounds and
 * inches. 1 for BMI and on a metric device.
 */
export function whoUnitScale(metric, system) {
  return unitsPerMetric(METRIC_KIND[metric], system);
}

/**
 * The ages, in months, at which a measure's lines step: where WHO has two
 * rows for one age. Length/height and BMI step at 24 months, when a child is
 * first measured standing instead of lying down.
 */
export function whoSteps(metric, sex) {
  const table = tableFor(metric, sex);
  if (!table) return [];
  return table.filter((row, i) => i > 0 && table[i - 1][0] === row[0]).map((row) => row[0]);
}

/**
 * A measure at an age and a z-score, or null outside the table: 0 is the
 * median, and -2 and 2 are the lines WHO prints as -2 SD and +2 SD. `scale`
 * converts from WHO's kg and cm (see whoUnitScale). At an age where the lines
 * step this is the value before the step; any later age gives the value
 * after it.
 */
export function whoValueAt(metric, sex, ageMonths, z, scale = 1) {
  const table = tableFor(metric, sex);
  const lms = table && interpolateLMS(table, ageMonths);
  if (!lms) return null;
  const [L, M, S] = lms;
  return lmsValue(L, M, S, z) * scale;
}

/**
 * The percentile lines at one age: { ageMonths, p3, p15, p50, p85, p97 }, or
 * null outside the table.
 */
export function whoPercentilesAt(metric, sex, ageMonths, scale = 1) {
  if (whoValueAt(metric, sex, ageMonths, 0) === null) return null;
  const point = { ageMonths };
  for (const p of WHO_PERCENTILES) {
    point[`p${p.label.replace(/\D/g, "")}`] = parseFloat(
      whoValueAt(metric, sex, ageMonths, p.z, scale).toFixed(3)
    );
  }
  return point;
}

/**
 * Build percentile curves for a given metric, sex, and age range.
 * Returns an array of data points suitable for Recharts:
 *   [{ ageMonths, p3, p15, p50, p85, p97 }, ...]
 */
export function buildWHOCurves(metric, sex, minAgeMonths, maxAgeMonths, step = 1, scale = 1) {
  const table = tableFor(metric, sex);
  if (!table) return [];

  const points = [];
  const hi = Math.min(maxAgeMonths, table[table.length - 1][0]);
  const lo = Math.max(minAgeMonths, table[0][0]);
  for (let m = lo; m <= hi; m += step) {
    const point = whoPercentilesAt(metric, sex, m, scale);
    if (point) points.push(point);
  }
  return points;
}

/**
 * The rows of a growth chart, from birth to `maxAge` months, each with the
 * percentile lines at its age and `child`, the child's own value or null.
 *
 * There is a row every `step` months, one at every age WHO has a row for (so
 * the first weeks are drawn as WHO gives them), one just after each step in
 * the lines, and one at the exact age of each of the child's measurements.
 */
export function buildWHOChartRows({ metric, sex, maxAge, step = 1, childPoints = [], valueField, scale = 1 }) {
  const table = tableFor(metric, sex);
  if (!table) return [];
  const last = Math.min(maxAge, table[table.length - 1][0]);
  const round = (age) => Math.round(age * 1000) / 1000;

  const ages = new Set();
  for (let m = 0; m <= last; m += step) ages.add(round(m));
  for (const [age] of table) {
    if (age <= last) ages.add(round(age));
  }
  for (const age of whoSteps(metric, sex)) {
    if (age < last) ages.add(round(age + AFTER_STEP));
  }
  for (const point of childPoints) {
    if (point.ageMonths >= 0 && point.ageMonths <= last) ages.add(round(point.ageMonths));
  }

  return [...ages].sort((a, b) => a - b).map((age) => {
    const child = childPoints.find((point) => Math.abs(point.ageMonths - age) < 0.001);
    return {
      ...whoPercentilesAt(metric, sex, age, scale),
      ageMonths: age,
      child: child ? child[valueField] : null,
    };
  });
}

/**
 * Compute age in months (float, ~30.4375 days per month) from birth date
 * to a given measurement date (both are ISO 8601 strings or Date objects).
 */
export function ageInMonths(birthDate, measurementDate) {
  const b = birthDate instanceof Date ? birthDate : new Date(birthDate);
  const m = measurementDate instanceof Date ? measurementDate : new Date(measurementDate);
  const diffMs = m - b;
  const diffDays = diffMs / (1000 * 60 * 60 * 24);
  return diffDays / DAYS_PER_MONTH;
}

/**
 * Given a list of child measurements ({date, value}) and a birth date,
 * return an array of points with ageMonths added:
 *   [{ ageMonths, value, date, ... }, ...]
 */
export function mapMeasurementsToAge(entries, valueField, birthDate) {
  if (!birthDate) return [];
  return entries
    .filter((e) => e.date && e[valueField] != null)
    .map((e) => ({
      ageMonths: ageInMonths(birthDate, e.date),
      [valueField]: e[valueField],
      date: e.date,
      entry: e,
    }))
    .filter((e) => e.ageMonths >= 0 && e.ageMonths <= 60);
}
