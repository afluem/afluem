/** A number in [0, 1) that depends only on the seed, so a bucket keeps its value across reloads. */
export function noise(seed: number): number {
  let t = (seed ^ 0x9e3779b9) >>> 0;
  t = Math.imul(t ^ (t >>> 16), 0x21f0aaad);
  t = Math.imul(t ^ (t >>> 15), 0x735a2d97);
  return ((t ^ (t >>> 15)) >>> 0) / 4294967296;
}

export function hashText(text: string) {
  let h = 0;
  for (let k = 0; k < text.length; k += 1) h = (Math.imul(h, 31) + text.charCodeAt(k)) | 0;
  return h >>> 0;
}
