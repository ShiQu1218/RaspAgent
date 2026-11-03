/** A labeled progress bar using the same track and fill as Gauge. */
export function Progress({ label, percent }: { label: string; percent: number }) {
  const value = Math.min(100, Math.max(0, percent));
  return <div className="gauge-track" role="progressbar" aria-label={label} aria-valuenow={value} aria-valuemin={0} aria-valuemax={100}>
    <div className="gauge-fill" style={{ transform: `scaleX(${value / 100})` }} />
  </div>;
}
