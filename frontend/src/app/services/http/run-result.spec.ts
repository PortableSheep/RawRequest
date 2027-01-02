import { describe, expect, it } from 'vitest';
import { isSuccessful, toResponseData, type RunStep } from './run-result';

describe('statuses the file expects', () => {
  const step = (over: Partial<RunStep>): RunStep => ({
    index: 0, method: 'GET', url: 'http://x', status: 401, statusText: '401 Unauthorized', headers: {}, body: '', responseTime: 1, size: 0, ...over,
  });

  it('treats a 4xx as a success when an @expect on the status passed', () => {
    expect(isSuccessful(toResponseData(step({})))).toBe(false);
    expect(isSuccessful(toResponseData(step({ statusExpected: true })))).toBe(true);
    const failedCheck = step({ statusExpected: true, assertions: [{ passed: false, message: 'm' }] as RunStep['assertions'] });
    expect(isSuccessful(toResponseData(failedCheck))).toBe(false);
  });

  it('keeps which file a step came from', () => {
    expect(toResponseData(step({ index: -1, source: '../auth/login.http' })).source).toBe('../auth/login.http');
  });
});
