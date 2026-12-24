import { afterEach, expect, it, vi } from 'vitest';
import { cleanup, render, screen } from '@testing-library/react';
import { StorageView } from './StorageView';

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

const stub = (body: unknown, status = 200) => {
  const fetchMock = vi.fn(async () => new Response(JSON.stringify(body), { status }));
  vi.stubGlobal('fetch', fetchMock);
  return fetchMock;
};

it('lists saved folders and marks deleted apps and detached folders', async () => {
  stub([
    { volume: 'akson-blog-1', app: 'blog', path: '/app/data', app_exists: true, attached: true },
    { volume: 'akson-eski-1', app: 'eski', path: '/veri', app_exists: false, attached: false },
    { volume: 'akson-blog-2', app: 'blog', path: '/yeni', app_exists: true, attached: false },
  ]);
  render(<StorageView isLiveBackend />);
  expect(await screen.findAllByText('blog')).toHaveLength(2);
  expect(screen.getAllByText(/uygulamadan ayrıldı/)).toHaveLength(1);
  expect(screen.getAllByText(/Uygulama silinmiş/)).toHaveLength(1);
});

it('shows the reason when the list cannot be read', async () => {
  stub({ error: 'docker is down' }, 500);
  render(<StorageView isLiveBackend />);
  expect(await screen.findByText(/docker is down/)).toBeTruthy();
});

it('does not call the backend in demo mode', () => {
  const fetchMock = stub([]);
  render(<StorageView isLiveBackend={false} />);
  expect(screen.getByText(/Demo modu/)).toBeTruthy();
  expect(fetchMock).not.toHaveBeenCalled();
});
