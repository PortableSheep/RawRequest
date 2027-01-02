import { fireEvent, render, screen, within } from '@testing-library/angular';
import type { ChainEntryPreview, ResponsePreview } from '../../models/http.models';
import type { CompareCandidate } from '../../logic/history/history-compare.logic';
import { ResponseDiffComponent } from './response-diff.component';

const response = (over: Partial<ResponsePreview> = {}): ResponsePreview =>
  ({ status: 200, statusText: '200 OK', headers: { 'content-type': 'application/json', date: 'Tue' }, body: '{"name":"Ada","age":37}', responseTime: 20, ...over });

const request = { method: 'GET', url: 'https://x.test/users', headers: {} };
const current = (over: Partial<ResponsePreview> = {}): ChainEntryPreview => ({ id: 'e', label: 'e', request, response: response(over) });
const candidate = (id: string, over: Partial<ResponsePreview> = {}): CompareCandidate =>
  ({ id, timestamp: new Date(2026, 0, 1, 12, 0, 0), request, response: response({ headers: { 'content-type': 'application/json', date: 'Mon' }, responseTime: 10, ...over }) });

async function setup(entry: ChainEntryPreview, candidates: CompareCandidate[]) {
  const closed = vi.fn();
  const view = await render(ResponseDiffComponent, { inputs: { current: entry, candidates }, on: { closed } });
  return { ...view, closed };
}

const bodyLines = () => within(screen.getByRole('list', { name: 'Body' })).getAllByRole('listitem').map((li) => li.textContent!.replace(/\s+/g, ' ').trim());

describe('ResponseDiffComponent', () => {
  it('compares with the previous run by default', async () => {
    await setup(current(), [candidate('a', { body: '{"age":36,"name":"Ada"}' }), candidate('b', { body: '{}' })]);
    const picker = screen.getByLabelText('Compare with') as HTMLSelectElement;
    expect(picker.value).toBe('a');
    expect(picker.options).toHaveLength(2);
    expect(picker.options[0].textContent).toContain('Previous run');
    expect(screen.getByText('1 line added, 1 removed.')).toBeTruthy();
    expect(bodyLines()).toEqual(['11{', '2−Removed: "age": 36,', '2+Added: "age": 37,', '33 "name": "Ada"', '44}']);
  });

  it('compares with another run when one is chosen', async () => {
    await setup(current(), [candidate('a'), candidate('b', { body: '{"name":"Ada"}' })]);
    expect(screen.getByText('The bodies are identical.')).toBeTruthy();
    fireEvent.change(screen.getByLabelText('Compare with'), { target: { value: 'b' } });
    expect(screen.getByText('1 line added, 0 removed.')).toBeTruthy();
  });

  it('shows a changed status and says when it did not change', async () => {
    const view = await setup(current({ status: 500, statusText: '500 Internal Server Error' }), [candidate('a')]);
    expect(screen.getByText('200 OK').className).toContain('rr-status--success');
    expect(screen.getByText('500 Internal Server Error').className).toContain('rr-status--error');
    expect(screen.getByText('10 ms → 20 ms')).toBeTruthy();
    view.fixture.componentRef.setInput('current', current());
    view.fixture.detectChanges();
    expect(screen.getByText('Unchanged')).toBeTruthy();
  });

  it('tables the changed headers and hides the ones that always change until asked', async () => {
    await setup(current({ headers: { 'content-type': 'text/plain', date: 'Tue', 'x-new': '1' } }), [candidate('a', { headers: { 'content-type': 'application/json', date: 'Mon', etag: 'v1' } })]);
    const table = screen.getByRole('table', { name: 'Headers' });
    const cells = () => within(table).getAllByRole('row').slice(1).map((row) => Array.from(row.children).map((cell) => cell.textContent!.trim()));
    expect(cells()).toEqual([
      ['content-type', 'Changed', 'application/json', 'text/plain'],
      ['etag', 'Removed', 'v1', ''],
      ['x-new', 'Added', '', '1'],
    ]);
    const toggle = screen.getByRole('button', { name: /Show 1 that changes on every run/ });
    expect(toggle.getAttribute('aria-expanded')).toBe('false');
    fireEvent.click(toggle);
    expect(cells()).toContainEqual(['date', 'Changed', 'Mon', 'Tue']);
    expect(screen.getByRole('button', { name: /Hide 1/ }).getAttribute('aria-expanded')).toBe('true');
  });

  it('says when no headers changed', async () => {
    await setup(current({ headers: {} }), [candidate('a', { headers: {} })]);
    expect(screen.getByText('No headers changed.')).toBeTruthy();
    expect(screen.queryByRole('table')).toBeNull();
  });

  it('folds unchanged lines and opens a fold on request', async () => {
    const list = (last: number) => JSON.stringify(Array.from({ length: 30 }, (_, i) => (i === 29 ? last : i)));
    await setup(current({ body: list(99) }), [candidate('a', { body: list(98) })]);
    const fold = screen.getByRole('button', { name: 'Show 27 unchanged lines' });
    expect(bodyLines()).toHaveLength(1 + 3 + 2 + 1);
    fireEvent.click(fold);
    expect(screen.queryByRole('button', { name: /unchanged lines/ })).toBeNull();
    expect(bodyLines()).toHaveLength(30 + 2 + 1);
    expect(document.activeElement).toBe(screen.getByRole('list', { name: 'Body' }));
  });

  it('ignores the JSON fields that are named', async () => {
    await setup(current({ body: '{"id":2,"name":"Ada"}' }), [candidate('a', { body: '{"id":1,"name":"Ada"}' })]);
    expect(screen.getByText('1 line added, 1 removed.')).toBeTruthy();
    fireEvent.input(screen.getByLabelText('JSON fields to ignore'), { target: { value: 'id' } });
    expect(screen.getByText(/only ignored fields, key order or whitespace differ/)).toBeTruthy();
    expect(screen.queryByRole('list', { name: 'Body' })).toBeNull();
  });

  it('does not offer to ignore fields in a body that is not JSON', async () => {
    await setup(current({ body: 'plain\ntext' }), [candidate('a', { body: 'plain' })]);
    expect(screen.queryByLabelText('JSON fields to ignore')).toBeNull();
    expect(screen.getByText('1 line added, 0 removed.')).toBeTruthy();
  });

  it('draws a long diff a page at a time', async () => {
    const lines = (prefix: string) => Array.from({ length: 1200 }, (_, i) => `${prefix}${i}`).join('\n');
    await setup(current({ body: lines('new') }), [candidate('a', { body: lines('old') })]);
    expect(bodyLines()).toHaveLength(500);
    fireEvent.click(screen.getByRole('button', { name: 'Show more (1900 rows left)' }));
    expect(bodyLines()).toHaveLength(1000);
  });

  it('closes with the button and with Escape, without letting Escape through', async () => {
    const { closed } = await setup(current(), [candidate('a')]);
    const outer = vi.fn();
    document.addEventListener('keydown', outer);
    fireEvent.keyDown(screen.getByLabelText('Compare with'), { key: 'Escape' });
    document.removeEventListener('keydown', outer);
    expect(closed).toHaveBeenCalledTimes(1);
    expect(outer).not.toHaveBeenCalled();
    fireEvent.click(screen.getByRole('button', { name: 'Done' }));
    expect(closed).toHaveBeenCalledTimes(2);
  });

  it('says so when there is nothing to compare with', async () => {
    await setup(current(), []);
    expect(screen.getByText('There is no earlier response to compare with.')).toBeTruthy();
  });
});
