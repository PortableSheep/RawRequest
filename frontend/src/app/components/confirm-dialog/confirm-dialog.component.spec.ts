import { TestBed } from '@angular/core/testing';
import { ConfirmDialogService } from '../../services/confirm-dialog.service';
import { ConfirmDialogComponent } from './confirm-dialog.component';

describe('ConfirmDialogComponent', () => {
  it('starts on the confirm button and lets Enter act on the focused one', async () => {
    const fixture = TestBed.createComponent(ConfirmDialogComponent);
    document.body.appendChild(fixture.nativeElement);
    const service = TestBed.inject(ConfirmDialogService);
    const answer = service.ask({ title: 'Delete?', message: 'm', confirmLabel: 'Delete' });
    fixture.detectChanges();
    await fixture.whenStable();
    expect(document.activeElement?.textContent?.trim()).toBe('Delete');

    // Enter on a button is a click in the browser; the document must not add its own.
    document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter' }));
    expect(service.current()).not.toBeNull();
    document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' }));
    await expect(answer).resolves.toBe('cancel');
    fixture.nativeElement.remove();
  });
});
