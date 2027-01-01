import { ChangeDetectionStrategy, Component, ElementRef, HostListener, Injector, afterNextRender, computed, effect, inject, output, signal, viewChild } from '@angular/core';
import { FormsModule } from '@angular/forms';
import { ConfirmDialogService } from '../../services/confirm-dialog.service';
import { RequestExecutionService } from '../../services/request-execution.service';
import { ToastService } from '../../services/toast.service';
import { WorkspaceStateService } from '../../services/workspace-state.service';
import { APP_BRIDGE } from '../../services/app-bridge.contract';
import { basename } from '../../utils/path';
import { WorkspaceFolderService } from './workspace-folder.service';
import { gitMarker, joinFolder, menuItems, parentFolder, stemLength, trashMessage, type FileAction } from './workspace-files.logic';
import { WorkspaceRowMenuComponent } from './workspace-row-menu.component';
import { treeRows, type TreeRow } from './workspace-tree.logic';

export interface WorkspaceRequestRef { path: string; index: number }

type MenuRow = Extract<TreeRow, { kind: 'file' | 'folder' }>;
type EditKind = 'rename' | 'move' | 'newFile' | 'newFolder';
/** The text field that stands in for a row while it is renamed, moved or given a child. */
interface RowEdit { row: MenuRow; kind: EditKind; value: string; label: string; select: number }

@Component({
  selector: 'app-workspace-sidebar',
  imports: [FormsModule, WorkspaceRowMenuComponent],
  changeDetection: ChangeDetectionStrategy.OnPush,
  templateUrl: './workspace-sidebar.component.html',
  styleUrls: ['./workspace-sidebar.component.scss'],
})
export class WorkspaceSidebarComponent {
  readonly workspace = inject(WorkspaceFolderService);
  private readonly ws = inject(WorkspaceStateService);
  private readonly reqExec = inject(RequestExecutionService);
  private readonly toast = inject(ToastService);
  private readonly confirm = inject(ConfirmDialogService);
  private readonly bridge = inject(APP_BRIDGE);
  private readonly host = inject<ElementRef<HTMLElement>>(ElementRef);
  private readonly injector = inject(Injector);

  readonly requestSelect = output<WorkspaceRequestRef>();
  readonly requestRun = output<WorkspaceRequestRef>();

  readonly query = signal('');
  readonly creating = signal<'' | 'file' | 'folder'>('');
  private readonly toggled = signal<ReadonlySet<string>>(new Set());
  readonly rows = computed(() => treeRows(this.workspace.files(), this.toggled(), this.query(), { folders: this.workspace.folders(), git: this.workspace.gitStatus() }));
  readonly currentPath = computed(() => this.ws.currentFileView().filePath);
  readonly busy = this.reqExec.isRequestRunningSignal;

  readonly menu = signal<{ row: MenuRow; x: number; y: number } | null>(null);
  readonly menuItems = computed(() => menuItems(this.menu()?.row.kind ?? 'file'));
  readonly edit = signal<RowEdit | null>(null);
  readonly menuId = computed(() => this.menu()?.row.id);
  readonly editId = computed(() => this.edit()?.row.id);
  readonly gitMarker = gitMarker;

  private readonly nameInput = viewChild<ElementRef<HTMLInputElement>>('newName');
  private readonly editInput = viewChild<ElementRef<HTMLInputElement>>('editName');

