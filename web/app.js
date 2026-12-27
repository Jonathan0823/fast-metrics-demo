// The page: controls, loading, timings and "Compare all".
import { drawChart, removeChart } from './chart.js';
import { METRICS, formatBytes, formatCount, formatMS } from './lib/format.js';
import { apiURL, checkDates, dataDates, presetDates, presets, readSelection, writeSelection } from './lib/range.js';
import { breakGaps } from './lib/series.js';
import { PARTS, medianRun, partsOf, roundParts, runOrder, splitLoad, versusRaw } from './lib/timing.js';

const MODES = { raw: 'Raw rows', daily: 'Daily arrays', lttb: 'Daily arrays + LTTB', stream: '+ Streaming', packed: '+ Packed bytes', timescale: 'TimescaleDB + LTTB' };
const ROUNDS = 5;

// The two comparisons: the main modes, and the same readings in other tables.
// Each compares its modes with its first one. prefix is for the element ids.
const MAIN = { prefix: '', modes: { ...MODES } };
const TABLES = {
  prefix: 'tables-',
  modes: {
    raw_lttb: 'Raw rows',
    by_day: 'Partitioned by day',
    by_server: 'Partitioned by server',
    timescale: 'TimescaleDB',
    lttb: 'Daily arrays',
  },
};

// Peak memory of the API in MB with 10 users, 30 days: the results in the
// README, from cmd/resources. A live number would mislead, because Go keeps
// memory from earlier loads.
const MEMORY_MB = { raw: 574.7, daily: 559.0, lttb: 247.6, stream: 30.1, packed: 25.9, timescale: 268.2 };

const $ = (id) => document.getElementById(id);

let info; // the reply of /api/info
let selection; // server, metric, mode, range, from, to
let controller = new AbortController(); // cancels the work in progress

// startWork cancels whatever is running and returns the signal for new work.
function startWork() {
  controller.abort();
  controller = new AbortController();
  return controller.signal;
}

// request fetches a URL and returns the reply as text.
async function request(url, signal) {
  let response;
  let text;
  try {
    response = await fetch(url, { signal, cache: 'no-store' });
    text = await response.text();
  } catch (error) {
    if (signal.aborted) throw error;
    throw new Error('Cannot reach the API. Check that "go run ./cmd/api" is running.');
  }
  if (!response.ok) {
    let message = `The API answered with status ${response.status}.`;
    try {
      message = JSON.parse(text).error ?? message;
    } catch { /* not JSON: keep the status */ }
    throw new Error(message.charAt(0).toUpperCase() + message.slice(1));
  }
  return text;
}

// painted resolves after the browser has put the latest changes on screen:
// the next animation frame, then one task later.
const painted = () => new Promise((resolve) => requestAnimationFrame(() => setTimeout(resolve)));

// loadAndDraw loads one mode, draws it and times it.
async function loadAndDraw(mode, signal) {
  const url = apiURL(selection, mode);
  // A hidden tab does not paint, so a time measured there would be wrong.
  let hidden = document.hidden;
  const noteHidden = () => { hidden ||= document.hidden; };
  document.addEventListener('visibilitychange', noteHidden);
  try {
    performance.clearResourceTimings(); // the browser keeps only a limited number
    const start = performance.now();
    const text = await request(url, signal);
    const reply = JSON.parse(text);
    const parsed = performance.now();

    const data = breakGaps(reply.times, reply.values, info.dataset.interval_seconds, mode);
    if (reply.times.length > 0) drawChart($('chart'), data, selection.metric);
    else removeChart();
    await painted();
    const end = performance.now();
    signal.throwIfAborted();

    // Resource Timing knows how many bytes the body had.
    const entry = performance.getEntriesByName(new URL(url, location.href).href).at(-1);
    return {
      ...splitLoad({ start, parsed, painted: end }, reply.stats),
      mode,
      stats: reply.stats,
      bytes: entry?.encodedBodySize,
      hidden,
    };
  } finally {
    document.removeEventListener('visibilitychange', noteHidden);
  }
}

function element(tag, text, className) {
  const node = document.createElement(tag);
  if (text !== undefined) node.textContent = text;
  if (className) node.className = className;
  return node;
}

// partList shows each timing part with its colour and name.
function partList(times, keys) {
  return keys.map(({ key, label }) => {
    const item = element('div', undefined, `part ${key}`);
    item.append(element('dt', label), element('dd', times ? formatMS(times[key]) : '–'));
    return item;
  });
}

// The same units as PostgreSQL's pg_size_pretty, which the README uses.
const formatStorage = (bytes) => `${formatCount(Math.round(bytes / 1024 ** 2))} MB`;
const formatMemory = (mode) => `${Math.round(MEMORY_MB[mode])} MB`;

