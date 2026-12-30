import { Component, HostListener, inject } from '@angular/core';
import { CommonModule } from '@angular/common';
import { ConfirmDialogService } from '../../services/confirm-dialog.service';
import { FocusTrapDirective } from '../../directives/focus-trap.directive';
import { IconComponent } from '../icon/icon.component';

@Component({
  selector: 'app-confirm-dialog',
  standalone: true,
  imports: [CommonModule, FocusTrapDirective, IconComponent],
  templateUrl: './confirm-dialog.component.html',
  styleUrls: ['./confirm-dialog.component.scss']
})
export class ConfirmDialogComponent {
  readonly dialog = inject(ConfirmDialogService);

  @HostListener('document:keydown.escape')
  handleEscape(): void {
    if (this.dialog.current()) {
      this.dialog.resolve('cancel');
    }
  }

  @HostListener('document:keydown.enter')
  handleEnter(): void {
    if (this.dialog.current()) {
      this.dialog.resolve('confirm');
    }
  }
}
