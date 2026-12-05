// Mock data for demo mode — generates realistic Baby Buddy API responses
// using relative dates so charts always look current.

function pad(n) {
  return String(n).padStart(2, "0");
}

function isoLocal(date) {
  return `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())}T${pad(date.getHours())}:${pad(date.getMinutes())}:00`;
}

function isoDate(date) {
  return `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())}`;
}

function hoursAgo(h, m = 0) {
  return new Date(Date.now() - h * 3600000 - m * 60000);
}

function daysAgo(d) {
  const date = new Date();
  date.setDate(date.getDate() - d);
  return date;
}

function duration(h, m, s = 0) {
  return `${pad(h)}:${pad(m)}:${pad(s)}`;
}

// --- Children ---

// How old each child is today, in days.
const EMMA_AGE_DAYS = 120;
const LIAM_AGE_DAYS = 731;

// Each has a sex, as the Growth tab only offers WHO's lines for a child that
// has one.
const children = [
  {
    id: 1,
    first_name: "Emma",
    last_name: "Demo",
    birth_date: isoDate(daysAgo(EMMA_AGE_DAYS)),
    picture: null,
    sex: "female",
  },
  {
    id: 2,
    first_name: "Liam",
    last_name: "Demo",
    birth_date: isoDate(daysAgo(LIAM_AGE_DAYS)),
    picture: null,
    sex: "male",
  },
];

// --- Emma (4 months) — infant data ---

function emmaFeedings() {
  return [
    { id: 1, child: 1, start: isoLocal(hoursAgo(1)), end: isoLocal(hoursAgo(0, 45)), type: "breast milk", method: "bottle", amount: 120, duration: duration(0, 15) },
    { id: 2, child: 1, start: isoLocal(hoursAgo(4)), end: isoLocal(hoursAgo(3, 40)), type: "breast milk", method: "bottle", amount: 150, duration: duration(0, 20) },
    { id: 3, child: 1, start: isoLocal(hoursAgo(7, 30)), end: isoLocal(hoursAgo(7, 10)), type: "breast milk", method: "left breast", amount: null, duration: duration(0, 20) },
    { id: 4, child: 1, start: isoLocal(hoursAgo(10)), end: isoLocal(hoursAgo(9, 45)), type: "breast milk", method: "bottle", amount: 130, duration: duration(0, 15) },
  ];
}

function emmaWeeklyFeedings() {
  const entries = [...emmaFeedings()];
  const amounts = [480, 520, 460, 500, 490, 510, 0];
  for (let d = 1; d <= 6; d++) {
    const base = daysAgo(d);
    const dailyAmount = amounts[d] || 480;
    const count = 4 + Math.floor(Math.random() * 2);
    const perFeeding = Math.round(dailyAmount / count);
    for (let f = 0; f < count; f++) {
      const start = new Date(base);
      start.setHours(6 + f * 3, Math.floor(Math.random() * 30));
      const end = new Date(start.getTime() + 15 * 60000);
      entries.push({
        id: 100 + d * 10 + f, child: 1,
        start: isoLocal(start), end: isoLocal(end),
        type: "breast milk", method: f % 2 === 0 ? "bottle" : "left breast",
        amount: f % 2 === 0 ? perFeeding : null, duration: duration(0, 15),
      });
    }
  }
  return entries;
}

function emmaSleep() {
  return [
    { id: 1, child: 1, start: isoLocal(hoursAgo(3)), end: isoLocal(hoursAgo(2)), duration: duration(1, 0), nap: true },
    { id: 2, child: 1, start: isoLocal(hoursAgo(8)), end: isoLocal(hoursAgo(6, 30)), duration: duration(1, 30), nap: true },
    { id: 3, child: 1, start: isoLocal(hoursAgo(14)), end: isoLocal(hoursAgo(6, 0)), duration: duration(8, 0), nap: false },
  ];
}

