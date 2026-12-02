import { getDisplayLocale } from "../utils/formatters";
import { useEffect, useRef, useState } from "react";
import {
  LineChart,
  Line,
  AreaChart,
  Area,
  BarChart,
  Bar,
  XAxis,
  YAxis,
  Tooltip,
  ResponsiveContainer,
  CartesianGrid,
} from "recharts";
import SectionCard from "../components/SectionCard";
import StatCard from "../components/StatCard";
import CustomTooltip from "../components/CustomTooltip";
import ChartDetailBar from "../components/ChartDetailBar";
import DayActivitiesModal from "../components/DayActivitiesModal";
import WHOGrowthChart from "../components/WHOGrowthChart";
import AddButton from "../components/AddButton";
import SleepTypeToggle from "../components/SleepTypeToggle";
import ChartKey from "../components/ChartKey";
import { ArrangeGrid, ArrangeSlot } from "../components/ArrangeGrid";
import { Icons } from "../components/Icons";
import { colors } from "../utils/colors";
import { useUnits, useUnitSystem } from "../utils/units";
import { pairedBMI, BMI_MAX_DAYS_APART } from "../utils/bmi";
import { toGrowthSeries, formatGrowthTick, dailyAmountTotals, dailyFeedingAmountsByType, dailyCounts, dailyFeedingCountsByType, dailySleepTotals, getEntriesForDate, avgFeedingGap, avgBreastDuration, formatHoursMinutes, FEEDING_COUNT_KEYS } from "../utils/formatters";
import { usePreferences, FEEDING_TYPES } from "../utils/preferences";
import { useI18n } from "../utils/i18n";
import { getPointSelection } from "../utils/chartSelection";
import { splitDaily } from "../utils/dailySplit";
import ActiveChartPoint from "../components/ActiveChartPoint";

// Labels come from the canonical FEEDING_TYPES i18n keys; a type without an
// explicit color falls back to the "other" gray.
const feedingCountLabelKeys = {
  ...Object.fromEntries(FEEDING_TYPES.map((ft) => [ft.value, ft.labelKey])),
  other: "feeding.other",
};
// One colour per feeding type. They are picked to sit well together around
// the app's feeding yellow — a cool teal for formula, a deeper shade of the
// yellow for fortified breast milk, a blue for solids — and so that any two of
// them can be told apart, also with a colour-vision deficiency (breast milk
// and formula used to be two near-identical ambers).
const feedingCountFills = {
  "breast milk": colors.feeding,
  formula: "#14B8A6",
  "fortified breast milk": "#B45309",
  "solid food": "#3987E5",
  other: "#B0BEC5",
};
const feedingFill = (type) => feedingCountFills[type] || feedingCountFills.other;
// Night sleep and naps are the same thing at different depths of colour.
const sleepFills = { night: "#7C3AED", nap: "#C4B5FD" };