function showTimings(run) {
  const times = run && !run.hidden ? roundParts(run) : null;
  const items = partList(times, [...(run ? partsOf(run.mode) : PARTS), { key: 'total', label: 'Total' }]);
  const facts = [
    ['Rows read', run && formatCount(run.stats.rows_read)],
    ['Points sent', run && formatCount(run.stats.points_sent)],
    ['Download size', run && (run.bytes === undefined ? 'not reported' : formatBytes(run.bytes))],
  ];
  // The saved test loaded 30 days, so it says nothing about other ranges.
  if (selection?.range === '30') facts.push(['Saved memory test, 10 users', formatMemory(run?.mode ?? selection.mode)]);
  const factItems = facts.map(([label, value]) => {
    const item = element('div');
    item.append(element('dt', label), element('dd', value ?? '–'));
    return item;
  });
  $('timings').replaceChildren(...items);
  $('facts').replaceChildren(...factItems);
}

// load shows the selected mode.
async function load() {
  const signal = startWork();
  $('chart-status').textContent = 'Loading…';
  $('chart').setAttribute('aria-busy', 'true');
  try {
    const run = await loadAndDraw(selection.mode, signal);
    showTimings(run);
    if (run.stats.points_sent === 0) $('chart-status').textContent = 'No readings in this range.';
    else if (run.hidden) $('chart-status').textContent = 'Loaded. Not timed, because the tab was hidden.';
    else $('chart-status').textContent = `Loaded in ${formatMS(roundParts(run).total)}.`;
  } catch (error) {
    if (signal.aborted) return; // newer work has taken over
    removeChart();
    showTimings(null);
    $('chart-status').textContent = error.message;
  }
  $('chart').removeAttribute('aria-busy');
}

// showResults draws one row per mode: a stacked bar and the numbers behind it.
// medians is empty before a comparison.
function showResults({ prefix, modes }, medians) {
  const [base] = Object.keys(modes);
  const longest = medians && Math.max(...Object.values(medians).map((run) => run.total));
  const rows = Object.entries(modes).map(([mode, name]) => {
    const row = element('li');
    const bar = element('div', undefined, 'bar');
    bar.setAttribute('aria-hidden', 'true'); // the numbers below say the same
    const times = medians && roundParts(medians[mode]);
    let total = 'not measured';
    if (times) {
      total = formatMS(times.total);
      if (mode !== base) total += `, ${versusRaw(medians[base].total, medians[mode].total)}`;
      for (const { key } of PARTS) {
        const segment = element('span', undefined, key);
        segment.style.width = `${(100 * times[key]) / longest}%`;
        bar.append(segment);
      }
    }
    const numbers = element('dl', undefined, 'parts');
    if (times) numbers.append(...partList(times, partsOf(mode)));
    if (prefix === TABLES.prefix) {
      const item = element('div');
      item.append(element('dt', 'Storage'), element('dd', formatStorage(info.storage[mode])));
      numbers.append(item);
    }
    row.append(element('span', name, 'name'), element('span', total, 'total'), bar, numbers);
    return row;
  });
  $(`${prefix}results`).replaceChildren(...rows);
}

// showMemory draws the saved memory results, one bar per mode.
function showMemory() {
  const most = Math.max(...Object.values(MEMORY_MB));
  $('memory').replaceChildren(...Object.entries(MODES).map(([mode, name]) => {
    const row = element('li');
    const bar = element('div', undefined, 'bar');
    bar.setAttribute('aria-hidden', 'true'); // the number says the same
    const segment = element('span', undefined, 'memory');
    segment.style.width = `${(100 * MEMORY_MB[mode]) / most}%`;
    bar.append(segment);
    row.append(element('span', name, 'name'), element('span', formatMemory(mode), 'total'), bar);
    return row;
  }));
}

// setComparing locks the controls while a comparison runs.
function setComparing(comparing, { prefix }) {
  $('controls').disabled = comparing;
  $('modes').disabled = comparing;
  $('compare').disabled = comparing;
  $('tables-compare').disabled = comparing;
  $('retry').disabled = comparing;
  $(`${prefix}cancel`).hidden = !comparing;
}

const statusOf = ({ prefix }) => $(prefix ? `${prefix}status` : 'compare-status');

