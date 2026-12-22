import { afterEach, expect, it, vi } from 'vitest';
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
