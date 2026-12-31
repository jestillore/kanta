/** Lowest and highest random score. */
export const MIN_SCORE = 85;
export const MAX_SCORE = 100;

/** A random whole score from 85 to 100. It doesn't listen to the singing: it's for fun. */
export function randomScore(random: () => number = Math.random): number {
  return MIN_SCORE + Math.floor(random() * (MAX_SCORE - MIN_SCORE + 1));
}
