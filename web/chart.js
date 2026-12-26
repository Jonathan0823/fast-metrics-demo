// The one uPlot chart. uPlot is loaded by a plain script tag in index.html.
import { METRICS, formatTick, formatTime } from './lib/format.js';

let plot = null;

// Colours come from style.css, so they follow light and dark mode.
const css = (name) => () => getComputedStyle(document.documentElement).getPropertyValue(name).trim();

const size = (element) => ({
  width: element.clientWidth,
  height: Math.round(Math.min(280, Math.max(200, window.innerHeight * 0.28))),
});

export function removeChart() {
  plot?.destroy();
  plot = null;
}

export function drawChart(element, data, metric) {
  removeChart();
  const { label, unit } = METRICS[metric];
  const axis = { stroke: css('--muted'), grid: { stroke: css('--line'), width: 1 }, ticks: { stroke: css('--line') } };
  plot = new uPlot({
    ...size(element),
    tzDate: (seconds) => uPlot.tzDate(new Date(seconds * 1000), 'Etc/UTC'),
    cursor: { y: false },
    series: [
      { label: 'Time', value: (u, t) => (t == null ? 'point at the chart' : formatTime(t)) },
      { label, stroke: css('--series'), width: 1, value: (u, v) => (v == null ? 'no value' : `${v.toFixed(1)} ${unit}`) },
    ],
    axes: [
      { ...axis, label: 'Time (UTC)', size: 32, labelSize: 20, values: (u, ticks, i, space, step) => ticks.map((t) => formatTick(t, step)) },
      { ...axis, label: `${label} (${unit})`, size: 56 },
    ],
  }, data, element);
}

new ResizeObserver(([entry]) => {
  if (plot && entry.contentRect.width !== plot.width) plot.setSize(size(entry.target));
}).observe(document.getElementById('chart'));

matchMedia('(prefers-color-scheme: dark)').addEventListener('change', () => plot?.redraw(false, true));