// compareAll runs the modes one at a time, never in parallel: first one
// unmeasured warm-up each, then ROUNDS measured rounds.
async function compareAll(comparison) {
  const signal = startWork();
  const { prefix } = comparison;
  const modes = Object.keys(comparison.modes);
  const order = [...modes, ...runOrder(modes, ROUNDS)];
  const runs = Object.fromEntries(modes.map((mode) => [mode, []]));
  const status = statusOf(comparison);
  setComparing(true, comparison);
  $(`${prefix}cancel`).focus();
  showResults(comparison, null);
  $('chart-status').textContent = 'Comparing. The chart shows each run.';
  try {
    for (const [i, mode] of order.entries()) {
      const warmUp = i < modes.length;
      status.textContent = `Run ${i + 1} of ${order.length}: ${comparison.modes[mode]}${warmUp ? ' (warm-up)' : ''}`;
      const run = await loadAndDraw(mode, signal);
      if (run.stats.points_sent === 0) throw new Error('There are no readings in this range.');
      if (run.hidden) throw new Error('The tab was hidden. Keep it visible while comparing.');
      if (!warmUp) runs[mode].push(run);
    }
    showResults(comparison, Object.fromEntries(modes.map((mode) => [mode, medianRun(runs[mode])])));
    status.textContent = `Done. ${ROUNDS} measured runs per mode, after one warm-up each. Each bar is the run with the median total.`;
  } catch (error) {
    status.textContent = signal.aborted ? 'Cancelled. No results.' : `Stopped. ${error.message}`;
  }
  setComparing(false, comparison);
  $(`${prefix}compare`).focus();
  load(); // show the selected mode again
}

// showSelection puts the selection into the controls and the URL.
function showSelection() {
  $('server').value = selection.server;
  $('metric').value = selection.metric;
  $('from').value = selection.from;
  $('to').value = selection.to;
  for (const button of $('ranges').children) {
    button.setAttribute('aria-pressed', String(button.value === selection.range));
  }
  document.querySelector(`input[name="mode"][value="${selection.mode}"]`).checked = true;
  history.replaceState(null, '', writeSelection(selection));
}

// comparisons are the ones the page shows.
const comparisons = () => ($('tables').hidden ? [MAIN] : [MAIN, TABLES]);

// change applies a new selection. Old comparison results no longer match when
// the data they were measured on changes.
function change(next, { newData = true } = {}) {
  selection = { ...selection, ...next };
  showSelection();
  if (newData) {
    for (const comparison of comparisons()) {
      showResults(comparison, null);
      statusOf(comparison).textContent = 'Not compared yet for this selection.';
    }
  }
  load();
}

function changeDates() {
  const from = $('from').value;
  const to = $('to').value;
  const problem = checkDates(from, to, info.dataset);
  $('date-error').textContent = problem;
  if (!problem) change({ range: 'custom', from, to });
}

function setUpControls() {
  $('server').replaceChildren(...info.servers.map((s) => new Option(s.name, s.id)));
  $('metric').replaceChildren(...Object.entries(METRICS).map(
    ([key, { label, unit }]) => new Option(`${label} (${unit})`, key),
  ));
  $('ranges').replaceChildren(...presets(info.dataset).map(({ value, label }) => {
    const button = element('button', label);
    button.type = 'button';
    button.value = value;
    button.addEventListener('click', () => {
      $('date-error').textContent = '';
      change({ range: value, ...presetDates(value, info.dataset) });
    });
    return button;
  }));
  const { first, last } = dataDates(info.dataset);
  for (const input of [$('from'), $('to')]) {
    input.min = first;
    input.max = last;
    input.addEventListener('change', changeDates);
  }
  $('server').addEventListener('change', (e) => change({ server: e.target.value }));
  $('metric').addEventListener('change', (e) => change({ metric: e.target.value }));
  $('modes').addEventListener('change', (e) => change({ mode: e.target.value }, { newData: false }));
  for (const comparison of comparisons()) {
    $(`${comparison.prefix}compare`).addEventListener('click', () => compareAll(comparison));
    $(`${comparison.prefix}cancel`).addEventListener('click', () => controller.abort());
    showResults(comparison, null);
    statusOf(comparison).textContent = 'Not compared yet.';
  }
}

// start loads the dataset description, then the chart. "Try again" repeats it.
async function start() {
  const signal = startWork();
  $('retry').hidden = true;
  $('chart-status').textContent = 'Loading…';
  try {
    info = JSON.parse(await request('/api/info', signal));
  } catch (error) {
    $('chart-status').textContent = error.message;
    $('retry').hidden = false;
    return;
  }
  // The extra tables are optional: leave out what was not built.
  if (!('timescale' in info.storage)) {
    delete MAIN.modes.timescale;
    delete TABLES.modes.timescale;
    $('timescale-mode').hidden = true;
  }
  $('tables').hidden = !('by_day' in info.storage);
  setUpControls();
  selection = readSelection(location.search, info.servers, info.dataset);
  if (!(selection.mode in MAIN.modes)) selection.mode = 'raw';
  $('controls').disabled = false;
  $('modes').disabled = false;
  $('compare').disabled = false;
  $('tables-compare').disabled = false;
  showSelection();
  load();
}

$('retry').addEventListener('click', start);
showResults(MAIN, null);
showTimings(null);
showMemory();
start();
