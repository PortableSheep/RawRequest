import { Component, inject } from '@angular/core';
import type { HistoryItem } from '../../models/http.models';
import { WorkspaceStateService } from '../../services/workspace-state.service';
import { PanelVisibilityService } from '../../services/panel-visibility.service';
import { ConfirmDialogService } from '../../services/confirm-dialog.service';
import { ToastService } from '../../services/toast.service';
import { IconComponent } from '../icon/icon.component';

@Component({
  selector: 'app-history-sidebar',
  standalone: true,
  imports: [IconComponent],
  templateUrl: './history-sidebar.component.html',
  styleUrls: ['./history-sidebar.component.scss']
})
export class HistorySidebarComponent {
  readonly ws = inject(WorkspaceStateService);
  readonly panels = inject(PanelVisibilityService);
  private readonly confirm = inject(ConfirmDialogService);
  private readonly toast = inject(ToastService);

  constructor() {}

  viewHistory(item: HistoryItem): void {
    this.ws.selectedHistoryItem.set(item);
    this.panels.showHistoryModal.set(true);
  }

  async clearHistory(): Promise<void> {
    const count = this.ws.history().length;
    if (!count) return;
    const result = await this.confirm.ask({
      title: 'Clear history?',
      message: `Delete all ${count} stored ${count === 1 ? 'entry' : 'entries'} for the current file? This cannot be undone.`,
      confirmLabel: 'Clear history',
      cancelLabel: 'Cancel',
      danger: true,
    });
    if (result !== 'confirm') return;
    try {
      await this.ws.clearCurrentFileHistory();
      this.ws.selectedHistoryItem.set(null);
      this.panels.showHistoryModal.set(false);
      this.toast.success('History cleared');
    } catch (error) {
      console.error('Failed to clear history', error);
      this.toast.error('Failed to clear history');
    }
  }

  formatTime(date: Date): string {
    const now = new Date();
    const diff = now.getTime() - date.getTime();
    const seconds = Math.floor(diff / 1000);
    const minutes = Math.floor(seconds / 60);
    const hours = Math.floor(minutes / 60);
    
    // For very recent items, round to nearest 5 seconds to reduce change frequency
    if (seconds < 60) {
      const roundedSeconds = Math.floor(seconds / 5) * 5;
      return `${roundedSeconds}s ago`;
    }
    
    if (minutes < 60) return `${minutes}m ago`;
    if (hours < 24) return `${hours}h ago`;
    return date.toLocaleDateString();
  }

}
