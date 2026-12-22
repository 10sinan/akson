import { afterEach, describe, expect, it, vi } from 'vitest';
import { api, execSocketUrl, mapApiContainerToItem, type ApiContainer, type DeployEvent } from './client';

afterEach(() => {
  vi.unstubAllGlobals();
  localStorage.clear();
});

/** Response whose body arrives in exactly the given chunks. */
function streamResponse(chunks: Uint8Array[]): Response {
  return new Response(
    new ReadableStream<Uint8Array>({
      start(controller) {
        chunks.forEach((c) => controller.enqueue(c));
        controller.close();
      },
    }),
  );
}

async function readEvents(res: Response): Promise<DeployEvent[]> {
  vi.stubGlobal('fetch', vi.fn().mockResolvedValue(res));
  const events: DeployEvent[] = [];
  await api.deployStream({ name: 'web' }, (ev) => events.push(ev));
  return events;
}

const bytes = (text: string) => new TextEncoder().encode(text);

describe('deploy stream', () => {
  it('joins a line that arrives in pieces, even when a letter is cut in half', async () => {
    const data = bytes('{"type":"log","line":"başladı"}\n{"type":"log","line":"bitti"}\n');
    const middleOfS = bytes('{"type":"log","line":"ba').length + 1; // "ş" is two bytes
    const events = await readEvents(streamResponse([data.slice(0, middleOfS), data.slice(middleOfS)]));
    expect(events).toEqual([
      { type: 'log', line: 'başladı' },
      { type: 'log', line: 'bitti' },
    ]);
  });

  it('skips blank and malformed lines and keeps reading', async () => {
    const events = await readEvents(streamResponse([bytes('{broken\n\n{"type":"log","line":"ok"}\n')]));
    expect(events).toEqual([{ type: 'log', line: 'ok' }]);
  });

  it('delivers the last line when it has no trailing newline', async () => {
    const events = await readEvents(streamResponse([bytes('{"type":"error","message":"boom"}')]));
    expect(events).toEqual([{ type: 'error', message: 'boom' }]);
  });

  it('throws the backend message on an HTTP error', async () => {
    const res = new Response('{"error":"A deployment of web is already in progress"}', { status: 409 });
    await expect(readEvents(res)).rejects.toThrow('A deployment of web is already in progress');
  });

  it('throws the HTTP status when the error body is not JSON', async () => {
    await expect(readEvents(new Response('<html>', { status: 502 }))).rejects.toThrow('HTTP 502');
  });
});

describe('mapApiContainerToItem', () => {
  const base: ApiContainer = {
    id: '0123456789abcdef',
    name: 'shop',
    image: 'nginx:alpine',
    state: 'running',
    status: 'Up 2 hours',
    created: 0,
    ports: [{ private_port: 80, public_port: 8080, type: 'tcp' }],
    labels: { 'akson.managed': 'true' },
  };

  it('maps a running container', () => {
    expect(mapApiContainerToItem(base)).toMatchObject({
      id: '0123456789ab',
      name: 'shop',
      image: 'nginx',
      tag: 'alpine',
      status: 'running',
      statusText: 'Çevrimiçi',
      managed: true,
      ports: [{ hostPort: 8080, containerPort: 80, protocol: 'tcp' }],
    });
  });

  it('maps a stopped container', () => {
    expect(mapApiContainerToItem({ ...base, state: 'exited' })).toMatchObject({
      status: 'stopped',
      statusText: 'Durduruldu',
    });
  });

  it('uses "latest" when the image has no tag', () => {
    expect(mapApiContainerToItem({ ...base, image: 'nginx' })).toMatchObject({ image: 'nginx', tag: 'latest' });
  });

  it('keeps the registry port in the image name', () => {
    expect(mapApiContainerToItem({ ...base, image: 'localhost:5000/app:1.0' })).toMatchObject({
      image: 'localhost:5000/app',
      tag: '1.0',
      subtitle: 'localhost:5000/app:1.0',
    });
  });

  it('does not mark a container without the akson label as managed', () => {
    expect(mapApiContainerToItem({ ...base, labels: {} }).managed).toBe(false);
  });
});

describe('execSocketUrl', () => {
  it('points at the current host', () => {
    expect(execSocketUrl('abc', 80, 24)).toBe(
      `ws://${window.location.host}/api/v1/containers/abc/exec/ws?cols=80&rows=24`,
    );
  });

  it('adds the saved token, escaped', () => {
    localStorage.setItem('akson_token', 'a&b');
    expect(execSocketUrl('abc', 80, 24)).toMatch(/&token=a%26b$/);
  });
});
