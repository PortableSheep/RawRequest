import { ChangeDetectionStrategy, Component, computed, effect, ElementRef, input, output, signal, untracked, viewChild } from '@angular/core';
import type { ChainEntryPreview } from '../../models/http.models';
import { pickCompareCandidate, type CompareCandidate } from '../../logic/history/history-compare.logic';
import { getStatusClassForEntry } from '../response-panel/response-panel.logic';
import { candidateLabel, collapseUnchanged, compareResponses, describeBody, parseIgnoreList } from './response-diff.logic';

/** Rows drawn at once; a diff can run to tens of thousands of lines. */
const ROW_PAGE = 500;

let nextId = 0;

/** What changed between the response on screen and an earlier one to the same request. */
@Component({
  selector: 'app-response-diff',
  templateUrl: './response-diff.component.html',
  styleUrls: ['./response-diff.component.scss'],
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class ResponseDiffComponent {
  /** The response on screen; it must have a response. */
  readonly current = input.required<ChainEntryPreview>();
  /** Earlier responses to the same request, newest first. */
  readonly candidates = input.required<CompareCandidate[]>();
  readonly closed = output<void>();

  private readonly picker = viewChild<ElementRef<HTMLSelectElement>>('picker');

  readonly id = `response-diff-${nextId++}`;
  readonly chosenId = signal<string | null>(null);
  readonly ignoreText = signal('');
  readonly showVolatile = signal(false);
  private readonly expanded = signal<ReadonlySet<number>>(new Set());
  readonly rowLimit = signal(ROW_PAGE);

  readonly baseline = computed(() => pickCompareCandidate(this.candidates(), this.chosenId()));
  readonly options = computed(() => {
    const now = new Date();
    return this.candidates().map((candidate, index) => ({ id: candidate.id, label: candidateLabel(candidate, index, now) }));
  });
  readonly ignore = computed(() => parseIgnoreList(this.ignoreText()));

  readonly comparison = computed(() => {
    const baseline = this.baseline();
    const response = this.current().response;
    return baseline && response ? compareResponses(baseline.response, response, { ignore: this.ignore() }) : null;
  });
  readonly bodyNote = computed(() => (this.comparison() ? describeBody(this.comparison()!.body, this.ignore().length > 0) : ''));
  readonly isJson = computed(() => {
    const body = this.comparison()?.body;
    return body?.kind === 'text' && body.diff.format === 'json';
  });
  readonly headerRows = computed(() => {
    const headers = this.comparison()?.headers;
    if (!headers) return [];
    return this.showVolatile() ? [...headers.changes, ...headers.volatile].sort((a, b) => a.name.toLowerCase().localeCompare(b.name.toLowerCase())) : headers.changes;
  });

  private readonly allRows = computed(() => {
    const body = this.comparison()?.body;
    if (body?.kind !== 'text' || body.diff.added + body.diff.removed === 0) return [];
    return collapseUnchanged(body.diff.hunks, this.expanded());
  });
  readonly rows = computed(() => this.allRows().slice(0, this.rowLimit()));
  readonly moreRows = computed(() => Math.max(0, this.allRows().length - this.rowLimit()));
  readonly rowPage = ROW_PAGE;

  constructor() {
    // Another pair of responses starts folded again.
    effect(() => {
      this.comparison();
      untracked(() => {
        this.expanded.set(new Set());
        this.rowLimit.set(ROW_PAGE);
      });
    });
  }

  statusClass(which: 'before' | 'after'): string {
    const response = which === 'before' ? this.baseline()?.response : this.current().response;
    return getStatusClassForEntry({ id: '', label: '', request: this.current().request, response });
  }

  expand(id: number, list: HTMLElement): void {
    this.expanded.update((ids) => new Set(ids).add(id));
    list.focus(); // The button that had focus is gone.
  }

  focus(): void {
    this.picker()?.nativeElement.focus();
  }

  close(event?: Event): void {
    event?.stopPropagation();
    event?.preventDefault();
    this.closed.emit();
  }
}
