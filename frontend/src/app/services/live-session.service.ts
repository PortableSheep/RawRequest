import { Injectable, computed, inject, signal } from '@angular/core';
import type { StreamMessage } from '../models/http.models';
import { HttpService } from './http.service';

const MAX_MESSAGES = 2000;

/** Collects what an open WebSocket or streaming response sends. */
@Injectable({ providedIn: 'root' })
export class LiveSessionService {
  private readonly http = inject(HttpService);
  private requestId = '';

  readonly messages = signal<StreamMessage[]>([]);
  /** A WebSocket or streaming response is open. */
  readonly connected = signal(false);
  /** Messages can be sent too; streaming responses only receive. */
  readonly canSend = signal(false);
  readonly dropped = signal(0);
  readonly active = computed(() => this.messages().length > 0);

  constructor() {
    this.http.stream$.subscribe(({ requestId, ...message }) => {
      if (requestId !== this.requestId) {
        this.reset();
        this.requestId = requestId;
      }
      if (message.kind === 'open' || message.kind === 'close') {
        this.connected.set(message.kind === 'open');
        this.canSend.set(message.kind === 'open' && !!message.interactive);
      }
      this.messages.update((list) => {
        const next = [...list, message];
        const extra = next.length - MAX_MESSAGES;
        if (extra > 0) this.dropped.update((n) => n + extra);
        return extra > 0 ? next.slice(extra) : next;
      });
    });
  }

  reset(): void {
    this.requestId = '';
    this.messages.set([]);
    this.connected.set(false);
    this.canSend.set(false);
    this.dropped.set(0);
  }

  async send(text: string): Promise<void> {
    await this.http.sendMessage(this.requestId, text);
  }
}
