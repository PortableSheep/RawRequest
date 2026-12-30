import { Injectable, signal, computed } from '@angular/core';

export interface Toast {
  id: number;
  message: string;
  type: 'success' | 'error' | 'info';
  exiting?: boolean;
}

/** Max simultaneously visible toasts; oldest are dismissed when exceeded. */
const MAX_TOASTS = 4;
/** Errors stay a bit longer so they can actually be read. */
const ERROR_DURATION_MS = 6000;

@Injectable({
  providedIn: 'root'
})
export class ToastService {
  private _toasts = signal<Toast[]>([]);
  private _idCounter = 0;
  private readonly timers = new Map<number, ReturnType<typeof setTimeout>>();

  readonly toasts = computed(() => this._toasts());

  success(message: string, duration = 3000): void {
    this.show(message, 'success', duration);
  }

  error(message: string, duration = ERROR_DURATION_MS): void {
    this.show(message, 'error', duration);
  }

  info(message: string, duration = 3000): void {
    this.show(message, 'info', duration);
  }

  private show(message: string, type: Toast['type'], duration: number): void {
    const id = ++this._idCounter;
    const toast: Toast = { id, message, type };

    this._toasts.update(toasts => {
      const next = [...toasts, toast];
      // Cap the stack: drop the oldest entries (and their timers).
      while (next.length > MAX_TOASTS) {
        const removed = next.shift()!;
        const timer = this.timers.get(removed.id);
        if (timer) {
          clearTimeout(timer);
          this.timers.delete(removed.id);
        }
      }
      return next;
    });

    this.timers.set(id, setTimeout(() => this.dismiss(id), duration));
  }

  dismiss(id: number): void {
    const timer = this.timers.get(id);
    if (timer) {
      clearTimeout(timer);
      this.timers.delete(id);
    }

    // Mark as exiting for animation
    this._toasts.update(toasts =>
      toasts.map(t => t.id === id ? { ...t, exiting: true } : t)
    );

    // Remove after animation completes
    setTimeout(() => {
      this._toasts.update(toasts => toasts.filter(t => t.id !== id));
    }, 200);
  }

  dismissAll(): void {
    for (const id of [...this.timers.keys()]) {
      this.dismiss(id);
    }
  }
}