function emmaWeeklySleep() {
  const entries = [...emmaSleep()];
  for (let d = 1; d <= 6; d++) {
    const base = daysAgo(d);
    const nightStart = new Date(base); nightStart.setHours(20, 0);
    const nightEnd = new Date(base); nightEnd.setDate(nightEnd.getDate() + 1); nightEnd.setHours(6, 30);
    entries.push({ id: 200 + d * 10, child: 1, start: isoLocal(nightStart), end: isoLocal(nightEnd), duration: duration(10, 30), nap: false });
    const napStart = new Date(base); napStart.setHours(13, 0);
    entries.push({ id: 200 + d * 10 + 1, child: 1, start: isoLocal(napStart), end: isoLocal(new Date(napStart.getTime() + 90 * 60000)), duration: duration(1, 30), nap: true });
  }
  return entries;
}

function emmaChanges() {
  return [
    { id: 1, child: 1, time: isoLocal(hoursAgo(0, 30)), wet: true, solid: false, color: "", amount: null },
    { id: 2, child: 1, time: isoLocal(hoursAgo(2, 15)), wet: true, solid: true, color: "brown", amount: null },
    { id: 3, child: 1, time: isoLocal(hoursAgo(5)), wet: true, solid: false, color: "", amount: null },
    { id: 4, child: 1, time: isoLocal(hoursAgo(8)), wet: false, solid: true, color: "yellow", amount: null },
    { id: 5, child: 1, time: isoLocal(hoursAgo(11)), wet: true, solid: false, color: "", amount: null },
  ];
}

function emmaTummyTimes() {
  return [
    { id: 1, child: 1, start: isoLocal(hoursAgo(2)), end: isoLocal(hoursAgo(1, 50)), duration: duration(0, 10) },
    { id: 2, child: 1, start: isoLocal(hoursAgo(6)), end: isoLocal(hoursAgo(5, 45)), duration: duration(0, 15) },
  ];
}

function emmaWeeklyTummy() {
  const entries = [...emmaTummyTimes()];
  for (let d = 1; d <= 6; d++) {
    const base = daysAgo(d);
    const sessions = 2 + Math.floor(Math.random() * 2);
    for (let s = 0; s < sessions; s++) {
      const start = new Date(base);
      start.setHours(9 + s * 4, Math.floor(Math.random() * 30));
      const mins = 8 + Math.floor(Math.random() * 10);
      entries.push({
        id: 300 + d * 10 + s, child: 1,
        start: isoLocal(start), end: isoLocal(new Date(start.getTime() + mins * 60000)),
        duration: duration(0, mins),
      });
    }
  }
  return entries;
}

function emmaMonthlyFeedings() {
  const entries = [];
  for (let d = 0; d < 30; d++) {
    const base = daysAgo(d);
    const dailyAmount = 420 + Math.floor(Math.random() * 120);
    const count = 4 + Math.floor(Math.random() * 3);
    const perFeeding = Math.round(dailyAmount / count);
    for (let f = 0; f < count; f++) {
      const start = new Date(base);
      start.setHours(6 + f * 3, Math.floor(Math.random() * 30));
      const end = new Date(start.getTime() + 15 * 60000);
      entries.push({
        id: 500 + d * 10 + f, child: 1,
        start: isoLocal(start), end: isoLocal(end),
        type: "breast milk", method: f % 2 === 0 ? "bottle" : "left breast",
        amount: f % 2 === 0 ? perFeeding : null, duration: duration(0, 15),
      });
    }
  }
  return entries;
}

