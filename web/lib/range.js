// Dates are "YYYY-MM-DD" strings in UTC. The "to" date is included.
const DAY_MS = 86400000;
const PRESET_DAYS = [1, 7, 30, 90];

const toDate = (ms) => new Date(ms).toISOString().slice(0, 10);

export const addDays = (date, days) => toDate(Date.parse(date) + days * DAY_MS);

// dataDates is the first and last day that has data. dataset.end is excluded.
export function dataDates(dataset) {
  return { first: toDate(Date.parse(dataset.start)), last: toDate(Date.parse(dataset.end) - 1) };
}

// presets lists the ranges that fit in the data. "All" is added only when no
// other preset already covers exactly all of it.
export function presets(dataset) {
  const { first, last } = dataDates(dataset);
  const days = (Date.parse(last) - Date.parse(first)) / DAY_MS + 1;
  const list = PRESET_DAYS.filter((n) => n <= days).map((n) => ({
    value: String(n),
    label: `Last ${n} ${n === 1 ? 'day' : 'days'}`,
  }));
  if (!PRESET_DAYS.includes(days)) list.push({ value: 'all', label: 'All' });
  return list;
}

export function presetDates(value, dataset) {
  const { first, last } = dataDates(dataset);
  return { from: value === 'all' ? first : addDays(last, 1 - Number(value)), to: last };
}

// checkDates returns what is wrong with a custom range, or "".
export function checkDates(from, to, dataset) {
  const { first, last } = dataDates(dataset);
  if (!from || !to) return 'Choose both dates.';
  if (from > to) return 'The "From" date is after the "To" date.';
  if (from < first || to > last) return `There is data from ${first} to ${last}.`;
  return '';
}

// readSelection takes the selection from the URL query. Anything missing or
// wrong falls back to the default: the longest preset.
export function readSelection(query, servers, dataset) {
  const params = new URLSearchParams(query);
  const oneOf = (name, allowed, fallback) =>
    allowed.includes(params.get(name)) ? params.get(name) : fallback;
  const ranges = presets(dataset).map((p) => p.value);

  const selection = {
    server: oneOf('server', servers.map((s) => String(s.id)), String(servers[0].id)),
    metric: oneOf('metric', ['cpu', 'memory', 'response_ms'], 'cpu'),
    mode: oneOf('mode', ['raw', 'daily', 'lttb', 'stream', 'packed', 'timescale'], 'raw'),
    range: oneOf('range', ranges, ranges.at(-1)),
  };

  const from = params.get('from');
  const to = params.get('to');
  const isDate = (text) => /^\d{4}-\d{2}-\d{2}$/.test(text ?? '');
  if (isDate(from) && isDate(to) && !checkDates(from, to, dataset)) {
    return { ...selection, range: 'custom', from, to };
  }
  return { ...selection, ...presetDates(selection.range, dataset) };
}

export function writeSelection({ server, metric, mode, range, from, to }) {
  const dates = range === 'custom' ? { from, to } : { range };
  return '?' + new URLSearchParams({ server, metric, mode, ...dates });
}

// apiURL is the request for the selection in one mode.
export function apiURL({ server, metric, from, to }, mode) {
  return '/api/metrics?' + new URLSearchParams({
    server,
    metric,
    from: `${from}T00:00:00Z`,
    to: `${addDays(to, 1)}T00:00:00Z`,
    mode,
  });
}
