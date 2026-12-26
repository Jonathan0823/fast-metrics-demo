// The parts of one load, in the order they are shown. Their sum is the total.
export const PARTS = [
  { key: 'database', label: 'Database' },
  { key: 'lttb', label: 'LTTB' },
  { key: 'transfer', label: 'Server, download and parsing' },
  { key: 'draw', label: 'Drawing' },
];

// partsOf is PARTS for one mode. The stream and packed modes run LTTB while they
// read, so its time is part of the database time and can't be shown apart.
export function partsOf(mode) {
  if (mode !== 'stream' && mode !== 'packed') return PARTS;
  return PARTS.filter(({ key }) => key !== 'lttb')
    .map((part) => (part.key === 'database' ? { ...part, label: 'Database and LTTB' } : part));
}

// splitLoad divides a load into PARTS. start, parsed and painted are
// performance.now() times in the browser; stats comes from the API reply.
export function splitLoad({ start, parsed, painted }, stats) {
  return {
    database: stats.query_ms,
    lttb: stats.process_ms,
    // What is left of the request, plus reading the JSON.
    transfer: parsed - start - stats.query_ms - stats.process_ms,
    draw: painted - parsed,
    total: painted - start,
  };
}

// roundParts rounds to 0.1 ms so that the shown parts still add up to the shown
// total: it rounds the running sum, not each part.
export function roundParts(parts) {
  const rounded = {};
  let sum = 0;
  let shown = 0;
  for (const { key } of PARTS) {
    sum += parts[key];
    const next = Math.round(sum * 10);
    rounded[key] = (next - shown) / 10;
    shown = next;
  }
  rounded.total = shown / 10;
  return rounded;
}

// medianRun returns the run with the median total (use an odd number of runs).
// Keeping a whole run means its parts add up to its total.
export function medianRun(runs) {
  const sorted = [...runs].sort((a, b) => a.total - b.total);
  return sorted[Math.floor(sorted.length / 2)];
}

// runOrder lists the modes to run, starting each round with a different one.
export function runOrder(modes, rounds) {
  const order = [];
  for (let round = 0; round < rounds; round++) {
    const first = round % modes.length;
    order.push(...modes.slice(first), ...modes.slice(0, first));
  }
  return order;
}

// versusRaw says how a total compares with the raw total.
export function versusRaw(rawTotal, total) {
  const faster = rawTotal >= total;
  const times = faster ? rawTotal / total : total / rawTotal;
  const text = times < 10 ? times.toFixed(1) : String(Math.round(times));
  if (text === '1.0') return 'about the same as raw';
  return `${text}× ${faster ? 'faster' : 'slower'} than raw`;
}
