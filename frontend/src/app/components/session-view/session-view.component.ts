import { ChangeDetectionStrategy, Component, DestroyRef, computed, effect, inject, signal, untracked } from '@angular/core';
import { takeUntilDestroyed } from '@angular/core/rxjs-interop';
import type { CookieInfo } from '../../models/http.models';
import { HttpService } from '../../services/http.service';
import { RequestManagerService } from '../../services/request-manager.service';
import { ToastService } from '../../services/toast.service';
import { WorkspaceStateService } from '../../services/workspace-state.service';

/** What earlier runs of the current file left behind: script variables and cookies. */
@Component({
  selector: 'app-session-view',
  changeDetection: ChangeDetectionStrategy.OnPush,
  styleUrls: ['./session-view.component.scss'],
  template: `
    <div class="session__head">
      <p>Later requests in {{ ws.currentFileView().name || 'this file' }} use these values. They are kept in memory only.</p>
      <button type="button" class="rr-btn rr-btn--ghost" [disabled]="ws.tabsLocked()" (click)="clear()">Clear session</button>
    </div>
    <h3>Variables set by scripts</h3>
    @if (variables().length) {
      <table>
        <tbody>
          @for (v of variables(); track v[0]) { <tr><th scope="row">{{ v[0] }}</th><td>{{ v[1] }}</td></tr> }
        </tbody>
      </table>
    } @else { <p class="session__empty">None yet. Scripts add them with setVar(name, value).</p> }
    <h3>Cookies</h3>
    @if (cookies().length) {
      <table>
        <thead><tr><th>Name</th><th>Value</th><th>Domain</th><th>Path</th><th>Expires</th></tr></thead>
        <tbody>
          @for (c of cookies(); track c.domain + c.path + c.name) {
            <tr><th scope="row">{{ c.name }}</th><td>{{ c.value }}</td><td>{{ c.domain }}</td><td>{{ c.path }}</td><td>{{ c.expires || 'With the session' }}</td></tr>
          }
        </tbody>
      </table>
    } @else { <p class="session__empty">None yet.</p> }
  `,
})
export class SessionViewComponent {
  readonly ws = inject(WorkspaceStateService);
  private readonly http = inject(HttpService);
  private readonly toast = inject(ToastService);

  readonly cookies = signal<CookieInfo[]>([]);
  readonly variables = computed(() => Object.entries(this.ws.currentFileView().sessionVariables ?? {}).sort(([a], [b]) => a.localeCompare(b)));
  private readonly fileId = computed(() => this.ws.currentFileView().id);

  constructor() {
    effect(() => {
      this.fileId();
      untracked(() => void this.loadCookies());
    });
    inject(RequestManagerService).requestExecuted.pipe(takeUntilDestroyed(inject(DestroyRef))).subscribe(() => void this.loadCookies());
  }

  private async loadCookies(): Promise<void> {
    const file = this.ws.currentFileView();
    try {
      const cookies = (await this.http.listCookies(file)) ?? [];
      if (this.fileId() === file.id) this.cookies.set(cookies);
    } catch {
      this.cookies.set([]);
    }
  }

  async clear(): Promise<void> {
    try {
      await this.ws.clearSession();
      this.cookies.set([]);
      this.toast.success('Cleared variables, cookies and OAuth tokens.');
    } catch (e: any) {
      this.toast.error(`Could not clear the session: ${e?.message || e}`);
    }
  }
}
