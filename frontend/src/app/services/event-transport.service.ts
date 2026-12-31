import { Injectable, inject } from '@angular/core';
import { EventsOn } from '@wailsjs/runtime/runtime';
import { ServiceConnectionService } from './service-connection.service';

type EventHandler = (payload: any) => void;
type TransportMode = 'auto' | 'wails' | 'service';

@Injectable({
  providedIn: 'root'
})
export class EventTransportService {
  private readonly service = inject(ServiceConnectionService);
  private source: EventSource | null = null;
  private connecting = false;
  private readonly handlers = new Map<string, Set<EventHandler>>();

  private hasWailsRuntime(): boolean {
    const g: any = globalThis as any;
    return !!g?.runtime;
  }

  private resolveTransport(requested: TransportMode): TransportMode {
    return requested === 'auto' ? 'service' : requested;
  }

  on(event: string, callback: EventHandler, mode: TransportMode = 'auto'): () => void {
    if (!event || typeof callback !== 'function') {
      return () => {};
    }

    const transport = this.resolveTransport(mode);
    if (transport === 'service') {
      return this.subscribeServiceEvent(event, callback);
    }

    if (!this.hasWailsRuntime()) {
      return () => {};
    }
    return EventsOn(event, callback);
  }

  private subscribeServiceEvent(event: string, callback: EventHandler): () => void {
    if (typeof EventSource === 'undefined') {
      return () => {};
    }

    void this.ensureServiceStream();

    let set = this.handlers.get(event);
    if (!set) {
      set = new Set<EventHandler>();
      this.handlers.set(event, set);
    }
    set.add(callback);

    return () => {
      const current = this.handlers.get(event);
      if (!current) {
        return;
      }
      current.delete(callback);
      if (current.size === 0) {
        this.handlers.delete(event);
      }
      this.closeServiceStreamIfUnused();
    };
  }

  private async ensureServiceStream(): Promise<void> {
    if (this.source || this.connecting) {
      return;
    }
    this.connecting = true;
    const { baseUrl, token } = await this.service.ready();
    this.connecting = false;
    if (!this.handlers.size) {
      return;
    }
    // EventSource cannot send headers, so the token goes in the query here.
    this.source = new EventSource(`${baseUrl}/v1/events?token=${encodeURIComponent(token)}`);
    this.source.onmessage = (message: MessageEvent<string>) => {
      this.dispatchServiceMessage(message.data);
    };
  }

  private closeServiceStreamIfUnused(): void {
    if (this.handlers.size > 0 || !this.source) {
      return;
    }
    this.source.close();
    this.source = null;
  }

  private dispatchServiceMessage(raw: string): void {
    let data: any;
    try {
      data = JSON.parse(raw);
    } catch {
      return;
    }

    const event = data?.event;
    if (typeof event !== 'string' || !event) {
      return;
    }

    const listeners = this.handlers.get(event);
    if (!listeners || listeners.size === 0) {
      return;
    }

    const payload = data?.payload;
    listeners.forEach((listener) => {
      try {
        listener(payload);
      } catch {
      }
    });
  }
}
