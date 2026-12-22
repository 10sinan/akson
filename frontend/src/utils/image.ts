/**
 * Splits a Docker image reference into name and tag.
 * A colon before the last "/" is the registry port (localhost:5000/app:1.0), not the tag.
 */
export function splitImage(ref: string): { image: string; tag: string } {
  const colon = ref.indexOf(':', ref.lastIndexOf('/') + 1);
  if (colon === -1) return { image: ref, tag: 'latest' };
  return { image: ref.slice(0, colon), tag: ref.slice(colon + 1) };
}
