import { ChangeDetectionStrategy, Component, ElementRef, HostListener, computed, effect, inject, output, signal, viewChild } from '@angular/core';
import { FormsModule } from '@angular/forms';
import { RequestExecutionService } from '../../services/request-execution.service';
import { ToastService } from '../../services/toast.service';
import { WorkspaceStateService } from '../../services/workspace-state.service';
import { APP_BRIDGE } from '../../services/app-bridge.contract';
import { WorkspaceFolderService } from './workspace-folder.service';
import { treeRows, type TreeRow } from './workspace-tree.logic';

export interface WorkspaceRequestRef { path: string; index: number }

@Component({
  selector: 'app-workspace-sidebar',
  imports: [FormsModule],
  changeDetection: ChangeDetectionStrategy.OnPush,
  templateUrl: './workspace-sidebar.component.html',
  styleUrls: ['./workspace-sidebar.component.scss'],
})
export class WorkspaceSidebarComponent {
  readonly workspace = inject(WorkspaceFolderService);
  private readonly ws = inject(WorkspaceStateService);
  private readonly reqExec = inject(RequestExecutionService);
  private readonly toast = inject(ToastService);
  private readonly bridge = inject(APP_BRIDGE);

  readonly requestSelect = output<WorkspaceRequestRef>();
  readonly requestRun = output<WorkspaceRequestRef>();

  readonly query = signal('');
  readonly creating = signal(false);
  private readonly toggled = signal<ReadonlySet<string>>(new Set());
  readonly rows = computed(() => treeRows(this.workspace.files(), this.toggled(), this.query()));
  readonly currentPath = computed(() => this.ws.currentFileView().filePath);
  readonly busy = this.reqExec.isRequestRunningSignal;

  private readonly nameInput = viewChild<ElementRef<HTMLInputElement>>('newName');

  constructor() {
    effect(() => this.nameInput()?.nativeElement.focus());
    void this.workspace.refresh();
  }

  /** Picks up files changed elsewhere, such as by git. */
  @HostListener('window:focus')
  onFocus(): void {
    void this.workspace.refresh();
  }

  toggle(row: TreeRow): void {
    const next = new Set(this.toggled());
    if (!next.delete(row.id)) next.add(row.id);
    this.toggled.set(next);
  }

  async activate(row: TreeRow): Promise<void> {
    if (row.kind === 'request') {
      this.requestSelect.emit({ path: row.path, index: row.request.index });
      return;
    }
    if (row.kind === 'file') {
      // The current file folds; any other one opens and unfolds.
      const isCurrent = this.currentPath() === row.path;
      if (isCurrent || !row.open) this.toggle(row);
      if (!isCurrent) await this.open(row.path);
      return;
    }
    this.toggle(row);
  }

  private async open(path: string): Promise<void> {
    try {
      await this.ws.openPath(path);
    } catch (e: any) {
      this.toast.error(`Could not open the file: ${e?.message || e}`);
    }
  }

  reveal(path: string): void {
    this.bridge.revealInFinder(path).catch((e) => this.toast.error(`Could not show the file: ${e?.message || e}`));
  }

  onTreeKey(event: KeyboardEvent, row: TreeRow): void {
    const item = event.currentTarget as HTMLElement;
    const move = (element: Element | null | undefined) => (element?.querySelector('.tree__main') as HTMLElement | null)?.focus();
    const li = item.closest('li');
    const open = row.kind !== 'request' && row.open;
    if (event.key === 'ArrowDown') move(li?.nextElementSibling);
    else if (event.key === 'ArrowUp') move(li?.previousElementSibling);
    else if (event.key === 'ArrowRight' && row.kind !== 'request' && !open) this.toggle(row);
    else if (event.key === 'ArrowLeft' && open) this.toggle(row);
    else return;
    event.preventDefault();
  }

  async create(input: HTMLInputElement): Promise<void> {
    const name = input.value.trim();
    if (!name) {
      this.creating.set(false);
      return;
    }
    try {
      await this.workspace.createFile(name);
      this.creating.set(false);
    } catch (e: any) {
      this.toast.error(`Could not create the file: ${e?.message || e}`);
      input.focus();
    }
  }
}
