import { ChangeDetectionStrategy, Component, ElementRef, computed, effect, inject, input, signal, untracked, viewChild } from '@angular/core';
import { FormsModule } from '@angular/forms';
import { DomSanitizer } from '@angular/platform-browser';
import { APP_BRIDGE } from '../../services/app-bridge.contract';
import type { ResponsePreview } from '../../models/http.models';
import { writeClipboardText } from '../../utils/clipboard';
import { filterJson } from '../../utils/json-filter';
import { formatResponseBody, parseJsonBody } from '../../utils/response-body-format';
import { VirtualResponseBodyComponent } from '../virtual-response-body/virtual-response-body.component';
import { encodeBase64, formatBytesForResponsePanel, previewKind } from './response-panel.logic';

/** A response body with search, a JSON filter, preview, copy and save. */
@Component({
  selector: 'app-body-view',
  imports: [FormsModule, VirtualResponseBodyComponent],
  changeDetection: ChangeDetectionStrategy.OnPush,
  templateUrl: './body-view.component.html',
  styleUrls: ['./body-view.component.scss'],
})
export class BodyViewComponent {
  readonly response = input.required<ResponsePreview>();
  /** Names saved files. */
  readonly url = input('');

  private readonly bridge = inject(APP_BRIDGE);
  private readonly sanitizer = inject(DomSanitizer);
  private readonly viewer = viewChild(VirtualResponseBodyComponent);
  private readonly searchBox = viewChild<ElementRef<HTMLInputElement>>('searchBox');

  readonly query = signal('');
  readonly path = signal('');
  readonly match = signal(0);
  readonly copyState = signal<'idle' | 'copied' | 'error'>('idle');
  readonly saveState = signal<'idle' | 'saving' | 'saved' | 'error'>('idle');
  readonly showSource = signal(false);

  readonly formatSize = formatBytesForResponsePanel;
  readonly matchCount = computed(() => this.viewer()?.matches().length ?? 0);
  readonly json = computed(() => (this.response().isBinary ? null : parseJsonBody(this.response().body || '')));
  readonly preview = computed(() => previewKind(this.response()));
  readonly previewing = computed(() => this.preview() !== null && !this.showSource());

  readonly filtered = computed<{ text: string; count?: number; error?: string }>(() => {
    const body = this.response().body || '';
    const json = this.json();
    const path = this.path().trim();
    if (!json || !path) return { text: body };
    try {
      const { matches, many } = filterJson(json.value, path);
      return { text: matches.length || many ? JSON.stringify(many ? matches : matches[0], null, 2) : '', count: matches.length };
    } catch (e: any) {
      return { text: body, error: e.message };
    }
  });

  readonly imageUrl = computed(() => {
    if (this.preview() !== 'image') return null;
    const { contentType, headers, body, isBinary } = this.response();
    const type = (contentType || headers['content-type']).split(';')[0].trim();
    const data = isBinary ? body : encodeBase64(body);
    return this.sanitizer.bypassSecurityTrustUrl(`data:${type};base64,${data}`);
  });

  /** Shown in a frame without scripts, forms or access to the app. */
  readonly html = computed(() => (this.preview() === 'html' ? this.sanitizer.bypassSecurityTrustHtml(withoutNetwork(this.response().body)) : null));

  constructor() {
    effect(() => {
      this.query();
      this.filtered();
      untracked(() => this.match.set(0));
    });
    effect(() => {
      // Pages are shown as text first; images as pictures.
      const kind = this.preview();
      this.showSource.set(kind === 'html');
    });
  }

  focusSearch(): void {
    this.showSource.set(true);
    setTimeout(() => {
      this.searchBox()?.nativeElement.focus();
      this.searchBox()?.nativeElement.select();
    });
  }

  step(by: number): void {
    const count = this.matchCount();
    if (count) this.match.update((m) => (m + by + count) % count);
  }

  onSearchKey(event: KeyboardEvent): void {
    if (event.key === 'Enter') {
      event.preventDefault();
      this.step(event.shiftKey ? -1 : 1);
    } else if (event.key === 'Escape' && this.query()) {
      event.stopPropagation();
      this.query.set('');
    }
  }

  async copy(): Promise<void> {
    const ok = await writeClipboardText(formatResponseBody(this.filtered().text));
    this.copyState.set(ok ? 'copied' : 'error');
    setTimeout(() => this.copyState.set('idle'), 1500);
  }

  async save(): Promise<void> {
    const { body, contentType, headers, isBinary } = this.response();
    if (!body) return;
    this.saveState.set('saving');
    try {
      await this.bridge.saveBase64ToFile(isBinary ? body : encodeBase64(body), contentType || headers['content-type'] || '', this.url());
      this.saveState.set('saved');
    } catch (error: any) {
      const cancelled = String(error?.message ?? error).includes('save cancelled');
      this.saveState.set(cancelled ? 'idle' : 'error');
    }
    setTimeout(() => this.saveState.set('idle'), 2000);
  }
}

/** Stops a previewed page from loading anything from the network. */
function withoutNetwork(html: string): string {
  return `<meta http-equiv="Content-Security-Policy" content="default-src 'none'; img-src data:; style-src 'unsafe-inline'; font-src data:">${html}`;
}
