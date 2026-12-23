export interface ChartPoint {
  x: number;
  y: number;
}

const f1 = (n: number) => n.toFixed(1);

/** Fritsch-Carlson monotone cubic Hermite spline SVG path (`M ... C ...`). */
export function buildMonotonePath(pts: readonly ChartPoint[]): string {
  const n = pts.length;
  if (n === 0) return '';
  if (n === 1) return `M ${f1(pts[0]!.x)} ${f1(pts[0]!.y)}`;
  if (n === 2) return `M ${f1(pts[0]!.x)} ${f1(pts[0]!.y)} L ${f1(pts[1]!.x)} ${f1(pts[1]!.y)}`;

  const dx = Array.from({ length: n - 1 }, (_, i) => pts[i + 1]!.x - pts[i]!.x);
  const slope = dx.map((d, i) => (d !== 0 ? (pts[i + 1]!.y - pts[i]!.y) / d : 0));
  const m = Array.from({ length: n }, (_, i) => {
    if (i === 0) return slope[0]!;
    if (i === n - 1) return slope[n - 2]!;
    const [s0, s1] = [slope[i - 1]!, slope[i]!];
    if (s0 * s1 <= 0) return 0;
    const [w1, w2] = [2 * dx[i]! + dx[i - 1]!, dx[i]! + 2 * dx[i - 1]!];
    return (w1 + w2) / (w1 / s0 + w2 / s1);
  });

  let d = `M ${f1(pts[0]!.x)} ${f1(pts[0]!.y)}`;
  for (let i = 0; i < n - 1; i++) {
    const [p0, p1, h] = [pts[i]!, pts[i + 1]!, dx[i]! / 3];
    d += ` C ${f1(p0.x + h)} ${f1(p0.y + m[i]! * h)}, ${f1(p1.x - h)} ${f1(p1.y - m[i + 1]! * h)}, ${f1(p1.x)} ${f1(p1.y)}`;
  }
  return d;
}