function emmaMonthlySleep() {
  const entries = [];
  for (let d = 0; d < 30; d++) {
    const base = daysAgo(d);
    const nightHours = 9 + Math.random() * 2;
    const nightStart = new Date(base); nightStart.setHours(20, Math.floor(Math.random() * 30));
    const nightMins = Math.round(nightHours * 60);
    entries.push({
      id: 800 + d * 10, child: 1,
      start: isoLocal(nightStart), end: isoLocal(new Date(nightStart.getTime() + nightMins * 60000)),
      duration: duration(Math.floor(nightHours), Math.round((nightHours % 1) * 60)), nap: false,
    });
    const napMins = 60 + Math.floor(Math.random() * 60);
    const napStart = new Date(base); napStart.setHours(13, Math.floor(Math.random() * 30));
    entries.push({
      id: 800 + d * 10 + 1, child: 1,
      start: isoLocal(napStart), end: isoLocal(new Date(napStart.getTime() + napMins * 60000)),
      duration: duration(Math.floor(napMins / 60), napMins % 60), nap: true,
    });
  }
  return entries;
}

// --- Liam (2 years) — toddler data ---

function liamFeedings() {
  // Toddler: 3 meals + snack, whole milk in cup, larger amounts
  return [
    { id: 1, child: 2, start: isoLocal(hoursAgo(1)), end: isoLocal(hoursAgo(0, 40)), type: "fortified breast milk", method: "bottle", amount: 200, duration: duration(0, 20) },
    { id: 2, child: 2, start: isoLocal(hoursAgo(5)), end: isoLocal(hoursAgo(4, 30)), type: "fortified breast milk", method: "bottle", amount: 180, duration: duration(0, 30) },
    { id: 3, child: 2, start: isoLocal(hoursAgo(9)), end: isoLocal(hoursAgo(8, 30)), type: "fortified breast milk", method: "bottle", amount: 220, duration: duration(0, 30) },
  ];
}

function liamWeeklyFeedings() {
  const entries = [...liamFeedings()];
  for (let d = 1; d <= 6; d++) {
    const base = daysAgo(d);
    const meals = 3;
    const hours = [7, 12, 18];
    for (let f = 0; f < meals; f++) {
      const start = new Date(base);
      start.setHours(hours[f], Math.floor(Math.random() * 20));
      const end = new Date(start.getTime() + 25 * 60000);
      entries.push({
        id: 100 + d * 10 + f, child: 2,
        start: isoLocal(start), end: isoLocal(end),
        type: "fortified breast milk", method: "bottle",
        amount: 180 + Math.floor(Math.random() * 60), duration: duration(0, 25),
      });
    }
  }
  return entries;
}

function liamSleep() {
  // Toddler: longer night sleep, single afternoon nap
  return [
    { id: 1, child: 2, start: isoLocal(hoursAgo(3)), end: isoLocal(hoursAgo(1, 30)), duration: duration(1, 30), nap: true },
    { id: 2, child: 2, start: isoLocal(hoursAgo(14)), end: isoLocal(hoursAgo(3, 30)), duration: duration(10, 30), nap: false },
  ];
}

function liamWeeklySleep() {
  const entries = [...liamSleep()];
  for (let d = 1; d <= 6; d++) {
    const base = daysAgo(d);
    const nightStart = new Date(base); nightStart.setHours(19, 30);
    const nightEnd = new Date(base); nightEnd.setDate(nightEnd.getDate() + 1); nightEnd.setHours(6, 0 + Math.floor(Math.random() * 30));
    const nightMins = Math.round((nightEnd - nightStart) / 60000);
    entries.push({ id: 200 + d * 10, child: 2, start: isoLocal(nightStart), end: isoLocal(nightEnd), duration: duration(Math.floor(nightMins / 60), nightMins % 60), nap: false });
    const napStart = new Date(base); napStart.setHours(12, 30 + Math.floor(Math.random() * 30));
    const napMins = 75 + Math.floor(Math.random() * 45);
    entries.push({ id: 200 + d * 10 + 1, child: 2, start: isoLocal(napStart), end: isoLocal(new Date(napStart.getTime() + napMins * 60000)), duration: duration(Math.floor(napMins / 60), napMins % 60), nap: true });
  }
  return entries;
}