export default function GrowthTab({ weights, heights, headCircumferences = [], bmiEntries = [], monthlyFeedings, monthlySleep, monthlyPumping = [], child, onEditEntry, onDeleteEntry, canWrite = () => true }) {
  const units = useUnits();
  const unitSystem = useUnitSystem();
  const { t } = useI18n();
  const { prefs, isFeatureEnabled } = usePreferences();
  const [dayModal, setDayModal] = useState(null);
  const [selectedBar, setSelectedBar] = useState(null);
  const activePoints = useRef({});
  const clickTimer = useRef(null);
  useEffect(() => () => clearTimeout(clickTimer.current), []);
  const [whoView, setWhoView] = useState({ weight: false, height: false, headcirc: false, bmi: false });
  const [sleepType, setSleepType] = useState("total");
  const birthDate = child?.birth_date;
  const sex = child?.sex;
  const canShowWHO = !!(birthDate && sex);
  const weightSeries = toGrowthSeries(weights, "weight");
  const heightSeries = toGrowthSeries(heights, "height");
  const headCircSeries = toGrowthSeries(headCircumferences, "head_circumference");
  const feedingSeries = dailyFeedingAmountsByType(monthlyFeedings);
  const feedingCountSeries = dailyFeedingCountsByType(monthlyFeedings);
  const totalSleepSeries = dailySleepTotals(monthlySleep);
  const napSleepSeries = dailySleepTotals(monthlySleep.filter((entry) => entry.nap));
  const nightSleepSeries = dailySleepTotals(monthlySleep.filter((entry) => !entry.nap));
  const filteredSleep = sleepType === "total"
    ? monthlySleep
    : monthlySleep.filter((entry) => sleepType === "nap" ? entry.nap : !entry.nap);
  const sleepSeries = dailySleepTotals(filteredSleep);
  const sleepCountSeries = dailyCounts(filteredSleep);
  const pumpingSeries = dailyAmountTotals(monthlyPumping);
  const pumpingCountSeries = dailyCounts(monthlyPumping);

  // The parts each daily chart is split into: the feeding types that have
  // anything to show, and sleep as night sleep and naps (the switch on a
  // sleep chart narrows it to one of the two).
  const feedingTypesMeasured = FEEDING_COUNT_KEYS.filter((type) => feedingSeries.some((day) => day[type] > 0));
  const feedingTypesCounted = FEEDING_COUNT_KEYS.filter((type) => feedingCountSeries.some((day) => day[type] > 0));
  const feedingKey = (types) => types.map((type) => ({ label: t(feedingCountLabelKeys[type]), color: feedingFill(type) }));
  const sleepKinds = sleepType === "total" ? ["night", "nap"] : [sleepType];
  const sleepOf = { night: monthlySleep.filter((entry) => !entry.nap), nap: monthlySleep.filter((entry) => entry.nap) };
  const sleepSplit = (series) => Object.fromEntries(sleepKinds.map((kind) => [kind, series(sleepOf[kind])]));
  const sleepHourDays = splitDaily(sleepSeries, sleepSplit(dailySleepTotals), "hours");
  const sleepCountDays = splitDaily(sleepCountSeries, sleepSplit(dailyCounts), "count");
  const sleepKindName = (kind) => t(kind === "nap" ? "sleep.nap" : "sleep.night");
  const sleepKey = sleepKinds.map((kind) => ({ label: sleepKindName(kind), color: sleepFills[kind] }));

  const latestWeight = weights[0];
  const latestHeight = heights[0];
  const latestHeadCirc = headCircumferences[0];

  // BMI: prefer manual entry, fall back to calculated if auto-calculate is enabled.
  // A BMI is only calculated from a weight and a length measured within a few
  // days of each other (see utils/bmi.js), newest first.
  const latestManualBMI = bmiEntries[0];
  const calculatedBMIs = prefs.autoCalculateBMI ? pairedBMI(weights, heights, unitSystem) : [];
  const latestCalculatedBMI = calculatedBMIs[0];

  const bmi = latestManualBMI
    ? { value: latestManualBMI.bmi.toFixed(1), source: "manual", date: latestManualBMI.date }
    : latestCalculatedBMI
      ? { value: latestCalculatedBMI.bmi.toFixed(1), source: "calculated", date: latestCalculatedBMI.date, pair: latestCalculatedBMI }
      : null;
  // There are weights and lengths, but no two close enough together.
  const bmiNeedsPair = !bmi && prefs.autoCalculateBMI && weights.length > 0 && heights.length > 0;

  // Build BMI series for chart: manual entries, plus a calculated one for each
  // day that has none. `dateStr` is the day, which the WHO chart places by age.
  const bmiSeries = (() => {
    const manual = toGrowthSeries(bmiEntries, "bmi").map((point) => ({
      ...point,
      dateStr: String(point.entry.date).slice(0, 10),
    }));
    const manualDates = new Set(manual.map((m) => m.dateStr));
    const calculated = calculatedBMIs
      .filter((pair) => !manualDates.has(pair.date))
      .map((pair) => ({
        timestamp: new Date(pair.date).getTime(),
        bmi: parseFloat(pair.bmi.toFixed(1)),
        dateStr: pair.date,
        entry: null,
      }));
    return [...manual, ...calculated].sort((a, b) => a.timestamp - b.timestamp);
  })();

  // Compute averages for stat cards
  const feedingDays = feedingSeries.filter((d) => d.amount > 0);
  const avgFeeding = feedingDays.length
    ? Math.round(feedingDays.reduce((s, d) => s + d.amount, 0) / feedingDays.length)
    : 0;
  const sleepDays = totalSleepSeries.filter((d) => d.hours > 0);
  const averageForSleepDays = (series) => {
    const byDate = new Map(series.map((d) => [d.date, d.hours]));
    return sleepDays.length
      ? sleepDays.reduce((sum, day) => sum + (byDate.get(day.date) || 0), 0) / sleepDays.length
      : 0;
  };
  const avgSleep = averageForSleepDays(totalSleepSeries);
  const avgNapSleep = averageForSleepDays(napSleepSeries);
  const avgNightSleep = averageForSleepDays(nightSleepSeries);
  // Both derived from the raw 30-day entries rather than the daily buckets:
  // spacing and session length are properties of individual feeds, and the
  // per-day totals have already thrown that away.
  const feedingGap = avgFeedingGap(monthlyFeedings);
  const breastDuration = avgBreastDuration(monthlyFeedings);

  // Recharts v3 has no `activePayload` in the click event, and on a tap the
  // chart's active tooltip index is still the previous one when onClick runs
  // (the tooltip updates afterwards, on the emulated mouse move). So the click
  // only schedules a read of the point the tooltip shows once it has settled;
  // <ActiveChartPoint> mirrors that point into `activePoints`.
  const handleChartClick = (type, seriesData, dataKey) => {
    clearTimeout(clickTimer.current);
    clickTimer.current = setTimeout(() => {
      const selection = getPointSelection(activePoints.current[type], seriesData, dataKey);
      if (selection) setSelectedBar({ type, ...selection });
    }, 80);
  };

  const openDayModal = (dateLabel, type) => {
    let dayData = [];
    if (type === "feeding") {
      dayData = getEntriesForDate(monthlyFeedings, dateLabel, "start");
    } else if (type === "sleep") {
      dayData = getEntriesForDate(filteredSleep, dateLabel, "start");
    } else if (type === "pumping") {
      dayData = getEntriesForDate(monthlyPumping, dateLabel, "start");
    }
    setSelectedBar(null);
    setDayModal({ day: dateLabel, type, data: dayData });
  };

  const handleSleepTypeChange = (type) => {
    setSleepType(type);
    setSelectedBar(null);
    setDayModal(null);
  };

  return (
    <>
      {/* Latest Measurements */}
      <div
        style={{
          display: "grid",
          gridTemplateColumns: "repeat(auto-fit, minmax(140px, 1fr))",
          gap: 14,
          marginBottom: 20,
        }}
      >
        {isFeatureEnabled("weight") && <div className="fade-in fade-in-1">
          <div
            onClick={() => latestWeight && canWrite("weight") && onEditEntry?.("weight", latestWeight)}
            className="stat-card"
            style={{
              background: "var(--card-bg)",
              borderRadius: 16,
              padding: "20px 22px",
              border: "1px solid var(--border)",
              position: "relative",
              cursor: latestWeight && canWrite("weight") ? "pointer" : "default",
            }}
          >
            {canWrite("weight") && (
              <div style={{ position: "absolute", top: 10, right: 10 }} onClick={(e) => e.stopPropagation()}>
                <AddButton onClick={() => onEditEntry?.("weight")} color={colors.growth} label={t("growth.weight")} />
              </div>
            )}
            <div style={{ display: "flex", alignItems: "center", gap: 8, marginBottom: 10 }}>
              <div
                className="stat-card-icon"
                style={{
                  "--tone": colors.growth,
                  width: 30,
                  height: 30,
                  borderRadius: 8,
                  background: `${colors.growth}18`,
                  color: colors.growth,
                  display: "flex",
                  alignItems: "center",
                  justifyContent: "center",
                }}
              >
                <Icons.Weight />
              </div>
              <span className="stat-card-label" style={{ fontSize: 12, color: "var(--text-dim)", fontWeight: 500, textTransform: "uppercase", letterSpacing: "0.03em" }}>
                {t("growth.weight")}
              </span>
            </div>
            <div style={{ fontSize: 28, fontWeight: 700, color: "var(--text)", letterSpacing: "-0.02em" }}>
              {latestWeight ? `${latestWeight.weight} ${units.weight}` : "—"}
            </div>
            {latestWeight && (
              <div style={{ fontSize: 12, color: "var(--text-muted)", marginTop: 4 }}>
                {new Date(latestWeight.date).toLocaleDateString(getDisplayLocale())}
              </div>
            )}
          </div>
        </div>}

        {isFeatureEnabled("height") && <div className="fade-in fade-in-2">
          <div
            onClick={() => latestHeight && canWrite("height") && onEditEntry?.("height", latestHeight)}
            className="stat-card"
            style={{
              background: "var(--card-bg)",
              borderRadius: 16,
              padding: "20px 22px",
              border: "1px solid var(--border)",
              position: "relative",
              cursor: latestHeight && canWrite("height") ? "pointer" : "default",
            }}
          >
            {canWrite("height") && (
              <div style={{ position: "absolute", top: 10, right: 10 }} onClick={(e) => e.stopPropagation()}>
                <AddButton onClick={() => onEditEntry?.("height")} color={colors.height} label={t("growth.height")} />
              </div>
            )}
            <div style={{ display: "flex", alignItems: "center", gap: 8, marginBottom: 10 }}>
              <div
                className="stat-card-icon"
                style={{
                  "--tone": colors.height,
                  width: 30,
                  height: 30,
                  borderRadius: 8,
                  background: `${colors.height}18`,
                  color: colors.height,
                  display: "flex",
                  alignItems: "center",
                  justifyContent: "center",
                }}
              >
                <Icons.Ruler />
              </div>
              <span className="stat-card-label" style={{ fontSize: 12, color: "var(--text-dim)", fontWeight: 500, textTransform: "uppercase", letterSpacing: "0.03em" }}>
                {t("growth.height")}
              </span>
            </div>
            <div style={{ fontSize: 28, fontWeight: 700, color: "var(--text)", letterSpacing: "-0.02em" }}>
              {latestHeight ? `${latestHeight.height} ${units.length}` : "—"}
            </div>
            {latestHeight && (
              <div style={{ fontSize: 12, color: "var(--text-muted)", marginTop: 4 }}>
                {new Date(latestHeight.date).toLocaleDateString(getDisplayLocale())}
              </div>
            )}
          </div>
        </div>}

        {isFeatureEnabled("headcirc") && <div className="fade-in fade-in-3">
          <div
            onClick={() => latestHeadCirc && canWrite("headcirc") && onEditEntry?.("headcirc", latestHeadCirc)}
            className="stat-card"
            style={{
              background: "var(--card-bg)",
              borderRadius: 16,
              padding: "20px 22px",
              border: "1px solid var(--border)",
              position: "relative",
              cursor: latestHeadCirc && canWrite("headcirc") ? "pointer" : "default",
            }}
          >
            {canWrite("headcirc") && (
              <div style={{ position: "absolute", top: 10, right: 10 }} onClick={(e) => e.stopPropagation()}>
                <AddButton onClick={() => onEditEntry?.("headcirc")} color={colors.growth} label={t("growth.headCirc")} />
              </div>
            )}
            <div style={{ display: "flex", alignItems: "center", gap: 8, marginBottom: 10 }}>
              <div className="stat-card-icon" style={{ "--tone": colors.growth, width: 30, height: 30, borderRadius: 8, background: `${colors.growth}18`, color: colors.growth, display: "flex", alignItems: "center", justifyContent: "center" }}>
                <Icons.Baby />
              </div>
              <span className="stat-card-label" style={{ fontSize: 12, color: "var(--text-dim)", fontWeight: 500, textTransform: "uppercase", letterSpacing: "0.03em" }}>{t("growth.headCirc")}</span>
            </div>
            <div style={{ fontSize: 28, fontWeight: 700, color: "var(--text)", letterSpacing: "-0.02em" }}>
              {latestHeadCirc ? `${latestHeadCirc.head_circumference} ${units.length}` : "—"}
            </div>
            {latestHeadCirc && (
              <div style={{ fontSize: 12, color: "var(--text-muted)", marginTop: 4 }}>
                {new Date(latestHeadCirc.date).toLocaleDateString(getDisplayLocale())}
              </div>
            )}
          </div>
        </div>}

        {isFeatureEnabled("bmi") && <div className="fade-in fade-in-4">
          <div
            onClick={() => latestManualBMI && canWrite("bmi") && onEditEntry?.("bmi", latestManualBMI)}
            className="stat-card"
            style={{
              background: "var(--card-bg)",
              borderRadius: 16,
              padding: "20px 22px",
              border: "1px solid var(--border)",
              position: "relative",
              // Only manual BMI entries are editable — the other source is a
              // weight/height-derived calculation with no row to edit.
              cursor: latestManualBMI && canWrite("bmi") ? "pointer" : "default",
            }}
          >
            {canWrite("bmi") && (
              <div style={{ position: "absolute", top: 10, right: 10 }} onClick={(e) => e.stopPropagation()}>
                <AddButton onClick={() => onEditEntry?.("bmi")} color={colors.feeding} label={t("growth.bmi")} />
              </div>
            )}
            <div style={{ display: "flex", alignItems: "center", gap: 8, marginBottom: 10 }}>
              <div className="stat-card-icon" style={{ "--tone": colors.feeding, width: 30, height: 30, borderRadius: 8, background: `${colors.feeding}18`, color: colors.feeding, display: "flex", alignItems: "center", justifyContent: "center" }}>
                <Icons.TrendUp />
              </div>
              <span className="stat-card-label" style={{ fontSize: 12, color: "var(--text-dim)", fontWeight: 500, textTransform: "uppercase", letterSpacing: "0.03em" }}>{t("growth.bmi")}</span>
            </div>
            <div style={{ fontSize: 28, fontWeight: 700, color: "var(--text)", letterSpacing: "-0.02em" }}>
              {bmi ? bmi.value : "—"}
            </div>
            <div style={{ fontSize: 12, color: "var(--text-muted)", marginTop: 4 }}>
              {bmi
                ? bmi.source === "manual"
                  ? `${t("growth.doctorValue")} · ${new Date(bmi.date).toLocaleDateString(getDisplayLocale())}`
                  : `${t("growth.calculatedFrom", { weight: `${bmi.pair.weight.weight} ${units.weight}`, height: `${bmi.pair.height.height} ${units.length}` })} · ${new Date(bmi.date).toLocaleDateString(getDisplayLocale())}`
                : bmiNeedsPair
                  ? t("growth.bmiNeedsPair", { days: BMI_MAX_DAYS_APART })
                  : t("general.noData")}
            </div>
          </div>
        </div>}
      </div>

      {/* Activity averages over the trailing 30 days */}
      {(isFeatureEnabled("feeding") || isFeatureEnabled("sleep")) && (
        <div
          style={{
            display: "grid",
            gridTemplateColumns: "repeat(auto-fit, minmax(200px, 1fr))",
            gap: 14,
            marginBottom: 20,
          }}
        >
          {isFeatureEnabled("feeding") && (
            <div className="fade-in fade-in-5">
              <StatCard
                icon={<Icons.Bottle />}
                label={t("growth.avgFeeding")}
                value={avgFeeding ? `${avgFeeding} ${units.volume}` : "—"}
                color={colors.feeding}
                sub={
                  <>
                    <div>{t("growth.perDay30d")}</div>
                    {feedingGap !== null && (
                      <div>{t("growth.avgGap", { value: formatHoursMinutes(feedingGap) })}</div>
                    )}
                    {breastDuration !== null && (
                      <div>{t("growth.avgBreastDuration", { value: formatHoursMinutes(breastDuration) })}</div>
                    )}
                  </>
                }
              />
            </div>
          )}

          {isFeatureEnabled("sleep") && (
            <div className="fade-in fade-in-5">
              <StatCard
                icon={<Icons.Moon />}
                label={t("growth.avgSleep")}
                value={avgSleep ? `${avgSleep.toFixed(1)}h` : "—"}
                color={colors.sleep}
                sub={
                  <>
                    <div>{t("growth.perDay30d")}</div>
                    <div>{t("sleep.nap")}: {formatHoursMinutes(avgNapSleep)}</div>
                    <div>{t("sleep.night")}: {formatHoursMinutes(avgNightSleep)}</div>
                  </>
                }
              />
            </div>
          )}
        </div>
      )}

      {/* Charts */}
      <ArrangeGrid
        layoutKey="growth"
        hint={t("growth.arrangeHint")}
        style={{
          display: "grid",
          gridTemplateColumns: "repeat(auto-fit, minmax(320px, 1fr))",
          gap: 16,
        }}
      >
        {/* Daily Feeding Totals */}
        {isFeatureEnabled("feeding") && <ArrangeSlot id="feedingAmount" title={t("growth.dailyFeeding30d")} className="fade-in fade-in-5">
          <SectionCard title={t("growth.dailyFeeding30d")} icon={<Icons.Bottle />} color={colors.feeding}>
            {feedingSeries.some((d) => d.amount > 0) ? (
              <>
                <div style={{ height: 200 }}>
                  <ResponsiveContainer width="100%" height="100%">
                    <AreaChart data={feedingSeries} onClick={() => handleChartClick("feeding", feedingSeries, "amount")}>
                      <ActiveChartPoint store={activePoints} type="feeding" />
                      <CartesianGrid strokeDasharray="3 3" stroke="#252836" vertical={false} />
                      <XAxis dataKey="date" tick={{ fontSize: 11, fill: "#5A6178" }} axisLine={false} tickLine={false} interval="preserveStartEnd" />
                      <YAxis tick={{ fontSize: 11, fill: "#5A6178" }} axisLine={false} tickLine={false} />
                      <Tooltip content={<CustomTooltip unit={units.volume} totalLabel={t("growth.sleepTotal")} />} />
                      {feedingTypesMeasured.map((type) => (
                        <Area
                          key={type}
                          type="monotone"
                          dataKey={type}
                          stackId="amount"
                          name={t(feedingCountLabelKeys[type])}
                          stroke={feedingFill(type)}
                          strokeWidth={2}
                          fill={feedingFill(type)}
                          fillOpacity={feedingTypesMeasured.length > 1 ? 0.5 : 0.19}
                          dot={false}
                          activeDot={{ r: 4, fill: feedingFill(type), cursor: "pointer" }}
                          cursor="pointer"
                        />
                      ))}
                    </AreaChart>
                  </ResponsiveContainer>
                </div>
                <ChartKey items={feedingKey(feedingTypesMeasured)} />
                {selectedBar?.type === "feeding" && (
                  <ChartDetailBar
                    label={selectedBar.label}
                    value={selectedBar.value}
                    unit={units.volume}
                    color={colors.feeding}
                    onViewEntries={() => openDayModal(selectedBar.label, "feeding")}
                    onDismiss={() => setSelectedBar(null)}
                  />
                )}
              </>
            ) : (
              <div style={{ color: "var(--text-dim)", fontSize: 13, textAlign: "center", padding: 40 }}>
                {t("growth.noData", { type: "feeding" })}
              </div>
            )}
          </SectionCard>
        </ArrangeSlot>}

        {/* Daily Feeding Counts by Type */}
        {isFeatureEnabled("feeding") && <ArrangeSlot id="feedingCount" title={t("growth.dailyFeedingCount30d")} className="fade-in fade-in-6">
          <SectionCard title={t("growth.dailyFeedingCount30d")} icon={<Icons.Bottle />} color={colors.feeding}>
            {feedingCountSeries.some((d) => FEEDING_COUNT_KEYS.some((k) => d[k] > 0)) ? (
              <>
              <div style={{ height: 200 }}>
                <ResponsiveContainer width="100%" height="100%">
                  <BarChart data={feedingCountSeries}>
                    <CartesianGrid strokeDasharray="3 3" stroke="#252836" vertical={false} />
                    <XAxis dataKey="date" tick={{ fontSize: 11, fill: "#5A6178" }} axisLine={false} tickLine={false} interval="preserveStartEnd" />
                    <YAxis tick={{ fontSize: 11, fill: "#5A6178" }} axisLine={false} tickLine={false} allowDecimals={false} />
                    <Tooltip content={<CustomTooltip totalLabel={t("growth.sleepTotal")} />} />
                    {FEEDING_COUNT_KEYS.map((key) => (
                      <Bar
                        key={key}
                        dataKey={key}
                        stackId="feed"
                        fill={feedingCountFills[key] || feedingCountFills.other}
                        name={t(feedingCountLabelKeys[key])}
                      />
                    ))}
                  </BarChart>
                </ResponsiveContainer>
              </div>
              <ChartKey items={feedingKey(feedingTypesCounted)} />
              </>
            ) : (
              <div style={{ color: "var(--text-dim)", fontSize: 13, textAlign: "center", padding: 40 }}>
                {t("growth.noData", { type: "feeding" })}
              </div>
            )}
          </SectionCard>
        </ArrangeSlot>}

        {/* Daily Sleep Totals */}
        {isFeatureEnabled("sleep") && <ArrangeSlot id="sleepHours" title={t("growth.dailySleep30d")} className="fade-in fade-in-7">
          <SectionCard
            title={t("growth.dailySleep30d")}
            icon={<Icons.Moon />}
            color={colors.sleep}
            action={<SleepTypeToggle value={sleepType} onChange={handleSleepTypeChange} />}
          >
            {sleepSeries.some((d) => d.hours > 0) ? (
              <>
                <div style={{ height: 200 }}>
                  <ResponsiveContainer width="100%" height="100%">
                    <AreaChart data={sleepHourDays} onClick={() => handleChartClick("sleep", sleepHourDays, "hours")}>
                      <ActiveChartPoint store={activePoints} type="sleep" />
                      <CartesianGrid strokeDasharray="3 3" stroke="#252836" vertical={false} />
                      <XAxis dataKey="date" tick={{ fontSize: 11, fill: "#5A6178" }} axisLine={false} tickLine={false} interval="preserveStartEnd" />
                      <YAxis tick={{ fontSize: 11, fill: "#5A6178" }} axisLine={false} tickLine={false} />
                      <Tooltip content={<CustomTooltip unit="h" totalLabel={t("growth.sleepTotal")} />} />
                      {sleepKinds.map((kind) => (
                        <Area
                          key={kind}
                          type="monotone"
                          dataKey={kind}
                          stackId="hours"
                          name={sleepKindName(kind)}
                          stroke={sleepFills[kind]}
                          strokeWidth={2}
                          fill={sleepFills[kind]}
                          fillOpacity={sleepKinds.length > 1 ? 0.5 : 0.19}
                          dot={false}
                          activeDot={{ r: 4, fill: sleepFills[kind], cursor: "pointer" }}
                          cursor="pointer"
                        />
                      ))}
                    </AreaChart>
                  </ResponsiveContainer>
                </div>
                <ChartKey items={sleepKey} />
                {selectedBar?.type === "sleep" && (
                  <ChartDetailBar
                    label={selectedBar.label}
                    value={selectedBar.value}
                    unit="h"
                    color={colors.sleep}
                    onViewEntries={() => openDayModal(selectedBar.label, "sleep")}
                    onDismiss={() => setSelectedBar(null)}
                  />
                )}
              </>
            ) : (
              <div style={{ color: "var(--text-dim)", fontSize: 13, textAlign: "center", padding: 40 }}>
                {t("growth.noData", { type: "sleep" })}
              </div>
            )}
          </SectionCard>
        </ArrangeSlot>}

        {/* Daily Sleep Counts */}
        {isFeatureEnabled("sleep") && <ArrangeSlot id="sleepCount" title={t("growth.dailySleepCount30d")} className="fade-in fade-in-7">
          <SectionCard
            title={t("growth.dailySleepCount30d")}
            icon={<Icons.Moon />}
            color={colors.sleep}
            action={<SleepTypeToggle value={sleepType} onChange={handleSleepTypeChange} />}
          >
            {sleepCountSeries.some((d) => d.count > 0) ? (
              <>
                <div style={{ height: 200 }}>
                  <ResponsiveContainer width="100%" height="100%">
                    <BarChart data={sleepCountDays} onClick={() => handleChartClick("sleepCount", sleepCountDays, "count")}>
                      <ActiveChartPoint store={activePoints} type="sleepCount" />
                      <CartesianGrid strokeDasharray="3 3" stroke="#252836" vertical={false} />
                      <XAxis dataKey="date" tick={{ fontSize: 11, fill: "#5A6178" }} axisLine={false} tickLine={false} interval="preserveStartEnd" />
                      <YAxis tick={{ fontSize: 11, fill: "#5A6178" }} axisLine={false} tickLine={false} allowDecimals={false} />
                      <Tooltip content={<CustomTooltip totalLabel={t("growth.sleepTotal")} />} />
                      {sleepKinds.map((kind) => (
                        <Bar
                          key={kind}
                          dataKey={kind}
                          stackId="count"
                          name={sleepKindName(kind)}
                          fill={sleepFills[kind]}
                          radius={sleepKinds.length === 1 ? [4, 4, 0, 0] : undefined}
                          cursor="pointer"
                        />
                      ))}
                    </BarChart>
                  </ResponsiveContainer>
                </div>
                <ChartKey items={sleepKey} />
                {selectedBar?.type === "sleepCount" && (
                  <ChartDetailBar
                    label={selectedBar.label}
                    value={selectedBar.value}
                    unit={selectedBar.value === 1 ? t("growth.session") : t("growth.sessions")}
                    color={colors.sleep}
                    onViewEntries={() => openDayModal(selectedBar.label, "sleep")}
                    onDismiss={() => setSelectedBar(null)}
                  />
                )}
              </>
            ) : (
              <div style={{ color: "var(--text-dim)", fontSize: 13, textAlign: "center", padding: 40 }}>
                {t("growth.noData", { type: "sleep" })}
              </div>
            )}
          </SectionCard>
        </ArrangeSlot>}

        {/* Daily Pumping Totals — data-gated like the Overview card so
            families who don't pump aren't stuck with an empty chart */}
        {isFeatureEnabled("pumping") && pumpingSeries.some((d) => d.amount > 0) && <ArrangeSlot id="pumpingAmount" title={t("growth.dailyPumping30d")} className="fade-in fade-in-7">
          <SectionCard title={t("growth.dailyPumping30d")} icon={<Icons.Bottle />} color={colors.pumping}>
            <>
              <div style={{ height: 200 }}>
                <ResponsiveContainer width="100%" height="100%">
                  <AreaChart data={pumpingSeries} onClick={() => handleChartClick("pumping", pumpingSeries, "amount")}>
                    <ActiveChartPoint store={activePoints} type="pumping" />
                    <CartesianGrid strokeDasharray="3 3" stroke="#252836" vertical={false} />
                    <XAxis dataKey="date" tick={{ fontSize: 11, fill: "#5A6178" }} axisLine={false} tickLine={false} interval="preserveStartEnd" />
                    <YAxis tick={{ fontSize: 11, fill: "#5A6178" }} axisLine={false} tickLine={false} />
                    <Tooltip content={<CustomTooltip />} />
                    <Area
                      type="monotone"
                      dataKey="amount"
                      stroke={colors.pumping}
                      strokeWidth={2}
                      fill={`${colors.pumping}30`}
                      dot={false}
                      activeDot={{ r: 4, fill: colors.pumping, cursor: "pointer" }}
                      cursor="pointer"
                    />
                  </AreaChart>
                </ResponsiveContainer>
              </div>
              {selectedBar?.type === "pumping" && (
                <ChartDetailBar
                  label={selectedBar.label}
                  value={selectedBar.value}
                  unit={units.volume}
                  color={colors.pumping}
                  onViewEntries={() => openDayModal(selectedBar.label, "pumping")}
                  onDismiss={() => setSelectedBar(null)}
                />
              )}
            </>
          </SectionCard>
        </ArrangeSlot>}

        {/* Daily Pumping Counts — gated on sessions rather than amounts so
            it still shows for entries logged without an amount */}
        {isFeatureEnabled("pumping") && pumpingCountSeries.some((d) => d.count > 0) && <ArrangeSlot id="pumpingCount" title={t("growth.dailyPumpingCount30d")} className="fade-in fade-in-7">
          <SectionCard title={t("growth.dailyPumpingCount30d")} icon={<Icons.Bottle />} color={colors.pumping}>
            <>
              <div style={{ height: 200 }}>
                <ResponsiveContainer width="100%" height="100%">
                  <BarChart data={pumpingCountSeries} onClick={() => handleChartClick("pumpingCount", pumpingCountSeries, "count")}>
                    <ActiveChartPoint store={activePoints} type="pumpingCount" />
                    <CartesianGrid strokeDasharray="3 3" stroke="#252836" vertical={false} />
                    <XAxis dataKey="date" tick={{ fontSize: 11, fill: "#5A6178" }} axisLine={false} tickLine={false} interval="preserveStartEnd" />
                    <YAxis tick={{ fontSize: 11, fill: "#5A6178" }} axisLine={false} tickLine={false} allowDecimals={false} />
                    <Tooltip content={<CustomTooltip />} />
                    <Bar dataKey="count" fill={colors.pumping} radius={[4, 4, 0, 0]} opacity={0.85} cursor="pointer" />
                  </BarChart>
                </ResponsiveContainer>
              </div>
              {selectedBar?.type === "pumpingCount" && (
                <ChartDetailBar
                  label={selectedBar.label}
                  value={selectedBar.value}
                  unit={selectedBar.value === 1 ? t("growth.session") : t("growth.sessions")}
                  color={colors.pumping}
                  onViewEntries={() => openDayModal(selectedBar.label, "pumping")}
                  onDismiss={() => setSelectedBar(null)}
                />
              )}
            </>
          </SectionCard>
        </ArrangeSlot>}

        {/* Weight Chart */}
        {isFeatureEnabled("weight") && <ArrangeSlot id="weightTrend" title={t("growth.weightTrend")} className="fade-in fade-in-8">
          <SectionCard
            title={t("growth.weightTrend")}
            icon={<Icons.Weight />}
            color={colors.growth}
            action={canShowWHO ? <WHOToggle on={whoView.weight} onToggle={() => setWhoView(v => ({ ...v, weight: !v.weight }))} /> : null}
          >
            {whoView.weight && canShowWHO ? (
              <WHOGrowthChart metric="weight" sex={sex} birthDate={birthDate} entries={weights} valueField="weight" unit={units.weight} color={colors.growth} />
            ) : weightSeries.length >= 2 ? (
              <>
                <div style={{ height: 200 }}>
                  <ResponsiveContainer width="100%" height="100%">
                    <LineChart data={weightSeries} onClick={() => handleChartClick("weight", weightSeries, "weight")}>
                      <ActiveChartPoint store={activePoints} type="weight" />
                      <CartesianGrid strokeDasharray="3 3" stroke="#252836" vertical={false} />
                      <XAxis dataKey="timestamp" type="number" scale="time" domain={["dataMin", "dataMax"]} tickFormatter={formatGrowthTick} tick={{ fontSize: 11, fill: "#5A6178" }} axisLine={false} tickLine={false} />
                      <YAxis tick={{ fontSize: 11, fill: "#5A6178" }} axisLine={false} tickLine={false} domain={["auto", "auto"]} />
                      <Tooltip content={<CustomTooltip labelFormatter={formatGrowthTick} />} />
                      <Line
                        type="monotone"
                        dataKey="weight"
                        stroke={colors.growth}
                        strokeWidth={2.5}
                        dot={{ fill: colors.growth, r: 4, cursor: "pointer" }}
                        activeDot={{ r: 6, cursor: "pointer" }}
                      />
                    </LineChart>
                  </ResponsiveContainer>
                </div>
                {selectedBar?.type === "weight" && (
                  <ChartDetailBar
                    label={formatGrowthTick(selectedBar.label)}
                    value={selectedBar.value}
                    unit={units.weight}
                    color={colors.growth}
                    actionLabel={t("general.edit")}
                    onViewEntries={() => {
                      if (selectedBar.entry) onEditEntry?.("weight", selectedBar.entry);
                      setSelectedBar(null);
                    }}
                    onDismiss={() => setSelectedBar(null)}
                  />
                )}
              </>
            ) : (
              <div style={{ color: "var(--text-dim)", fontSize: 13, textAlign: "center", padding: 40 }}>
                {weightSeries.length === 1 ? t("growth.needTwoMeasurements") : t("growth.noData", { type: "weight" })}
              </div>
            )}
          </SectionCard>
        </ArrangeSlot>}

        {/* Height Chart */}
        {isFeatureEnabled("height") && <ArrangeSlot id="heightTrend" title={t("growth.heightTrend")} className="fade-in fade-in-9">
          <SectionCard
            title={t("growth.heightTrend")}
            icon={<Icons.Ruler />}
            color={colors.height}
            action={canShowWHO ? <WHOToggle on={whoView.height} onToggle={() => setWhoView(v => ({ ...v, height: !v.height }))} /> : null}
          >
            {whoView.height && canShowWHO ? (
              <WHOGrowthChart metric="height" sex={sex} birthDate={birthDate} entries={heights} valueField="height" unit={units.length} color={colors.height} />
            ) : heightSeries.length >= 2 ? (
              <>
                <div style={{ height: 200 }}>
                  <ResponsiveContainer width="100%" height="100%">
                    <LineChart data={heightSeries} onClick={() => handleChartClick("height", heightSeries, "height")}>
                      <ActiveChartPoint store={activePoints} type="height" />
                      <CartesianGrid strokeDasharray="3 3" stroke="#252836" vertical={false} />
                      <XAxis dataKey="timestamp" type="number" scale="time" domain={["dataMin", "dataMax"]} tickFormatter={formatGrowthTick} tick={{ fontSize: 11, fill: "#5A6178" }} axisLine={false} tickLine={false} />
                      <YAxis tick={{ fontSize: 11, fill: "#5A6178" }} axisLine={false} tickLine={false} domain={["auto", "auto"]} />
                      <Tooltip content={<CustomTooltip labelFormatter={formatGrowthTick} />} />
                      <Line
                        type="monotone"
                        dataKey="height"
                        stroke={colors.height}
                        strokeWidth={2.5}
                        dot={{ fill: colors.height, r: 4, cursor: "pointer" }}
                        activeDot={{ r: 6, cursor: "pointer" }}
                      />
                    </LineChart>
                  </ResponsiveContainer>
                </div>
                {selectedBar?.type === "height" && (
                  <ChartDetailBar
                    label={formatGrowthTick(selectedBar.label)}
                    value={selectedBar.value}
                    unit={units.length}
                    color={colors.height}
                    actionLabel={t("general.edit")}
                    onViewEntries={() => {
                      if (selectedBar.entry) onEditEntry?.("height", selectedBar.entry);
                      setSelectedBar(null);
                    }}
                    onDismiss={() => setSelectedBar(null)}
                  />
                )}
              </>
            ) : (
              <div style={{ color: "var(--text-dim)", fontSize: 13, textAlign: "center", padding: 40 }}>
                {heightSeries.length === 1 ? t("growth.needTwoMeasurements") : t("growth.noData", { type: "height" })}
              </div>
            )}
          </SectionCard>
        </ArrangeSlot>}
        {/* Head Circumference Chart */}
        {isFeatureEnabled("headcirc") && <ArrangeSlot id="headCircTrend" title={t("growth.headCircTrend")} className="fade-in fade-in-10">
          <SectionCard
            title={t("growth.headCircTrend")}
            icon={<Icons.Baby />}
            color={colors.growth}
            action={canShowWHO ? <WHOToggle on={whoView.headcirc} onToggle={() => setWhoView(v => ({ ...v, headcirc: !v.headcirc }))} /> : null}
          >
            {whoView.headcirc && canShowWHO ? (
              <WHOGrowthChart metric="headcirc" sex={sex} birthDate={birthDate} entries={headCircumferences} valueField="head_circumference" unit={units.length} color={colors.growth} />
            ) : headCircSeries.length >= 2 ? (
              <>
                <div style={{ height: 200 }}>
                  <ResponsiveContainer width="100%" height="100%">
                    <LineChart data={headCircSeries} onClick={() => handleChartClick("headcirc", headCircSeries, "head_circumference")}>
                      <ActiveChartPoint store={activePoints} type="headcirc" />
                      <CartesianGrid strokeDasharray="3 3" stroke="#252836" vertical={false} />
                      <XAxis dataKey="timestamp" type="number" scale="time" domain={["dataMin", "dataMax"]} tickFormatter={formatGrowthTick} tick={{ fontSize: 11, fill: "#5A6178" }} axisLine={false} tickLine={false} />
                      <YAxis tick={{ fontSize: 11, fill: "#5A6178" }} axisLine={false} tickLine={false} domain={["auto", "auto"]} />
                      <Tooltip content={<CustomTooltip labelFormatter={formatGrowthTick} />} />
                      <Line type="monotone" dataKey="head_circumference" stroke={colors.growth} strokeWidth={2.5} dot={{ fill: colors.growth, r: 4, cursor: "pointer" }} activeDot={{ r: 6, cursor: "pointer" }} />
                    </LineChart>
                  </ResponsiveContainer>
                </div>
                {selectedBar?.type === "headcirc" && (
                  <ChartDetailBar
                    label={formatGrowthTick(selectedBar.label)}
                    value={selectedBar.value}
                    unit={units.length}
                    color={colors.growth}
                    actionLabel={t("general.edit")}
                    onViewEntries={() => {
                      if (selectedBar.entry) onEditEntry?.("headcirc", selectedBar.entry);
                      setSelectedBar(null);
                    }}
                    onDismiss={() => setSelectedBar(null)}
                  />
                )}
              </>
            ) : (
              <div style={{ color: "var(--text-dim)", fontSize: 13, textAlign: "center", padding: 40 }}>
                {headCircSeries.length === 1 ? t("growth.needTwoMeasurements") : t("growth.noData", { type: "head circumference" })}
              </div>
            )}
          </SectionCard>
        </ArrangeSlot>}

        {/* BMI Chart */}
        {isFeatureEnabled("bmi") && <ArrangeSlot id="bmiTrend" title={t("growth.bmiTrend")} className="fade-in fade-in-11">
          <SectionCard
            title={t("growth.bmiTrend")}
            icon={<Icons.TrendUp />}
            color={colors.feeding}
            action={canShowWHO ? <WHOToggle on={whoView.bmi} onToggle={() => setWhoView(v => ({ ...v, bmi: !v.bmi }))} /> : null}
          >
            {whoView.bmi && canShowWHO ? (
              <WHOGrowthChart
                metric="bmi"
                sex={sex}
                birthDate={birthDate}
                entries={bmiSeries.map((p) => ({ date: p.dateStr, bmi: p.bmi }))}
                valueField="bmi"
                unit="kg/m²"
                color={colors.feeding}
              />
            ) : bmiSeries.length >= 2 ? (
              <div style={{ height: 200 }}>
                <ResponsiveContainer width="100%" height="100%">
                  <LineChart data={bmiSeries}>
                    <CartesianGrid strokeDasharray="3 3" stroke="#252836" vertical={false} />
                    <XAxis dataKey="timestamp" type="number" scale="time" domain={["dataMin", "dataMax"]} tickFormatter={formatGrowthTick} tick={{ fontSize: 11, fill: "#5A6178" }} axisLine={false} tickLine={false} />
                    <YAxis tick={{ fontSize: 11, fill: "#5A6178" }} axisLine={false} tickLine={false} domain={["auto", "auto"]} />
                    <Tooltip content={<CustomTooltip labelFormatter={formatGrowthTick} />} />
                    <Line type="monotone" dataKey="bmi" stroke={colors.feeding} strokeWidth={2.5} dot={{ fill: colors.feeding, r: 4 }} activeDot={{ r: 6 }} />
                  </LineChart>
                </ResponsiveContainer>
              </div>
            ) : (
              <div style={{ color: "var(--text-dim)", fontSize: 13, textAlign: "center", padding: 40 }}>
                {bmiSeries.length === 1 ? t("growth.needTwoMeasurements") : t("growth.noData", { type: "BMI" })}
              </div>
            )}
          </SectionCard>
        </ArrangeSlot>}
      </ArrangeGrid>

      {dayModal && (
        <DayActivitiesModal
          day={dayModal.day}
          type={dayModal.type}
          data={dayModal.data}
          onEditEntry={onEditEntry}
          onClose={() => setDayModal(null)}
        />
      )}
    </>
  );
}

function WHOToggle({ on, onToggle }) {
  const { t } = useI18n();
  return (
    <button
      onClick={onToggle}
      title={t("growth.whoTooltip")}
      style={{
        fontSize: 11,
        fontWeight: 500,
        padding: "4px 10px",
        borderRadius: 6,
        border: "1px solid var(--border)",
        background: on ? "#6C5CE7" : "var(--card-bg)",
        color: on ? "white" : "var(--text-muted)",
        cursor: "pointer",
        fontFamily: "inherit",
      }}
    >
      {on ? t("growth.whoOn") : t("growth.whoOff")}
    </button>
  );
}
