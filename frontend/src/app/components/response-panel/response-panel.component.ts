import { ChangeDetectionStrategy, Component, computed, effect, ElementRef, inject, output, signal, untracked, viewChild } from '@angular/core';
import type { ChainEntryPreview } from '../../models/http.models';
import { LiveSessionService } from '../../services/live-session.service';
import { RequestExecutionService } from '../../services/request-execution.service';
import { ToastService } from '../../services/toast.service';
import { PanelVisibilityService } from '../../services/panel-visibility.service';
import { WorkspaceStateService } from '../../services/workspace-state.service';
import { shortcutHint } from '../../logic/app/shortcut-catalog';
import { findCompareCandidates } from '../../logic/history/history-compare.logic';
import { writeClipboardText } from '../../utils/clipboard';
import { CODE_FORMATS, requestToCode, type CodeFormat } from '../../utils/code-export';
import { ResponseDiffComponent } from '../response-diff/response-diff.component';
import { VirtualResponseBodyComponent } from '../virtual-response-body/virtual-response-body.component';
import { BodyViewComponent } from './body-view.component';
import { HeaderTableComponent } from './header-table.component';
import { LiveSessionComponent } from './live-session.component';
import { TimingChartComponent } from './timing-chart.component';
import {
  formatBytesForResponsePanel, getChainItemsForResponsePanel, getPreferredExpandedEntryId, getStatusClassForEntry,
  getStatusLabelForEntry, tabsForEntry, type EntryTab,
} from './response-panel.logic';

/** The result of the last run: its steps, and one step in detail. */
@Component({
  selector: 'app-response-panel',
  imports: [BodyViewComponent, HeaderTableComponent, LiveSessionComponent, ResponseDiffComponent, TimingChartComponent, VirtualResponseBodyComponent],
  templateUrl: './response-panel.component.html',
  styleUrls: ['./response-panel.component.scss'],
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class ResponsePanelComponent {
  private readonly ws = inject(WorkspaceStateService);
  private readonly reqExec = inject(RequestExecutionService);
  private readonly toast = inject(ToastService);
  readonly live = inject(LiveSessionService);
  readonly panels = inject(PanelVisibilityService);
  private readonly bodyView = viewChild(BodyViewComponent);
  private readonly diffView = viewChild(ResponseDiffComponent);
  private readonly compareButton = viewChild<ElementRef<HTMLButtonElement>>('compareButton');

  readonly replayRequest = output<ChainEntryPreview>();

  readonly responseData = computed(() => {
    const file = this.ws.currentFileView();
    const index = file?.activeRequestIndex;
    return (index != null && file.responseData[index]) || (this.ws.history()[0]?.responseData ?? null);
  });
  private readonly request = computed(() => {
    const file = this.ws.currentFileView();
    const index = file?.activeRequestIndex;
    return index != null && file.responseData[index] ? (file.requests[index] ?? null) : null;
  });

  readonly entries = computed(() => getChainItemsForResponsePanel(this.responseData(), this.request()));
  readonly selectedId = signal<string | null>(null);
  readonly entry = computed(() => this.entries().find((e) => e.id === this.selectedId()) ?? this.entries().at(-1) ?? null);
  readonly tab = signal<EntryTab>('body');
  readonly tabs = computed(() => (this.entry() ? tabsForEntry(this.entry()!) : []));

  /** Earlier responses to the request on screen, newest first. */
  readonly compareCandidates = computed(() =>
    this.responseData()?.loadTestMetrics ? [] : findCompareCandidates(this.entry(), this.ws.history()));
  private readonly compareWanted = signal(false);
  /** Stays on across runs, so running again shows what that run changed. */
  readonly comparing = computed(() => this.compareWanted() && this.compareCandidates().length > 0);

  readonly isLoading = this.reqExec.isRequestRunningSignal;
  readonly downloadProgress = this.reqExec.downloadProgressSignal;
  readonly cancelling = signal(false);

  readonly codeFormats = CODE_FORMATS;
  readonly shortcutHint = shortcutHint;
  readonly statusClass = getStatusClassForEntry;
  readonly statusLabel = getStatusLabelForEntry;
  readonly formatBytes = formatBytesForResponsePanel;

  readonly testExample = "> {\n  assert(response.status === 200, 'Status is 200');\n}";

  constructor() {
    // A new run shows its last step, and its failed tests if there are any.
    let shown: unknown;
    effect(() => {
      const response = this.responseData();
      const entries = this.entries();
      const isNew = response !== shown;
      shown = response;
      untracked(() => {
        this.selectedId.set(getPreferredExpandedEntryId(entries, this.selectedId(), isNew));
        if (!isNew) return;
        const failedTests = !!this.entry()?.response?.assertions?.some((a) => !a.passed);
        if (failedTests) this.tab.set('tests');
        else if (this.tab() === 'tests' && !this.entry()?.response?.assertions?.length) this.tab.set('body');
      });
    });
    effect(() => {
      if (this.isLoading()) this.live.reset();
      this.cancelling.set(false);
    });
  }

  onTabKey(event: KeyboardEvent): void {
    const by = event.key === 'ArrowRight' ? 1 : event.key === 'ArrowLeft' ? -1 : 0;
    if (!by) return;
    event.preventDefault();
    const tabs = this.tabs();
    const next = tabs[(tabs.findIndex((t) => t.id === this.tab()) + by + tabs.length) % tabs.length];
    this.tab.set(next.id);
    const strip = event.currentTarget as HTMLElement;
    strip.querySelector<HTMLElement>(`[data-tab="${next.id}"]`)?.focus();
  }

  /** Name of the secret a request could not be sent without. */
  missingSecret(error: string): string {
    return /\{\{secret:([^}]+)\}\}/.exec(error)?.[1].trim() ?? '';
  }

  toggleCompare(): void {
    if (this.comparing()) return this.closeCompare();
    this.compareWanted.set(true);
    setTimeout(() => this.diffView()?.focus());
  }

  closeCompare(): void {
    this.compareWanted.set(false);
    setTimeout(() => this.compareButton()?.nativeElement.focus());
  }

  focusSearch(): void {
    this.compareWanted.set(false);
    this.tab.set('body');
    setTimeout(() => this.bodyView()?.focusSearch());
  }

  async cancel(): Promise<void> {
    this.cancelling.set(true);
    await this.reqExec.cancelActiveRequest(this.live.connected() ? 'Disconnected' : undefined);
  }

  async copyAs(select: HTMLSelectElement, entry: ChainEntryPreview): Promise<void> {
    const format = CODE_FORMATS.find((f) => f.id === (select.value as CodeFormat));
    select.value = '';
    if (!format) return;
    const ok = await writeClipboardText(requestToCode(entry.request, format.id));
    if (ok) this.toast.success(`Copied as ${format.label}. Credentials are left out.`);
    else this.toast.error('Could not copy to the clipboard');
  }
}
