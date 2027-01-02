import { ChangeDetectionStrategy, Component, ElementRef, afterNextRender, computed, inject, input, output } from '@angular/core';
import { menuPosition, type FileAction, type MenuItem } from './workspace-files.logic';

/** The menu of a file or folder row. The first item takes the focus; arrows move, Escape closes. */
@Component({
  selector: 'app-workspace-row-menu',
  changeDetection: ChangeDetectionStrategy.OnPush,
  template: `
    <div class="rr-menu-backdrop" (click)="closed.emit()" (contextmenu)="$event.preventDefault(); closed.emit()"></div>
    <div class="rr-menu rr-menu--context" role="menu" [attr.aria-label]="label()" [style.left.px]="position().x" [style.top.px]="position().y" (keydown)="onKey($event)">
      @for (item of items(); track item.action) {
        @if (item.separated) { <div class="rr-menu__sep" role="separator"></div> }
        <button type="button" class="rr-menu__item" role="menuitem" [class.menu__item--danger]="item.danger" (click)="choose.emit(item.action)">{{ item.label }}</button>
      }
    </div>
  `,
  styles: `
    .rr-menu__item { padding: 7px 10px; }
    .rr-menu__item:focus-visible { outline: 2px solid var(--rr-primary); outline-offset: -2px; }
    .menu__item--danger { color: var(--rr-error); }
  `,
})
export class WorkspaceRowMenuComponent {
  readonly items = input.required<MenuItem[]>();
  readonly x = input(0);
  readonly y = input(0);
  readonly label = input('');
  readonly choose = output<FileAction>();
  readonly closed = output<void>();

  private readonly host = inject<ElementRef<HTMLElement>>(ElementRef);
  readonly position = computed(() => menuPosition(this.x(), this.y(), this.items().length, { width: window.innerWidth, height: window.innerHeight }));

  constructor() {
    afterNextRender(() => this.buttons()[0]?.focus());
  }

  private buttons(): HTMLElement[] {
    return Array.from(this.host.nativeElement.querySelectorAll<HTMLElement>('[role=menuitem]'));
  }

  onKey(event: KeyboardEvent): void {
    const buttons = this.buttons();
    const at = buttons.indexOf(document.activeElement as HTMLElement);
    const last = buttons.length - 1;
    const to = { ArrowDown: at >= last ? 0 : at + 1, ArrowUp: at <= 0 ? last : at - 1, Home: 0, End: last }[event.key];
    if (to !== undefined) buttons[to]?.focus();
    else if (event.key === 'Escape' || event.key === 'Tab') this.closed.emit();
    else return;
    event.preventDefault();
    event.stopPropagation();
  }
}