function liamChanges() {
  // Toddler: fewer diapers, mostly solid
  return [
    { id: 1, child: 2, time: isoLocal(hoursAgo(1)), wet: true, solid: false, color: "", amount: null },
    { id: 2, child: 2, time: isoLocal(hoursAgo(4)), wet: true, solid: true, color: "brown", amount: null },
    { id: 3, child: 2, time: isoLocal(hoursAgo(8)), wet: true, solid: false, color: "", amount: null },
    { id: 4, child: 2, time: isoLocal(hoursAgo(12)), wet: true, solid: true, color: "brown", amount: null },
  ];
}

function liamMonthlyFeedings() {
  const entries = [];
  for (let d = 0; d < 30; d++) {
    const base = daysAgo(d);
    const meals = 3;
    const hours = [7, 12, 18];
    for (let f = 0; f < meals; f++) {
      const start = new Date(base);
      start.setHours(hours[f], Math.floor(Math.random() * 20));
      const end = new Date(start.getTime() + 25 * 60000);
      entries.push({
        id: 500 + d * 10 + f, child: 2,
        start: isoLocal(start), end: isoLocal(end),
        type: "fortified breast milk", method: "bottle",
        amount: 180 + Math.floor(Math.random() * 60), duration: duration(0, 25),
      });
    }
  }
  return entries;
}

function liamMonthlySleep() {
  const entries = [];
  for (let d = 0; d < 30; d++) {
    const base = daysAgo(d);
    const nightStart = new Date(base); nightStart.setHours(19, 30 + Math.floor(Math.random() * 15));
    const nightHours = 10 + Math.random() * 1.5;
    const nightMins = Math.round(nightHours * 60);
    entries.push({
      id: 800 + d * 10, child: 2,
      start: isoLocal(nightStart), end: isoLocal(new Date(nightStart.getTime() + nightMins * 60000)),
      duration: duration(Math.floor(nightHours), Math.round((nightHours % 1) * 60)), nap: false,
    });
    const napMins = 75 + Math.floor(Math.random() * 45);
    const napStart = new Date(base); napStart.setHours(12, 30 + Math.floor(Math.random() * 30));
    entries.push({
      id: 800 + d * 10 + 1, child: 2,
      start: isoLocal(napStart), end: isoLocal(new Date(napStart.getTime() + napMins * 60000)),
      duration: duration(Math.floor(napMins / 60), napMins % 60), nap: true,
    });
  }
  return entries;
}

// --- Shared generators (temperatures are similar for any age) ---

function generateTemperatures(childId) {
  return [
    { id: 1, child: childId, time: isoLocal(hoursAgo(2)), temperature: 36.6 },
    { id: 2, child: childId, time: isoLocal(hoursAgo(26)), temperature: 36.8 },
    { id: 3, child: childId, time: isoLocal(hoursAgo(50)), temperature: 36.5 },
    { id: 4, child: childId, time: isoLocal(hoursAgo(74)), temperature: 36.7 },
  ];
}

// --- Growth measurements ---

// A child's measurements as the server lists them: newest first, with the
// value as a number. `byAge` is [age in days, value] from the oldest on. The
// dates are counted back from today, so the child is always the same age.
function measurements(childId, ageToday, field, byAge) {
  return byAge
    .map(([ageDays, value], i) => ({
      id: i + 1,
      child: childId,
      date: isoDate(daysAgo(ageToday - ageDays)),
      [field]: value,
    }))
    .reverse();
}

