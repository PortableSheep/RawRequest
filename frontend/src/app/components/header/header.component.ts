import { afterRenderEffect, ChangeDetectionStrategy, Component, computed, ElementRef, HostListener, inject, viewChild } from '@angular/core';

import { FormsModule } from '@angular/forms';
import { ThemeService } from '../../services/theme.service';
import { WorkspaceStateService } from '../../services/workspace-state.service';
import { PanelVisibilityService } from '../../services/panel-visibility.service';
import { FileSaveService } from '../../services/file-save.service';
import { ConfirmDialogService } from '../../services/confirm-dialog.service';
import { ToastService } from '../../services/toast.service';
import { StartupService } from '../../services/startup.service';
import { MockServerService } from '../../services/mock-server.service';
import { DiagnosticLoggerService } from '../../services/diagnostic-logger.service';
import { isFileDirty } from '../../utils/file-tab-utils';
import { shortcutHint, getVisibleShortcuts, formatKeyCombo } from '../../logic/app/shortcut-catalog';
import type { ImportSource } from '../../services/workspace-facade.service';
import { WorkspaceFolderService } from '../../features/workspace';
import { IconComponent } from '../icon/icon.component';

@Component({
  selector: 'app-header',
  imports: [FormsModule, IconComponent],
  templateUrl: './header.component.html',
  styleUrls: ['./header.component.scss'],
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class HeaderComponent {
  private readonly theme = inject(ThemeService);
  readonly ws = inject(WorkspaceStateService);
  readonly panels = inject(PanelVisibilityService);
  private readonly fileSave = inject(FileSaveService);
  private readonly confirm = inject(ConfirmDialogService);
  private readonly toast = inject(ToastService);
  readonly startup = inject(StartupService);
  readonly workspace = inject(WorkspaceFolderService);
  private readonly mockServer = inject(MockServerService);
  private readonly diagnostics = inject(DiagnosticLoggerService);

  private readonly tabList = viewChild<ElementRef<HTMLElement>>('tabList');
  private readonly keepActiveTabVisible = afterRenderEffect(() => {
    const tab = this.tabList()?.nativeElement.children[this.ws.currentFileIndex()];
    this.ws.files();
    tab?.scrollIntoView?.({ block: 'nearest', inline: 'nearest' });
  });

  readonly mockServerRunning = computed(() => this.mockServer.status().running);

  readonly shortcutHint = shortcutHint;

  draggingIndex: number | null = null;
  dragOverIndex: number | null = null;

  // Context menu state
  contextMenu = {
    show: false,
    x: 0,
    y: 0,
    tabIndex: -1,
    filePath: ''
  };

  // Save menu state (for the split Save button)
  saveMenu = {
    show: false,
    x: 0,
    y: 0
  };

  // Overflow menu state (kebab)
  moreMenu = {
    show: false,
    x: 0,
    y: 0
  };

  // Shortcuts help popover state
  shortcutsHelp = {
    show: false,
    x: 0,
    y: 0
  };
  readonly visibleShortcuts = getVisibleShortcuts();
  readonly formatKeyCombo = formatKeyCombo;

  @HostListener('document:keydown.escape')
  handleEscape(): void {
    this.closeSaveMenu();
    this.closeMoreMenu();
    this.closeContextMenu();
    this.closeShortcutsHelp();
  }

  @HostListener('document:mousedown', ['$event'])
  handleDocumentMouseDown(event: MouseEvent): void {
    const target = event.target as HTMLElement | null;
    if (!target) return;

    if (this.moreMenu.show && !target.closest('.rr-menu--more') && !target.closest('.rr-kebab')) {
      this.closeMoreMenu();
    }

    if (this.saveMenu.show && !target.closest('.rr-menu--save') && !target.closest('.rr-split-btn')) {
      this.closeSaveMenu();
    }

    if (this.contextMenu.show && !target.closest('.rr-menu--context') && !target.closest('.rr-tab')) {
      this.closeContextMenu();
    }

    if (this.shortcutsHelp.show && !target.closest('.rr-menu--shortcuts') && !target.closest('.rr-shortcuts-btn')) {
      this.closeShortcutsHelp();
    }
  }

  toggleSaveMenu(event: MouseEvent): void {
    event.preventDefault();
    event.stopPropagation();

    // Don't allow multiple menus at once.
    this.closeContextMenu();
    this.closeMoreMenu();
    this.closeShortcutsHelp();

    if (this.saveMenu.show) {
      this.closeSaveMenu();
      return;
    }

    const target = event.currentTarget as HTMLElement | null;
    if (!target) {
      return;
    }

    const rect = target.getBoundingClientRect();
    const menuWidth = 180;
    const padding = 10;
    const x = Math.min(Math.max(rect.right - menuWidth, padding), window.innerWidth - menuWidth - padding);
    const y = rect.bottom + 6;

    this.saveMenu = { show: true, x, y };
  }

  closeSaveMenu(): void {
    this.saveMenu.show = false;
  }

  handleSaveClick(): void {
    void this.fileSave.saveCurrentFile();
    this.closeSaveMenu();
  }

  handleSaveAsClick(): void {
    void this.fileSave.saveCurrentFileAs();
    this.closeSaveMenu();
  }

  toggleMoreMenu(event: MouseEvent): void {
    event.preventDefault();
    event.stopPropagation();

    this.closeContextMenu();
    this.closeSaveMenu();
    this.closeShortcutsHelp();

    if (this.moreMenu.show) {
      this.closeMoreMenu();
      return;
    }

    const target = event.currentTarget as HTMLElement | null;
    if (!target) {
      return;
    }

    const rect = target.getBoundingClientRect();
    const menuWidth = 220;
    const padding = 10;
    const x = Math.min(Math.max(rect.right - menuWidth, padding), window.innerWidth - menuWidth - padding);
    const y = rect.bottom + 6;

    this.moreMenu = { show: true, x, y };
  }

  closeMoreMenu(): void {
    this.moreMenu.show = false;
  }

  toggleShortcutsHelp(event: MouseEvent): void {
    event.preventDefault();
    event.stopPropagation();

    this.closeContextMenu();
    this.closeSaveMenu();
    this.closeMoreMenu();

    if (this.shortcutsHelp.show) {
      this.closeShortcutsHelp();
      return;
    }

    const target = event.currentTarget as HTMLElement | null;
    if (!target) return;

    const rect = target.getBoundingClientRect();
    const menuWidth = 240;
    const padding = 10;
    const x = Math.min(Math.max(rect.right - menuWidth, padding), window.innerWidth - menuWidth - padding);
    const y = rect.bottom + 6;

    this.shortcutsHelp = { show: true, x, y };
  }

  closeShortcutsHelp(): void {
    this.shortcutsHelp.show = false;
  }

  handleOpenExamplesClick(): void {
    void this.openExamplesFile();
    this.closeMoreMenu();
  }

  handleOpenMockDemoClick(): void {
    void this.openMockDemoFile();
    this.closeMoreMenu();
  }

  handleDonateClick(): void {
    this.panels.showDonationModal.set(true);
    this.closeMoreMenu();
  }

  async handleExportDiagnosticsClick(): Promise<void> {
    this.closeMoreMenu();
    try {
      const path = await this.diagnostics.exportLogs();
      if (path) {
        this.toast.success(`Diagnostic logs exported successfully to: ${path}`);
      }
    } catch (err: any) {
      if (err !== "no path selected" && err?.message !== "no path selected" && err?.message !== "SaveFileDialog cancelled") {
        this.toast.error(`Failed to export logs: ${err?.message || err}`);
      }
    }
  }

  handleToggleThemeClick(): void {
    this.toggleTheme();
    this.closeMoreMenu();
  }

  handleMockServerClick(): void {
    this.panels.openConsole('mock');
  }

  handleMockServerClickFromMenu(): void {
    this.handleMockServerClick();
    this.closeMoreMenu();
  }

  handleSecretsClick(): void {
    this.panels.openSecretsModal();
  }

  handleSecretsClickFromMenu(): void {
    this.panels.openSecretsModal();
    this.closeMoreMenu();
  }

  handleOutlineClickFromMenu(): void {
    this.panels.toggleOutlinePanel();
    this.closeMoreMenu();
  }

  handleSearchRequestsClickFromMenu(): void {
    this.panels.toggleCommandPalette();
    this.closeMoreMenu();
  }

  handleHistoryClickFromMenu(): void {
    this.panels.toggleHistory();
    this.closeMoreMenu();
  }

  handleContextMenu(event: MouseEvent, index: number) {
    event.preventDefault();
    event.stopPropagation();
    
    const file = this.ws.files()[index];
    this.contextMenu = {
      show: true,
      x: event.clientX,
      y: event.clientY,
      tabIndex: index,
      filePath: file?.filePath || ''
    };
  }

  closeContextMenu() {
    this.contextMenu.show = false;
  }

  handleRevealInFinder() {
    if (this.contextMenu.tabIndex >= 0) {
      void this.revealInFinder(this.contextMenu.tabIndex);
    }
    this.closeContextMenu();
  }

  closeTab() {
    if (this.contextMenu.tabIndex >= 0) {
      void this.requestCloseTab(this.contextMenu.tabIndex);
    }
    this.closeContextMenu();
  }

  closeOtherTabs() {
    if (this.contextMenu.tabIndex >= 0) {
      void this.requestCloseOtherTabs(this.contextMenu.tabIndex);
    }
    this.closeContextMenu();
  }

  /**
   * Close a tab, prompting first when it has unsaved changes.
   * Offers Save & close / Don't save / Cancel via the in-app confirm dialog.
   */
  async requestCloseTab(index: number): Promise<void> {
    // While a request runs, tabs are locked — delegate so the user gets the
    // "locked" toast instead of an unsaved-changes prompt.
    if (this.ws.tabsLocked()) {
      this.ws.closeTab(index);
      return;
    }
    const file = this.ws.files()[index];
    if (file && isFileDirty(file)) {
      const result = await this.confirm.ask({
        title: 'Unsaved changes',
        message: `"${file.displayName || file.name || 'Untitled'}" has unsaved changes. What do you want to do?`,
        confirmLabel: 'Save & close',
        cancelLabel: 'Cancel',
        extraLabel: "Don't save",
        danger: true,
      });
      if (result === 'cancel') return;
      if (result === 'confirm') {
        const saved = await this.fileSave.saveFileAtIndex(index);
        if (saved !== 'saved') return;
      }
    }
    this.ws.closeTab(index);
  }

  /** Close every tab except keepIndex, saving/prompting for dirty ones first. */
  async requestCloseOtherTabs(keepIndex: number): Promise<void> {
    if (this.ws.tabsLocked()) {
      this.ws.closeOtherTabs(keepIndex);
      return;
    }
    const files = this.ws.files();
    const dirtyOthers = files
      .map((f, i) => ({ f, i }))
      .filter(({ f, i }) => i !== keepIndex && isFileDirty(f));

    if (dirtyOthers.length > 0) {
      const names = dirtyOthers
        .map(({ f }) => f.displayName || f.name || 'Untitled')
        .slice(0, 3)
        .join(', ');
      const more = dirtyOthers.length > 3 ? ` and ${dirtyOthers.length - 3} more` : '';
      const result = await this.confirm.ask({
        title: 'Unsaved changes',
        message: `${dirtyOthers.length} tab${dirtyOthers.length === 1 ? '' : 's'} with unsaved changes will be closed: ${names}${more}.`,
        confirmLabel: 'Save & close all',
        cancelLabel: 'Cancel',
        extraLabel: "Don't save",
        danger: true,
      });
      if (result === 'cancel') return;
      if (result === 'confirm') {
        for (const { i } of dirtyOthers) {
          const saved = await this.fileSave.saveFileAtIndex(i);
          if (saved !== 'saved') return;
        }
      }
    }
    this.ws.closeOtherTabs(keepIndex);
  }

  handleTabDragStart(event: DragEvent, index: number) {
    this.draggingIndex = index;
    if (event.dataTransfer) {
      event.dataTransfer.effectAllowed = 'move';
      event.dataTransfer.setData('text/plain', index.toString());
    }
  }

  handleTabDragOver(event: DragEvent, index: number) {
    if (this.draggingIndex === null) {
      return;
    }
    event.preventDefault();
    if (index === this.draggingIndex) {
      this.dragOverIndex = null;
    } else {
      this.dragOverIndex = index;
    }
    if (event.dataTransfer) {
      event.dataTransfer.dropEffect = 'move';
    }
  }

  handleTabDrop(event: DragEvent, index: number) {
    if (this.draggingIndex === null) {
      return;
    }
    event.preventDefault();
    const fromIndex = this.draggingIndex;
    this.resetDragState();
    if (fromIndex === index) {
      return;
    }
    this.ws.reorderTabs(fromIndex, index);
  }

  handleTabStripDragOver(event: DragEvent) {
    if (this.draggingIndex === null) {
      return;
    }
    event.preventDefault();
    if (event.dataTransfer) {
      event.dataTransfer.dropEffect = 'move';
    }
  }

  handleTabStripDrop(event: DragEvent) {
    if (this.draggingIndex === null) {
      return;
    }
    event.preventDefault();
    const filesCount = this.ws.files().length;
    if (!filesCount) {
      this.resetDragState();
      return;
    }
    const fromIndex = this.draggingIndex;
    const toIndex = filesCount - 1;
    this.resetDragState();
    if (fromIndex === toIndex) {
      return;
    }
    this.ws.reorderTabs(fromIndex, toIndex);
  }

  handleTabDragEnd() {
    this.resetDragState();
  }

  toggleTheme(): void {
    this.theme.toggle();
  }

  isDarkTheme(): boolean {
    return this.theme.resolvedTheme() === 'dark';
  }

  async openFile(): Promise<void> {
    try {
      await this.ws.openFilesFromDisk();
    } catch (error) {
      console.error("Failed to open file dialog:", error);
      const input = document.createElement("input");
      input.type = "file";
      input.accept = ".http";
      input.multiple = true;
      input.onchange = (event) => {
        const files = (event.target as HTMLInputElement).files;
        if (files) {
          for (let i = 0; i < files.length; i++) {
            const file = files[i];
            const reader = new FileReader();
            reader.onload = (e) => {
              this.ws.addFileFromContent(file.name, e.target?.result as string);
            };
            reader.readAsText(file);
          }
        }
      };
      input.click();
    }
  }

  async revealInFinder(index: number): Promise<void> {
    try {
      await this.ws.revealInFinder(index);
    } catch (error: any) {
      if (error?.message?.includes('not been saved')) {
        this.toast.info("This file has not been saved to disk yet.");
      } else {
        console.error("Failed to reveal file:", error);
        this.toast.error("Failed to reveal file in Finder.");
      }
    }
  }

  async importCollection(source: ImportSource): Promise<void> {
    this.closeMoreMenu();
    try {
      const result = await this.ws.importCollection(source);
      if (!result) return;
      const files = result.count === 1 ? 'a file' : `${result.count} files`;
      if (!result.warnings.length) {
        this.toast.success(`Imported as ${files}`);
        return;
      }
      await this.confirm.ask({
        title: 'Imported, with some changes',
        message: 'These parts need your attention:',
        detail: result.warnings.map((w) => `• ${w}`).join('\n'),
        confirmLabel: 'OK',
        hideCancel: true,
      });
    } catch (err: any) {
      console.error('Import failed:', err);
      this.toast.error('Import failed: ' + (err?.message || err));
    }
  }

  async openExamplesFile(): Promise<void> {
    try {
      await this.ws.openExamplesFile();
    } catch (error) {
      console.error("Failed to open examples file:", error);
      this.toast.error("Failed to open examples file.");
    }
  }

  async openMockDemoFile(): Promise<void> {
    try {
      await this.ws.openMockDemoFile();
    } catch (error) {
      console.error("Failed to open mock demo file:", error);
      this.toast.error("Failed to open mock demo file.");
    }
  }

  private resetDragState() {
    this.draggingIndex = null;
    this.dragOverIndex = null;
  }
}
