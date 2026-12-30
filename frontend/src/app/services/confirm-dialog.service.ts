import { Injectable, signal } from '@angular/core';

export type ConfirmDialogResult = 'confirm' | 'cancel' | 'extra';

export interface ConfirmDialogRequest {
  title: string;
  message: string;
  confirmLabel?: string;
  cancelLabel?: string;
  /** Optional third action (e.g. "Don't save"). Rendered as a neutral button. */
  extraLabel?: string;
  danger?: boolean;
  /** For messages that only need to be acknowledged. */
  hideCancel?: boolean;
  /** Optional HTML-safe detail lines rendered under the message. */
  detail?: string;
}

interface PendingConfirm extends ConfirmDialogRequest {
  resolve: (result: ConfirmDialogResult) => void;
}

/**
 * In-app replacement for window.confirm(). Renders a single
 * <app-confirm-dialog> (mounted in AppComponent) and resolves a Promise with
 * the user's choice, so callers can `await` a modal instead of blocking on a
 * native dialog.
 */
@Injectable({ providedIn: 'root' })
export class ConfirmDialogService {
  private readonly pending = signal<PendingConfirm | null>(null);

  readonly current = this.pending.asReadonly();

  ask(request: ConfirmDialogRequest): Promise<ConfirmDialogResult> {
    // Only one dialog fits. Whoever asked first must still get an answer.
    this.resolve('cancel');
    return new Promise((resolve) => {
      this.pending.set({ ...request, resolve });
    });
  }

  resolve(result: ConfirmDialogResult): void {
    const p = this.pending();
    this.pending.set(null);
    p?.resolve(result);
  }
}
