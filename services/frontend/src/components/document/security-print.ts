// Guilloche line work, like the engraved patterns on passports. Fixed precision keeps
// the server and browser output identical.

function trace(points: number, at: (t: number) => [number, number]): string {
  let d = '';
  for (let i = 0; i <= points; i++) {
    const [x, y] = at(i / points);
    d += `${i === 0 ? 'M' : 'L'}${x.toFixed(1)} ${y.toFixed(1)}`;
  }
  return d;
}

/** A rosette in a 200x200 box: wavy rings woven through each other. */
function rosette(lobes: number): string {
  return [0, 0.25, 0.5, 0.75]
    .flatMap((phase) =>
      [84, 54, 30].map((radius) =>
        trace(150, (t) => {
          const a = t * 2 * Math.PI;
          const r = radius + radius * 0.17 * Math.cos(lobes * a + phase * 2 * Math.PI);
          return [100 + r * Math.cos(a), 100 + r * Math.sin(a)];
        }),
      ),
    )
    .join('');
}

/** A band of interleaved waves in a 400x80 box. */
const waves = Array.from({ length: 9 }, (_, line) =>
  trace(50, (t) => [t * 400, 40 + (24 - line * 2) * Math.sin(t * 4 * Math.PI + line * 0.42) + (line - 4) * 6]),
).join('');

export const ROSETTES = [rosette(9), rosette(12), rosette(7)];
export const WAVES = waves;