  constructor() {
    effect(() => this.nameInput()?.nativeElement.focus());
    effect(() => {
      const input = this.editInput()?.nativeElement;
      input?.focus();
      input?.setSelectionRange(0, this.edit()?.select ?? 0);
    });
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

  onTreeKey(event: KeyboardEvent, row: TreeRow): void {
    const item = event.currentTarget as HTMLElement;
    const move = (element: Element | null | undefined) => (element?.querySelector('.tree__main') as HTMLElement | null)?.focus();
    const li = item.closest('li');
    const open = row.kind !== 'request' && row.open;
    if (event.key === 'ArrowDown') move(li?.nextElementSibling);
    else if (event.key === 'ArrowUp') move(li?.previousElementSibling);
    else if (event.key === 'ArrowRight' && row.kind !== 'request' && !open) this.toggle(row);
    else if (event.key === 'ArrowLeft' && open) this.toggle(row);
    else if (event.key === 'F2' && row.kind === 'file') this.act('rename', row);
    else return;
    event.preventDefault();
  }

  /** Opens the row's menu at the pointer, or below the button that asked for it. */
  openMenu(event: MouseEvent, row: TreeRow): void {
    if (row.kind === 'request') return;
    event.preventDefault();
    event.stopPropagation();
    const box = (event.currentTarget as HTMLElement).getBoundingClientRect();
    const atPointer = event.type === 'contextmenu' && (event.clientX || event.clientY);
    this.menu.set({ row, x: atPointer ? event.clientX : box.left, y: atPointer ? event.clientY : box.bottom });
  }

  closeMenu(): void {
    const row = this.menu()?.row;
    this.menu.set(null);
    if (row) this.focusRow(row.id);
  }

  chooseFromMenu(action: FileAction): void {
    const row = this.menu()?.row;
    this.menu.set(null);
    if (row) this.act(action, row);
  }

  act(action: FileAction, row: MenuRow): void {
    if (row.kind === 'folder') {
      if (action !== 'newFile' && action !== 'newFolder') return;
      const what = action === 'newFile' ? 'file' : 'folder';
      this.edit.set({ row, kind: action, value: '', label: `Name of the new ${what} in ${row.folder}`, select: 0 });
      return;
    }
    const name = basename(row.name);
    if (action === 'rename') this.edit.set({ row, kind: 'rename', value: name, label: `New name for ${name}`, select: stemLength(name) });
    else if (action === 'move') {
      const folder = parentFolder(row.name);
      this.edit.set({ row, kind: 'move', value: folder, label: `Folder to move ${name} to; empty for the top`, select: folder.length });
    } else if (action === 'duplicate') void this.attempt('duplicate the file', () => this.workspace.duplicate(row.path));
    else if (action === 'delete') void this.delete(row.path, name);
    else if (action === 'reveal') void this.attempt('show the file', () => this.bridge.revealInFinder(row.path));
  }

  async submitEdit(input: HTMLInputElement): Promise<void> {
    const edit = this.edit();
    if (!edit) return;
    const value = input.value.trim();
    const { row, kind } = edit;
    if (!value && kind !== 'move') return this.cancelEdit();
    const done = await this.attempt(`${{ rename: 'rename', move: 'move', newFile: 'create', newFolder: 'create' }[kind]} it`, async () => {
      if (row.kind === 'folder') {
        const name = joinFolder(row.folder, value);
        return kind === 'newFile' ? this.workspace.createFile(name) : this.workspace.createFolder(name);
      }
      return kind === 'rename' ? this.workspace.rename(row.path, value) : this.workspace.move(row.path, value);
    });
    // A refused name stays in the field so that it can be corrected.
    if (!done) return input.focus();
    this.edit.set(null);
    if (typeof done.value === 'string') this.focusRow(done.value);
    else this.focusRow(row.id);
  }

  cancelEdit(): void {
    const edit = this.edit();
    if (!edit) return;
    this.edit.set(null);
    this.focusRow(edit.row.id);
  }

  private async delete(path: string, name: string): Promise<void> {
    const open = this.workspace.isOpen(path);
    const answer = await this.confirm.ask({
      title: `Delete ${name}?`,
      message: `It is moved to the trash, so it can be put back.${open ? ' Its tab stays open as an unsaved file.' : ''}`,
      detail: path,
      confirmLabel: 'Delete',
      danger: true,
    });
    if (answer !== 'confirm') return this.focusRow(path);
    const trashed = await this.attempt('delete the file', () => this.workspace.remove(path));
    if (trashed) this.toast.success(trashMessage(name, String(trashed.value)));
  }

  /** Runs a change and reports a failure; null when it failed. */
  private async attempt<T>(what: string, change: () => Promise<T>): Promise<{ value: T } | null> {
    try {
      return { value: await change() };
    } catch (e: any) {
      this.toast.error(`Could not ${what}: ${e?.message || e}`);
      return null;
    }
  }

  private focusRow(id: string): void {
    afterNextRender(() => {
      const rows = Array.from(this.host.nativeElement.querySelectorAll<HTMLElement>('li[data-row]'));
      rows.find((li) => li.dataset['row'] === id)?.querySelector<HTMLElement>('.tree__main')?.focus();
    }, { injector: this.injector });
  }

  async create(input: HTMLInputElement): Promise<void> {
    const name = input.value.trim();
    const kind = this.creating();
    if (!name) {
      this.creating.set('');
      return;
    }
    try {
      await (kind === 'folder' ? this.workspace.createFolder(name) : this.workspace.createFile(name));
      this.creating.set('');
    } catch (e: any) {
      this.toast.error(`Could not create the ${kind || 'file'}: ${e?.message || e}`);
      input.focus();
    }
  }
}
