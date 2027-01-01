import type { ChainEntryPreview, HistoryItem, ResponseData, ResponsePreview } from '../../models/http.models';
import { describeAge, findCompareCandidates, isSameRun, pickCompareCandidate, requestKey } from './history-compare.logic';

const response = (over: Partial<ResponsePreview> = {}): ResponsePreview =>
  ({ status: 200, statusText: '200 OK', headers: {}, body: '{"n":1}', responseTime: 10, ...over });

const entry = (over: Partial<ChainEntryPreview['request']> = {}, res: ResponsePreview | null = response()): ChainEntryPreview => ({
  id: 'e', label: 'e', request: { method: 'GET', url: 'https://x.test/users', headers: {}, ...over }, response: res,
});

/** A stored run, `minute` minutes into the hour. */
function item(minute: number, data: Partial<ResponseData> = {}, request: Partial<ChainEntryPreview['request']> = {}): HistoryItem {
  const preview = { method: 'GET', url: 'https://x.test/users', headers: {}, ...request };
  const responseData: ResponseData = { ...response({ responseTime: minute }), requestPreview: preview, ...data };
  return { timestamp: new Date(Date.UTC(2026, 0, 1, 12, minute)), method: preview.method, url: preview.url, status: responseData.status, statusText: responseData.statusText, responseTime: responseData.responseTime, responseData };
}

describe('requestKey', () => {
  it('uses the name when there is one, whatever the URL', () => {
    expect(requestKey({ name: 'login', method: 'POST', url: 'https://a.test/x' })).toBe(requestKey({ name: ' login ', method: 'POST', url: 'https://b.test/y' }));
  });

  it('otherwise uses the method and the URL without query or fragment', () => {
    expect(requestKey({ method: 'get', url: 'https://x.test/a?ts=1#top' })).toBe(requestKey({ method: 'GET', url: 'https://x.test/a/?ts=2' }));
    expect(requestKey({ method: 'GET', url: 'https://x.test/a' })).not.toBe(requestKey({ method: 'POST', url: 'https://x.test/a' }));
    expect(requestKey({ method: 'GET', url: 'https://x.test/a' })).not.toBe(requestKey({ method: 'GET', url: 'https://x.test/b' }));
  });

  it('does not match a named request with an unnamed one', () => {
    expect(requestKey({ name: 'a', method: 'GET', url: 'u' })).not.toBe(requestKey({ method: 'GET', url: 'u' }));
  });

  it('is empty when there is nothing to go by', () => {
    expect(requestKey(null)).toBe('');
    expect(requestKey({ method: '', url: '' })).toBe('');
  });
});

describe('isSameRun', () => {
  it('recognises a copy of a response that went through storage', () => {
    const a = response({ headers: { date: 'now' }, timing: { total: 10 } as any });
    expect(isSameRun(a, JSON.parse(JSON.stringify(a)))).toBe(true);
  });

  it('tells runs apart by status, time, body or date', () => {
    const a = response({ headers: { date: 'now' } });
    expect(isSameRun(a, { ...a, status: 500 })).toBe(false);
    expect(isSameRun(a, { ...a, responseTime: 11 })).toBe(false);
    expect(isSameRun(a, { ...a, body: 'other' })).toBe(false);
    expect(isSameRun(a, { ...a, headers: { date: 'later' } })).toBe(false);
  });
});

