import { ChangeDetectionStrategy, Component, ElementRef, effect, inject, signal, viewChild } from '@angular/core';
import { DatePipe } from '@angular/common';
import { LiveSessionService } from '../../services/live-session.service';
import type { StreamMessage } from '../../models/http.models';

const LABELS: Record<StreamMessage['kind'], string> = {
  open: 'Connected', in: 'Received', out: 'Sent', chunk: 'Data', close: 'Closed',
};

/** Messages of an open WebSocket or stream, with a box to send more when it accepts them. */
@Component({
  selector: 'app-live-session',
  imports: [DatePipe],
  changeDetection: ChangeDetectionStrategy.OnPush,
  styleUrls: ['./live-session.component.scss'],
  template: `
    @if (live.dropped()) {
      <p class="live__note">Showing the latest messages. {{ live.dropped() }} older ones are hidden.</p>
    }
    <ol class="live__log" #log (scroll)="onScroll()" tabindex="0" aria-label="Messages">
      @for (m of live.messages(); track $index) {
        <li class="live__message" [attr.data-kind]="m.kind">
          <span class="live__kind">{{ labels[m.kind] }}</span>
          <time class="live__time">{{ m.time | date: 'HH:mm:ss.SSS' }}</time>
          <pre class="live__data">{{ m.data }}</pre>
        </li>
      }
    </ol>
    @if (live.canSend()) {
      <form class="live__send" (submit)="$event.preventDefault(); send(box)">
        <textarea #box class="live__box" rows="2" aria-label="Message to send" placeholder="Message to send"
          (keydown.enter)="onEnter($event, box)"></textarea>
        <button type="submit" class="rr-btn rr-btn--primary" [disabled]="sending()">Send</button>
      </form>
      @if (error()) { <p class="live__error" role="alert">{{ error() }}</p> }
    }
  `,
})
export class LiveSessionComponent {
  readonly live = inject(LiveSessionService);
  readonly labels = LABELS;
  readonly sending = signal(false);
  readonly error = signal('');
  private readonly log = viewChild.required<ElementRef<HTMLElement>>('log');
  private follow = true;

  constructor() {
    effect(() => {
      this.live.messages();
      if (this.follow) setTimeout(() => {
        const el = this.log().nativeElement;
        el.scrollTop = el.scrollHeight;
      });
    });
  }

  /** Keeps up with new messages until the user scrolls back. */
  onScroll(): void {
    const el = this.log().nativeElement;
    this.follow = el.scrollHeight - el.scrollTop - el.clientHeight < 40;
  }

  onEnter(event: Event, box: HTMLTextAreaElement): void {
    const key = event as KeyboardEvent;
    if (key.shiftKey || key.isComposing) return;
    event.preventDefault();
    void this.send(box);
  }

  async send(box: HTMLTextAreaElement): Promise<void> {
    if (!box.value || this.sending()) return;
    this.sending.set(true);
    this.error.set('');
    try {
      await this.live.send(box.value);
      box.value = '';
    } catch (e: any) {
      this.error.set(`The message was not sent: ${e?.message || e}`);
    } finally {
      this.sending.set(false);
      box.focus();
    }
  }
}
