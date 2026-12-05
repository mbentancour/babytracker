import {
  ComposedChart,
  Line,
  XAxis,
  YAxis,
  CartesianGrid,
  Tooltip,
  ResponsiveContainer,
  Legend,
} from "recharts";
import { buildWHOChartRows, mapMeasurementsToAge, ageInMonths, whoUnitScale } from "../utils/whoPercentiles";
import { useI18n } from "../utils/i18n";
import { useUnitSystem } from "../utils/units";

/**
 * Overlay a child's measurements on top of WHO percentile curves.
 *
 * Props:
 *   metric: "weight" | "height" | "headcirc" | "bmi"
 *   sex: "male" | "female"
 *   birthDate: ISO date string
 *   entries: child's measurements (ordered by date)
 *   valueField: field name holding the numeric value
 *   unit: unit label (e.g. "kg", "cm"); the WHO lines are converted to the
 *         device's unit system to match it
 *   color: line color for the child's curve
 */
export default function WHOGrowthChart({
  metric,
  sex,
  birthDate,
  entries,
  valueField,
  unit,
  color,
}) {
  const { t, locale } = useI18n();
  const childPoints = mapMeasurementsToAge(entries || [], valueField, birthDate);

  // Adaptive X-axis: show a window appropriate for the child's age and data range.
  // Min 6 months so early curves are readable, max 60 months (WHO data limit).
  const currentAge = birthDate ? ageInMonths(birthDate, new Date()) : 0;
  const lastDataAge = childPoints[childPoints.length - 1]?.ageMonths || 0;
  const dataMaxAge = Math.max(currentAge, lastDataAge);
  const maxAge = Math.min(60, Math.max(6, Math.ceil(dataMaxAge * 1.3)));

  // Use finer step for small ranges so curves render smoothly
  const step = maxAge <= 12 ? 0.5 : 1;

  // WHO's tables are in kg and cm. The child's measurements are in this
  // device's units, so on a device set to imperial the lines are converted to
  // pounds and inches to be on the same scale.
  const scale = whoUnitScale(metric, useUnitSystem());

  // One row per age: a regular grid, WHO's own row ages, and the exact age of
  // every measurement of the child (no snapping, last point always present).
  const data = buildWHOChartRows({ metric, sex, maxAge, step, childPoints, valueField, scale });
  if (data.length === 0) {
    return (
      <div style={{ color: "var(--text-dim)", fontSize: 13, textAlign: "center", padding: 40 }}>
        {t("growth.whoNoData")}
      </div>
    );
  }

  const tickFormat = (months) => {
    if (months < 24) return locale === "pt-PT" ? `${months} m` : `${months}m`;
    const years = months / 12;
    if (locale === "pt-PT") return t("age.years", { y: years.toLocaleString(locale, { maximumFractionDigits: 1 }) });
    return years % 1 === 0 ? `${years}y` : `${years.toFixed(1)}y`;
  };

  const CustomTooltip = ({ active, payload, label }) => {
    if (!active || !payload || !payload.length) return null;
    return (
      <div
        style={{
          background: "var(--card-bg)",
          border: "1px solid var(--border)",
          borderRadius: 8,
          padding: "8px 12px",
          fontSize: 12,
          color: "var(--text)",
        }}
      >
        <div style={{ fontWeight: 600, marginBottom: 4 }}>
          {/* A tenth of a month is plenty here, and it keeps the point drawn
              just after the step at 24 months from reading "24.001". */}
          {t("growth.ageLabel", { age: tickFormat(Math.round(label * 10) / 10) })}
        </div>
        {payload
          .filter((p) => p.value != null)
          .map((p) => (
            <div key={p.dataKey} style={{ color: p.color }}>
              {p.dataKey === "child"
                ? t("growth.childMeasurement")
                : `P${p.dataKey.replace("p", "")}`}
              : {p.value} {unit}
            </div>
          ))}
      </div>
    );
  };

  return (
    <div>
      <div style={{ height: 280 }}>
        <ResponsiveContainer width="100%" height="100%">
          <ComposedChart data={data}>
          <CartesianGrid strokeDasharray="3 3" stroke="var(--border)" vertical={false} />
          <XAxis
            dataKey="ageMonths"
            type="number"
            domain={[0, maxAge]}
            tickFormatter={tickFormat}
            tick={{ fontSize: 11, fill: "var(--text-dim)" }}
            axisLine={false}
            tickLine={false}
            // Tall enough for the ticks and, under them, the axis label, which
            // sits midway between the ticks and the legend. With the default
            // height the label was drawn on top of the legend.
            height={44}
            label={{ value: t("growth.ageAxisLabel"), position: "insideBottom", offset: 8, fontSize: 11, fill: "var(--text-dim)" }}
          />
          <YAxis
            tick={{ fontSize: 11, fill: "var(--text-dim)" }}
            axisLine={false}
            tickLine={false}
            label={{ value: unit, angle: -90, position: "insideLeft", fontSize: 11, fill: "var(--text-dim)" }}
          />
          <Tooltip content={<CustomTooltip />} />
          {/* In the order the lines are declared: 3rd to 97th, then the child.
              Sorted by name, as is the default, P15 came before P3. */}
          <Legend itemSorter={null} wrapperStyle={{ fontSize: 11 }} />

          {/* Percentile curves (dashed lines) */}
          <Line type="monotone" dataKey="p3"  name="P3"  stroke="#e74c3c" strokeWidth={1} strokeDasharray="4 4" dot={false} />
          <Line type="monotone" dataKey="p15" name="P15" stroke="#f39c12" strokeWidth={1} strokeDasharray="4 4" dot={false} />
          <Line type="monotone" dataKey="p50" name="P50" stroke="#00b894" strokeWidth={1.5} dot={false} />
          <Line type="monotone" dataKey="p85" name="P85" stroke="#f39c12" strokeWidth={1} strokeDasharray="4 4" dot={false} />
          <Line type="monotone" dataKey="p97" name="P97" stroke="#e74c3c" strokeWidth={1} strokeDasharray="4 4" dot={false} />

          {/* Child's measurements: line connecting dots, skipping null cells */}
          <Line
            type="monotone"
            dataKey="child"
            name={t("growth.childMeasurement")}
            stroke={color}
            strokeWidth={2.5}
            dot={{ fill: color, r: 4 }}
            activeDot={{ r: 6 }}
            connectNulls
            isAnimationActive={false}
          />
        </ComposedChart>
      </ResponsiveContainer>
      </div>
      <div style={{ fontSize: 11, color: "var(--text-dim)", marginTop: 8, lineHeight: 1.4 }}>
        {t("growth.whoDisclaimer")}
      </div>
    </div>
  );
}
