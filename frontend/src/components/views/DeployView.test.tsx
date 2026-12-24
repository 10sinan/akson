import { afterEach, describe, expect, it, vi } from 'vitest';
import { cleanup, render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { DeployView } from './DeployView';

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

it.each([
  ['localhost:5000/app:1.0', 'app'],
  ['localhost:5000/app', 'app'],
  ['redis:7', 'redis'],
])('names the app after the image: %s -> %s', async (image, name) => {
  const fetchMock = vi.fn(async (_url: string, _init?: RequestInit) => new Response(''));
  vi.stubGlobal('fetch', fetchMock);
  const user = userEvent.setup();
  render(<DeployView isLiveBackend onDeploySuccess={() => {}} onNavigateDashboard={() => {}} />);

  await user.click(screen.getByRole('button', { name: 'Hazır şablon' }));
  const input = screen.getByLabelText('Docker imajı');
  await user.clear(input);
  await user.type(input, image);
  await user.click(screen.getByRole('button', { name: /Dağıt/ }));

  await waitFor(() => expect(fetchMock).toHaveBeenCalled());
  const [url, init] = fetchMock.mock.calls[0];
  expect(url).toBe('/api/v1/deployments/stream');
  expect(JSON.parse(String(init?.body))).toMatchObject({ name, image });
});

/** Fake backend with one saved folder; returns the deploy request that was sent. */
async function deployNginx(path: string, existingApps: string[]) {
  const fetchMock = vi.fn(async (url: string, _init?: RequestInit) =>
    url === '/api/v1/saved-folders'
      ? new Response(JSON.stringify([{ volume: 'v', app: 'web-frontend', path: '/veri', app_exists: true, attached: true }]))
      : new Response(''),
  );
  vi.stubGlobal('fetch', fetchMock);
  const user = userEvent.setup();
  render(<DeployView isLiveBackend existingApps={existingApps} onDeploySuccess={() => {}} onNavigateDashboard={() => {}} />);
  await user.click(screen.getByRole('button', { name: 'Hazır şablon' }));
  await user.click(screen.getByRole('button', { name: 'Gelişmiş ayarlar' }));
  expect(await screen.findByText('/veri')).toBeTruthy();
  await user.click(screen.getByRole('button', { name: 'Saklanacak klasör ekle' }));
  if (path) await user.type(screen.getByLabelText('Saklanacak klasör 1'), path);
  const warned = screen.queryByRole('alert') !== null;
  await user.click(screen.getByRole('button', { name: 'Dağıt' }));
  const find = () => fetchMock.mock.calls.find(([url]) => url === '/api/v1/deployments/stream');
  await waitFor(() => expect(find()).toBeTruthy());
  return { warned, body: JSON.parse(String(find()?.[1]?.body)) };
}

describe('saved folders', () => {
  it('sends the folder and warns that an installed app loses its old files', async () => {
    const { warned, body } = await deployNginx(' /yeni ', ['web-frontend']);
    expect(warned).toBe(true);
    expect(body.persist_paths).toEqual(['/yeni']);
  });

  it('does not warn for a new app or for a folder already saved', async () => {
    expect((await deployNginx('/yeni', ['other'])).warned).toBe(false);
    cleanup();
    expect((await deployNginx('/veri/', ['web-frontend'])).warned).toBe(false);
  });

  it('sends nothing when the row is left empty', async () => {
    const { warned, body } = await deployNginx('', ['web-frontend']);
    expect(warned).toBe(false);
    expect(body).not.toHaveProperty('persist_paths');
  });

  it('does not carry the folder over to the next app', async () => {
    const fetchMock = vi.fn(async (url: string, _init?: RequestInit) =>
      url === '/api/v1/saved-folders'
        ? new Response('[]')
        : new Response(
            JSON.stringify({
              type: 'result',
              container: { id: 'abc', name: 'web-frontend', image: 'nginx:alpine', state: 'running', status: 'Up', created: 0, ports: [], labels: {} },
            }),
          ),
    );
    vi.stubGlobal('fetch', fetchMock);
    const sent = () =>
      fetchMock.mock.calls.filter(([url]) => url === '/api/v1/deployments/stream').map(([, init]) => JSON.parse(String(init?.body)));
    const user = userEvent.setup();
    render(<DeployView isLiveBackend onDeploySuccess={() => {}} onNavigateDashboard={() => {}} />);
    await user.click(screen.getByRole('button', { name: 'Hazır şablon' }));
    await user.click(screen.getByRole('button', { name: 'Gelişmiş ayarlar' }));
    await user.click(screen.getByRole('button', { name: 'Saklanacak klasör ekle' }));
    await user.type(screen.getByLabelText('Saklanacak klasör 1'), '/veri');
    await user.click(screen.getByRole('button', { name: 'Dağıt' }));
    await waitFor(() => expect(screen.queryByLabelText('Saklanacak klasör 1')).toBeNull());
    await user.click(await screen.findByRole('button', { name: 'Dağıt' }));
    await waitFor(() => expect(sent()).toHaveLength(2));
    expect(sent().map((b) => b.persist_paths)).toEqual([['/veri'], undefined]);
  });

  it('clears the folder when another template is picked', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => new Response('[]')));
    const user = userEvent.setup();
    render(<DeployView isLiveBackend onDeploySuccess={() => {}} onNavigateDashboard={() => {}} />);
    await user.click(screen.getByRole('button', { name: 'Hazır şablon' }));
    await user.click(screen.getByRole('button', { name: 'Gelişmiş ayarlar' }));
    await user.click(screen.getByRole('button', { name: 'Saklanacak klasör ekle' }));
    await user.type(screen.getByLabelText('Saklanacak klasör 1'), '/veri');
    await user.click(screen.getByRole('button', { name: /db-postgres/ }));
    expect(screen.queryByLabelText('Saklanacak klasör 1')).toBeNull();
  });

  it('keeps the folder in the form after a rollback', async () => {
    const container = { id: 'abc', name: 'web-frontend', image: 'nginx:alpine', state: 'running', status: 'Up', created: 0, ports: [], labels: {} };
    vi.stubGlobal('fetch', vi.fn(async (url: string) => {
      if (url === '/api/v1/saved-folders') return new Response('[]');
      if (url.endsWith('/versions')) return new Response(JSON.stringify({ app: 'web-frontend', current_id: 'b', versions: [{ id: 'a', can_rollback: true }] }));
      if (url.endsWith('/rollback')) return new Response(JSON.stringify({ type: 'result', container }));
      return new Response(JSON.stringify({ type: 'error', message: 'Application exited right after starting (exit code 1).' }));
    }));
    const user = userEvent.setup();
    render(<DeployView isLiveBackend onDeploySuccess={() => {}} onNavigateDashboard={() => {}} />);
    await user.click(screen.getByRole('button', { name: 'Hazır şablon' }));
    await user.click(screen.getByRole('button', { name: 'Gelişmiş ayarlar' }));
    await user.click(screen.getByRole('button', { name: 'Saklanacak klasör ekle' }));
    await user.type(screen.getByLabelText('Saklanacak klasör 1'), '/yeni');
    await user.click(screen.getByRole('button', { name: 'Dağıt' }));
    const back = await screen.findByRole('button', { name: /Son çalışan sürüme dön/ });
    await user.click(back);
    await waitFor(() => expect(screen.queryByText('Uygulama başladı ama hemen kapandı')).toBeNull());
    expect((screen.getByLabelText('Saklanacak klasör 1') as HTMLInputElement).value).toBe('/yeni');
  });
});
