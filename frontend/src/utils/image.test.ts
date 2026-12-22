import { describe, expect, it } from 'vitest';
import { splitImage } from './image';

describe('splitImage', () => {
  it.each([
    ['nginx', 'nginx', 'latest'],
    ['nginx:alpine', 'nginx', 'alpine'],
    ['ghcr.io/me/app:1.0', 'ghcr.io/me/app', '1.0'],
    ['localhost:5000/app:1.0', 'localhost:5000/app', '1.0'],
    ['localhost:5000/app', 'localhost:5000/app', 'latest'],
    ['localhost:5000/team/app:1.0', 'localhost:5000/team/app', '1.0'],
    ['nginx:1.2@sha256:abc', 'nginx', '1.2@sha256:abc'],
    ['sha256:abc', 'sha256', 'abc'],
  ])('%s -> %s + %s', (ref, image, tag) => {
    expect(splitImage(ref)).toEqual({ image, tag });
  });
});