// Emma, a girl of four months who has grown a little above WHO's median since
// birth. She is weighed every ten days and measured every fifteen, and her
// head is measured once a month. Every thirtieth day therefore has a weight
// and a length taken together, which is what a BMI is calculated from.
const EMMA_WEIGHTS = [
  [0, 3.38], [10, 3.55], [20, 3.98], [30, 4.36], [40, 4.66], [50, 5.04], [60, 5.32],
  [70, 5.55], [80, 5.84], [90, 6.02], [100, 6.27], [110, 6.42], [120, 6.65],
];
const EMMA_HEIGHTS = [
  [0, 49.5], [15, 52], [30, 54.5], [45, 56], [60, 57.5], [75, 59], [90, 60.5], [105, 61.5], [120, 62.5],
];
const EMMA_HEAD_CIRCUMFERENCES = [[0, 34], [30, 36.8], [60, 38.5], [90, 39.7], [120, 40.8]];

// Liam, a boy who has just turned two and is close to WHO's median. Over the
// last four months he was weighed every two weeks and measured every three.
const LIAM_WEIGHTS = [
  [605, 11], [619, 11.16], [633, 11.32], [647, 11.48], [661, 11.64],
  [675, 11.8], [689, 11.96], [703, 12.12], [717, 12.28], [731, 12.44],
];
const LIAM_HEIGHTS = [[626, 84], [647, 84.8], [668, 85.6], [689, 86.4], [710, 87.2], [731, 88]];
const LIAM_HEAD_CIRCUMFERENCES = [[647, 48], [689, 48.2], [731, 48.4]];

function emmaData() {
  return {
    feedings: emmaFeedings(),
    weeklyFeedings: emmaWeeklyFeedings(),
    sleepEntries: emmaSleep(),
    weeklySleep: emmaWeeklySleep(),
    changes: emmaChanges(),
    tummyTimes: emmaTummyTimes(),
    weeklyTummyTimes: emmaWeeklyTummy(),
    temperatures: generateTemperatures(1),
    weights: measurements(1, EMMA_AGE_DAYS, "weight", EMMA_WEIGHTS),
    heights: measurements(1, EMMA_AGE_DAYS, "height", EMMA_HEIGHTS),
    headCircumferences: measurements(1, EMMA_AGE_DAYS, "head_circumference", EMMA_HEAD_CIRCUMFERENCES),
    notes: [
      { id: 1, child: 1, note: "Emma smiled for the first time today!", time: isoLocal(hoursAgo(3)) },
      { id: 2, child: 1, note: "Started showing interest in colorful toys during tummy time", time: isoLocal(hoursAgo(8)) },
      { id: 3, child: 1, note: "Doctor visit: all vaccinations up to date, growing well", time: isoLocal(hoursAgo(48)) },
    ],
    monthlyFeedings: emmaMonthlyFeedings(),
    monthlySleep: emmaMonthlySleep(),
    timers: [],
  };
}

function liamData() {
  return {
    feedings: liamFeedings(),
    weeklyFeedings: liamWeeklyFeedings(),
    sleepEntries: liamSleep(),
    weeklySleep: liamWeeklySleep(),
    changes: liamChanges(),
    tummyTimes: [],  // toddlers don't do tummy time
    weeklyTummyTimes: [],
    temperatures: generateTemperatures(2),
    weights: measurements(2, LIAM_AGE_DAYS, "weight", LIAM_WEIGHTS),
    heights: measurements(2, LIAM_AGE_DAYS, "height", LIAM_HEIGHTS),
    headCircumferences: measurements(2, LIAM_AGE_DAYS, "head_circumference", LIAM_HEAD_CIRCUMFERENCES),
    notes: [
      { id: 4, child: 2, note: "Liam said 'banana' clearly for the first time", time: isoLocal(hoursAgo(5)) },
      { id: 5, child: 2, note: "Loves playing with building blocks, stacked 5 high today", time: isoLocal(hoursAgo(28)) },
    ],
    monthlyFeedings: liamMonthlyFeedings(),
    monthlySleep: liamMonthlySleep(),
    timers: [],
  };
}

function dataForChild(childId) {
  return childId === 2 ? liamData() : emmaData();
}

export function getMockData(childId) {
  const id = childId || children[0].id;
  return {
    children,
    ...dataForChild(id),
  };
}
