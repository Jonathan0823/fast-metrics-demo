export const METRICS = {
  cpu: { label: 'CPU', unit: '%' },
  memory: { label: 'Memory', unit: '%' },
  response_ms: { label: 'Response time', unit: 'ms' },
};

const MONTHS = ['Jan', 'Feb', 'Mar', 'Apr', 'May', 'Jun', 'Jul', 'Aug', 'Sep', 'Oct', 'Nov', 'Dec'];

export const formatCount = (n) => n.toLocaleString('en-US');

export const formatMS = (ms) => `${ms.toLocaleString('en-US', { minimumFractionDigits: 1, maximumFractionDigits: 1 })} ms`;

export function formatBytes(bytes) {
  if (bytes < 1000) return `${bytes} B`;
  if (bytes < 1e6) return `${(bytes / 1000).toFixed(1)} kB`;
  return `${(bytes / 1e6).toFixed(2)} MB`;
}

const pad = (n) => String(n).padStart(2, '0');

// Times are unix seconds, shown in UTC.
const day = (date) => `${date.getUTCDate()} ${MONTHS[date.getUTCMonth()]}`;
const clock = (date) => `${pad(date.getUTCHours())}:${pad(date.getUTCMinutes())}`;

export function formatTime(seconds) {
  const date = new Date(seconds * 1000);
  return `${day(date)} ${date.getUTCFullYear()}, ${clock(date)}:${pad(date.getUTCSeconds())} UTC`;
}

// formatTick labels the time axis; step is the seconds between two ticks.
export function formatTick(seconds, step) {
  const date = new Date(seconds * 1000);
  if (step >= 86400 || seconds % 86400 === 0) return day(date);
  return step >= 60 ? clock(date) : `${clock(date)}:${pad(date.getUTCSeconds())}`;
}
