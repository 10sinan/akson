import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { cleanup, render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { App } from './App';
import type { ApiContainer } from './api/client';

// jsdom has no WebGL.
vi.mock('./components/three/ClusterScene3D', () => ({ default: () => null }));

const shop: ApiContainer = {
  id: '0123456789abcdef',
  name: 'shop-api',
  image: 'shop:1',
  state: 'running',
  status: 'Up 2 hours',
  created: 0,
  ports: [],
  labels: { 'akson.managed': 'true' },
};

const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status });

/** Fake backend. `docker` is the /health value; a failing delete answers 500. */
function stubBackend({ docker = 'ok', deleteFails = false } = {}) {
  const fetchMock = vi.fn(async (url: string, init?: RequestInit) => {
    if (url === '/health') return json({ status: 'ok', docker, db: 'ok', time: '' });
    if (url === '/api/v1/containers/') return json([shop]);
    if (init?.method === 'DELETE') {
      return deleteFails ? json({ error: 'container is locked' }, 500) : json({ status: 'ok', message: '' });
    }
    return json({ error: 'not found' }, 404);
  });
  vi.stubGlobal('fetch', fetchMock);
  return { deleteCalls: () => fetchMock.mock.calls.filter(([, init]) => init?.method === 'DELETE') };
}

const card = (name: string) => screen.findByRole('button', { name: new RegExp(`^${name} servis düğümü`) });
const queryCard = (name: string) => screen.queryByRole('button', { name: new RegExp(`^${name} servis düğümü`) });

beforeEach(() => {
  vi.stubGlobal('scrollTo', vi.fn());
  // jsdom has no EventSource; the detail panel opens live streams for a running container.
  vi.stubGlobal(
    'EventSource',
    class {
      close() {}
    },
  );
});

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

describe('demo mode', () => {
  it('shows sample containers when the backend is unreachable', async () => {
    vi.stubGlobal('fetch', vi.fn().mockRejectedValue(new TypeError('Failed to fetch')));
    render(<App />);
    expect(await screen.findByText(/Demo modu: backend bağlı değil/)).toBeTruthy();
    expect(await card('redis')).toBeTruthy();
  });

  it('shows sample containers when Docker is down', async () => {
    stubBackend({ docker: 'unavailable' });
    render(<App />);
    expect(await screen.findByText(/Demo modu: Docker çalışmıyor/)).toBeTruthy();
    expect(await card('redis')).toBeTruthy();
    expect(queryCard('shop-api')).toBeNull();
  });
});

describe('live mode', () => {
  it('shows the real containers without the demo notice', async () => {
    stubBackend();
    render(<App />);
    expect(await card('shop-api')).toBeTruthy();
    expect(screen.queryByText(/Demo modu:/)).toBeNull();
    expect(queryCard('redis')).toBeNull();
  });

  async function clickDelete(confirmed: boolean) {
    const confirm = vi.fn(() => confirmed);
    vi.stubGlobal('confirm', confirm);
    const user = userEvent.setup();
    render(<App />);
    await user.click(await card('shop-api'));
    await user.click(await screen.findByTitle('Konteyneri Sil'));
    expect(confirm).toHaveBeenCalledOnce();
  }

  it('does not delete when the user cancels', async () => {
    const backend = stubBackend();
    await clickDelete(false);
    expect(backend.deleteCalls()).toHaveLength(0);
    expect(queryCard('shop-api')).toBeTruthy();
  });

  it('deletes the container after confirmation', async () => {
    const backend = stubBackend();
    await clickDelete(true);
    await waitFor(() => expect(queryCard('shop-api')).toBeNull());
    expect(backend.deleteCalls().map(([url]) => url)).toEqual(['/api/v1/containers/0123456789ab']);
  });

  it('keeps the card and shows the reason when deleting fails', async () => {
    const backend = stubBackend({ deleteFails: true });
    await clickDelete(true);
    expect(await screen.findByText('container is locked')).toBeTruthy();
    expect(backend.deleteCalls()).toHaveLength(1);
    expect(queryCard('shop-api')).toBeTruthy();
  });
});