describe('findCompareCandidates', () => {
  it('has none without a response, a request or history', () => {
    expect(findCompareCandidates(null, [item(1)])).toEqual([]);
    expect(findCompareCandidates(entry({}, null), [item(1)])).toEqual([]);
    expect(findCompareCandidates(entry(), [])).toEqual([]);
    expect(findCompareCandidates(entry(), null)).toEqual([]);
    expect(findCompareCandidates(entry({ method: '', url: '' }), [item(1)])).toEqual([]);
  });

  it('has none when the only stored run is the one on screen', () => {
    const current = item(5);
    expect(findCompareCandidates(entry({}, current.responseData), [current])).toEqual([]);
  });

  it('leaves out the run on screen even after it was reloaded from disk', () => {
    const history = [item(5), item(4), item(3)];
    const onScreen = JSON.parse(JSON.stringify(history[0].responseData));
    expect(findCompareCandidates(entry({}, onScreen), history).map((c) => c.response.responseTime)).toEqual([4, 3]);
  });

  it('keeps the newest stored run when the one on screen was not stored', () => {
    const unsaved = response({ responseTime: 999 });
    expect(findCompareCandidates(entry({}, unsaved), [item(5), item(4)]).map((c) => c.response.responseTime)).toEqual([5, 4]);
  });

  it('leaves out only the newest match, not an older run that happens to look the same', () => {
    const twin = { responseTime: 7 };
    const history = [item(5, twin), item(4, twin)];
    expect(findCompareCandidates(entry({}, response(twin)), history)).toHaveLength(1);
  });

  it('puts the newest first whatever order the history is in', () => {
    const history = [item(3), item(5), item(4)];
    const candidates = findCompareCandidates(entry({}, response({ responseTime: 999 })), history);
    expect(candidates.map((c) => c.response.responseTime)).toEqual([5, 4, 3]);
    expect(candidates[0].timestamp).toEqual(history[1].timestamp);
  });

  it('only takes runs of the same request', () => {
    const history = [
      item(6, {}, { url: 'https://x.test/orders' }),
      item(5, {}, { method: 'POST' }),
      item(4, {}, { url: 'https://x.test/users?page=2' }),
      item(3, {}, { name: 'named' }),
    ];
    expect(findCompareCandidates(entry({}, response({ responseTime: 999 })), history).map((c) => c.response.responseTime)).toEqual([4]);
  });

  it('matches a named request across URLs, such as another environment', () => {
    const history = [item(4, {}, { name: 'users', url: 'https://staging.test/users' }), item(3)];
    const current = entry({ name: 'users', url: 'https://prod.test/users' }, response({ responseTime: 999 }));
    expect(findCompareCandidates(current, history).map((c) => c.request.url)).toEqual(['https://staging.test/users']);
  });

  it('finds the request among the steps of a stored chain', () => {
    const step = (name: string, res: ResponsePreview | null): ChainEntryPreview => ({ id: name, label: name, request: { name, method: 'GET', url: 'u', headers: {} }, response: res });
    const chain = item(4, { chainItems: [step('login', response({ body: 'first' })), step('login', response({ body: 'again' })), step('users', response({ body: 'list' }))] });
    const candidates = findCompareCandidates(entry({ name: 'login' }, response({ responseTime: 999 })), [chain]);
    expect(candidates.map((c) => c.response.body)).toEqual(['again']);
    expect(findCompareCandidates(entry({ name: 'other' }, response({ responseTime: 999 })), [chain])).toEqual([]);
  });

  it('skips steps that were never sent, and load tests', () => {
    const step = (res: ResponsePreview | null): ChainEntryPreview => ({ id: 'a', label: 'a', request: { method: 'GET', url: 'https://x.test/users', headers: {} }, response: res });
    const history = [
      item(6, { chainItems: [step(response({ skipped: true }))] }),
      item(5, { chainItems: [step(response({ cancelled: true }))] }),
      item(4, { chainItems: [step(null)] }),
      item(3, { loadTestMetrics: {} as any }),
      item(2, { cancelled: true }),
      item(1, { status: 0, statusText: 'Request failed', error: 'refused' }),
    ];
    const candidates = findCompareCandidates(entry({}, response({ responseTime: 999 })), history);
    expect(candidates.map((c) => c.response.error)).toEqual(['refused']); // A failure can still be compared with.
  });

  it('falls back to the method and URL of an entry stored without a request', () => {
    const old = item(4);
    delete old.responseData.requestPreview;
    expect(findCompareCandidates(entry({}, response({ responseTime: 999 })), [old])).toHaveLength(1);
  });

  it('gives every candidate its own id, stable across reloads', () => {
    const same = [item(4), item(4), { ...item(3), timestamp: undefined as any }, { ...item(2), timestamp: new Date('nope') }];
    const current = entry({}, response({ responseTime: 999 }));
    const ids = findCompareCandidates(current, same).map((c) => c.id);
    expect(new Set(ids).size).toBe(4);
    expect(findCompareCandidates(current, JSON.parse(JSON.stringify(same)).map((i: any) => ({ ...i, timestamp: new Date(i.timestamp) }))).map((c) => c.id)).toEqual(ids);
  });

  it('survives malformed history entries', () => {
    expect(findCompareCandidates(entry(), [{} as any, { responseData: null } as any, null as any])).toEqual([]);
  });
});

describe('pickCompareCandidate', () => {
  const candidates = findCompareCandidates(entry({}, response({ responseTime: 999 })), [item(5), item(4), item(3)]);

  it('defaults to the run immediately before', () => {
    expect(pickCompareCandidate(candidates, null)?.response.responseTime).toBe(5);
  });

  it('keeps the run the user chose', () => {
    expect(pickCompareCandidate(candidates, candidates[2].id)?.response.responseTime).toBe(3);
  });

  it('goes back to the previous run when the chosen one is gone', () => {
    expect(pickCompareCandidate(candidates, 'cleared')?.response.responseTime).toBe(5);
  });

  it('keeps a chosen baseline while newer runs arrive', () => {
    const chosen = candidates[1].id;
    const later = findCompareCandidates(entry({}, response({ responseTime: 998 })), [item(7), item(6), item(5), item(4), item(3)]);
    expect(pickCompareCandidate(later, chosen)?.response.responseTime).toBe(4);
  });

  it('has nothing to pick from an empty list', () => {
    expect(pickCompareCandidate([], 'x')).toBeNull();
  });
});

describe('describeAge', () => {
  const now = new Date(2026, 0, 2, 12, 0, 0);
  const ago = (seconds: number) => new Date(now.getTime() - seconds * 1000);

  it('words recent runs by how long ago they were', () => {
    expect(describeAge(ago(5), now)).toBe('Just now');
    expect(describeAge(ago(125), now)).toBe('2 min ago');
    expect(describeAge(ago(3 * 3600), now)).toBe('3 h ago');
  });

  it('gives the date for older runs and copes with none or a future time', () => {
    expect(describeAge(ago(3 * 86400), now)).toBe(ago(3 * 86400).toLocaleDateString());
    expect(describeAge(null, now)).toBe('Earlier run');
    expect(describeAge(ago(-60), now)).toBe('Just now');
  });
});
