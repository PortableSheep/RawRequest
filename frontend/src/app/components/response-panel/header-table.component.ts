import { ChangeDetectionStrategy, Component, computed, input, signal } from '@angular/core';
import { writeClipboardText } from '../../utils/clipboard';

/** Header names and values, each of which can be copied. */
@Component({
  selector: 'app-header-table',
  changeDetection: ChangeDetectionStrategy.OnPush,
  styleUrls: ['./header-table.component.scss'],
  template: `
    <dl class="headers">
      @for (row of rows(); track row[0]) {
        <div class="headers__row">
          <dt>{{ row[0] }}</dt>
          <dd>{{ row[1] }}</dd>
          <button type="button" class="headers__copy" (click)="copy(row[0], row[1])" [attr.aria-label]="'Copy the value of ' + row[0]">
            {{ copied() === row[0] ? 'Copied' : 'Copy' }}
          </button>
        </div>
      } @empty {
        <p class="headers__empty">{{ empty() }}</p>
      }
    </dl>
  `,
})
export class HeaderTableComponent {
  readonly headers = input.required<Record<string, string> | undefined>();
  readonly empty = input('No headers');
  readonly rows = computed(() => Object.entries(this.headers() ?? {}).sort(([a], [b]) => a.localeCompare(b)));
  readonly copied = signal('');

  async copy(name: string, value: string): Promise<void> {
    if (!(await writeClipboardText(value))) return;
    this.copied.set(name);
    setTimeout(() => this.copied.update((c) => (c === name ? '' : c)), 1500);
  }
}
