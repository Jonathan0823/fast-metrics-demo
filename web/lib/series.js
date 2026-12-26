// breakGaps returns [times, values] for uPlot, which breaks a line at a null.
//
// The API leaves missing readings out. In raw and daily mode every other reading
// is there, so two points more than 1.5 intervals apart mean a gap.
//
// LTTB points are unevenly spaced on purpose: a long distance between two of them
// does not show that anything is missing. So no breaks are added in the lttb,
// stream and packed modes, and a real gap is drawn as a straight line.
export function breakGaps(times, values, interval, mode) {
  if (mode === 'lttb' || mode === 'stream' || mode === 'packed') return [times, values];
  const xs = [];
  const ys = [];
  for (let i = 0; i < times.length; i++) {
    if (i > 0 && times[i] - times[i - 1] > 1.5 * interval) {
      xs.push((times[i - 1] + times[i]) / 2);
      ys.push(null);
    }
    xs.push(times[i]);
    ys.push(values[i]);
  }
  return [xs, ys];
}
