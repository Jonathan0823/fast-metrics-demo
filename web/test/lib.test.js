import assert from 'node:assert/strict';
import { test } from 'node:test';
import { formatBytes, formatTick, formatTime } from '../lib/format.js';
import { apiURL, checkDates, presetDates, presets, readSelection, writeSelection } from '../lib/range.js';
import { breakGaps } from '../lib/series.js';
import { medianRun, roundParts, runOrder, splitLoad, versusRaw, partsOf } from '../lib/timing.js';

test('breakGaps breaks the line only where a reading is missing', () => {
  const times = [0, 5, 10, 25, 30];
  const values = [1, 2, 3, 4, 5];
  assert.deepEqual(breakGaps(times, values, 5, 'raw'), [[0, 5, 10, 17.5, 25, 30], [1, 2, 3, null, 4, 5]]);
  assert.deepEqual(breakGaps(times, values, 5, 'daily'), breakGaps(times, values, 5, 'raw'));
  assert.deepEqual(breakGaps([0, 7.5], [1, 2], 5, 'raw'), [[0, 7.5], [1, 2]]);
  assert.deepEqual(breakGaps(times, values, 5, 'lttb'), [times, values]);
  assert.deepEqual(breakGaps(times, values, 5, 'stream'), [times, values]);
  assert.deepEqual(breakGaps(times, values, 5, 'packed'), [times, values]);
  assert.deepEqual(breakGaps(times, values, 5, 'timescale'), [times, values]);
  assert.deepEqual(breakGaps([], [], 5, 'raw'), [[], []]);
});

test('the parts of a load add up to the total, also after rounding', () => {
  const run = splitLoad({ start: 100, parsed: 150.26, painted: 170.39 }, { query_ms: 20.04, process_ms: 1.04 });
  assert.ok(Math.abs(run.database + run.lttb + run.transfer + run.draw - run.total) < 1e-9);
  const shown = roundParts({ database: 0.06, lttb: 0.06, transfer: 0.06, draw: 0.06 });
  const sum = shown.database + shown.lttb + shown.transfer + shown.draw;
  assert.equal(shown.total, 0.2);
  assert.ok(Math.abs(sum - shown.total) < 1e-9);
});

test('medianRun keeps the middle run whole', () => {
  const runs = [9, 1, 5, 7, 3].map((total) => ({ total, id: total }));
  assert.equal(medianRun(runs).id, 5);
  assert.equal(runs[0].total, 9, 'the input is not sorted in place');
});

test('runOrder rotates which mode goes first', () => {
  assert.deepEqual(runOrder(['a', 'b', 'c'], 4).join(''), 'abcbcacababc');
});

test('versusRaw', () => {
  assert.equal(versusRaw(100, 25), '4.0× faster than raw');
  assert.equal(versusRaw(1000, 50), '20× faster than raw');
  assert.equal(versusRaw(100, 200), '2.0× slower than raw');
  assert.equal(versusRaw(100, 101), 'about the same as raw');
});

const dataset = (days) => ({
  start: '2026-11-24T00:00:00Z',
  end: new Date(Date.parse('2026-11-24T00:00:00Z') + days * 86400000).toISOString(),
});
const values = (days) => presets(dataset(days)).map((p) => p.value);

test('presets fit the dataset, and "All" is never a duplicate', () => {
  assert.deepEqual(values(7), ['1', '7']);
  assert.deepEqual(values(10), ['1', '7', 'all']);
  assert.deepEqual(values(90), ['1', '7', '30', '90']);
  assert.deepEqual(presetDates('1', dataset(7)), { from: '2026-11-30', to: '2026-11-30' });
  assert.deepEqual(presetDates('7', dataset(7)), { from: '2026-11-24', to: '2026-11-30' });
});

test('checkDates', () => {
  assert.equal(checkDates('2026-11-24', '2026-11-30', dataset(7)), '');
  assert.match(checkDates('2026-11-25', '2026-11-24', dataset(7)), /after/);
  assert.match(checkDates('2026-11-23', '2026-11-24', dataset(7)), /data from/);
  assert.match(checkDates('', '2026-11-24', dataset(7)), /both/);
});

test('the selection survives a trip through the URL', () => {
  const servers = [{ id: 1 }, { id: 2 }];
  const defaults = readSelection('?server=9&metric=disk&range=90&from=x', servers, dataset(7));
  assert.deepEqual(defaults, { server: '1', metric: 'cpu', mode: 'raw', range: '7', from: '2026-11-24', to: '2026-11-30' });
  const custom = { server: '2', metric: 'memory', mode: 'lttb', range: 'custom', from: '2026-11-25', to: '2026-11-26' };
  assert.deepEqual(readSelection(writeSelection(custom), servers, dataset(7)), custom);
  for (const mode of ['raw', 'daily', 'stream', 'packed', 'timescale']) {
    const other = { ...custom, mode };
    assert.deepEqual(readSelection(writeSelection(other), servers, dataset(7)), other);
  }
  const url = new URL(apiURL(custom, 'daily'), 'http://x');
  assert.equal(url.searchParams.get('to'), '2026-11-27T00:00:00Z');
  assert.equal(url.searchParams.get('mode'), 'daily');
});

test('formatting is in UTC', () => {
  const t = Date.parse('2026-11-24T13:05:09Z') / 1000;
  assert.equal(formatTime(t), '24 Nov 2026, 13:05:09 UTC');
  assert.equal(formatTick(t, 3600), '13:05');
  assert.equal(formatTick(t, 86400), '24 Nov');
  assert.equal(formatBytes(2500000), '2.50 MB');
});

test('partsOf counts LTTB with the database in the modes that stream', () => {
  const labels = (mode) => partsOf(mode).map((part) => part.label);
  assert.deepEqual(labels('lttb'), ['Database', 'LTTB', 'Server, download and parsing', 'Drawing']);
  assert.deepEqual(labels('stream'), ['Database and LTTB', 'Server, download and parsing', 'Drawing']);
  assert.deepEqual(labels('packed'), labels('stream'));
});
