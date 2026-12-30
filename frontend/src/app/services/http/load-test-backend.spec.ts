import { runLoadTest } from './load-test-backend';

function fakeEvents() {
  const handlers = new Map<string, Set<(payload: any) => void>>();
  return {
    on: (event: string, handler: (payload: any) => void) => {
      if (!handlers.has(event)) handlers.set(event, new Set());
      handlers.get(event)!.add(handler);
      return () => handlers.get(event)!.delete(handler);
    },
    emit: (event: string, payload: any) => [...(handlers.get(event) ?? [])].forEach((h) => h(payload)),
    listeners: () => [...handlers.values()].reduce((n, set) => n + set.size, 0),
  };
}

describe('runLoadTest', () => {
  it('forwards its own progress, then resolves and stops listening', async () => {
    const events = fakeEvents();
    const progress: any[] = [];
    const run = runLoadTest('me', async () => {}, events.on, (p) => progress.push(p));
    events.emit('loadtest:progress', { requestId: 'other' });
    events.emit('loadtest:progress', { requestId: 'me', totalSent: 2 });
    events.emit('loadtest:done', { requestId: 'other', results: {} });
    events.emit('loadtest:done', { requestId: 'me', results: { totalRequests: 3, startTime: 1, endTime: 2 } });
    expect(await run).toMatchObject({ totalRequests: 3, responseTimes: [], cancelled: false });
    expect(progress).toEqual([{ requestId: 'me', totalSent: 2 }]);
    expect(events.listeners()).toBe(0);
  });

  it('rejects when the test fails or cannot start', async () => {
    const events = fakeEvents();
    const failing = runLoadTest('me', async () => {}, events.on);
    events.emit('loadtest:error', { requestId: 'me', message: 'boom' });
    await expect(failing).rejects.toThrow('boom');
    await expect(runLoadTest('me', () => Promise.reject(new Error('refused')), events.on)).rejects.toThrow('refused');
    expect(events.listeners()).toBe(0);
  });
});
