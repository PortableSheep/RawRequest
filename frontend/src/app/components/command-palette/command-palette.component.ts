import { ChangeDetectionStrategy, Component, ElementRef, computed, effect, inject, input, signal, untracked, viewChild } from '@angular/core';
import { FormsModule } from '@angular/forms';
import { PanelVisibilityService } from '../../services/panel-visibility.service';
import { KIND_LABELS, searchPalette, type PaletteItem } from './command-palette.logic';

/** Finds requests, files, environments and commands. */
@Component({
  selector: 'app-command-palette',
  imports: [FormsModule],
  changeDetection: ChangeDetectionStrategy.OnPush,
  templateUrl: './command-palette.component.html',
  styleUrls: ['./command-palette.component.scss'],
})
export class CommandPaletteComponent {
  readonly panels = inject(PanelVisibilityService);
  /** Only read while the palette is open. */
  readonly source = input.required<() => PaletteItem[]>();

  readonly query = signal('');
  readonly selected = signal(0);
  readonly labels = KIND_LABELS;
  private readonly searchInput = viewChild<ElementRef<HTMLInputElement>>('searchInput');
  private readonly list = viewChild<ElementRef<HTMLElement>>('list');

  private readonly items = computed(() => (this.panels.showCommandPalette() ? this.source()() : []));
  readonly results = computed(() => searchPalette(this.items(), this.query()));

  constructor() {
    let returnFocus: HTMLElement | null = null;
    // Runs as soon as the box is drawn, so the first keys typed are not lost.
    effect(() => this.searchInput()?.nativeElement.focus());
    effect(() => {
      if (this.panels.showCommandPalette()) {
        returnFocus = document.activeElement as HTMLElement | null;
        untracked(() => this.setQuery(''));
      } else {
        returnFocus?.focus?.();
        returnFocus = null;
      }
    });
  }

  setQuery(query: string): void {
    this.query.set(query);
    this.selected.set(0);
  }

  close(): void {
    this.panels.showCommandPalette.set(false);
  }

  onKeydown(event: KeyboardEvent): void {
    const count = this.results().length;
    if (event.key === 'ArrowDown' || event.key === 'ArrowUp') {
      event.preventDefault();
      if (count) this.selected.update((i) => (i + (event.key === 'ArrowDown' ? 1 : -1) + count) % count);
      setTimeout(() => this.list()?.nativeElement.children[this.selected()]?.scrollIntoView?.({ block: 'nearest' }));
    } else if (event.key === 'Enter') {
      event.preventDefault();
      const item = this.results()[this.selected()];
      if (item) this.choose(item.run);
    } else if (event.key === 'Escape') {
      event.preventDefault();
      this.close();
    }
  }

  choose(action: () => void): void {
    this.close();
    // After focus has gone back to where it was, so the action can move it.
    setTimeout(action);
  }

  optionId(index: number): string {
    return `rr-palette-option-${index}`;
  }
}
