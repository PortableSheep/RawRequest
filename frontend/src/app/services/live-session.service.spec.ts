import { TestBed } from '@angular/core/testing';
import { Subject } from 'rxjs';
import { HttpService } from './http.service';
import { LiveSessionService } from './live-session.service';

describe('LiveSessionService', () => {
  it('offers sending only on connections that accept messages', () => {
    const stream$ = new Subject<any>();
    TestBed.configureTestingModule({ providers: [{ provide: HttpService, useValue: { stream$ } }] });
    const live = TestBed.inject(LiveSessionService);
    const state = () => [live.connected(), live.canSend()];

    stream$.next({ requestId: 'sse', kind: 'open', data: '200 OK', time: '', interactive: false });
    stream$.next({ requestId: 'sse', kind: 'chunk', data: 'x', time: '' });
    expect(state()).toEqual([true, false]);
    stream$.next({ requestId: 'sse', kind: 'close', data: '', time: '' });
    expect(state()).toEqual([false, false]);

    stream$.next({ requestId: 'ws', kind: 'open', data: 'ws://x', time: '', interactive: true });
    stream$.next({ requestId: 'ws', kind: 'in', data: 'hi', time: '' });
    expect(state()).toEqual([true, true]);
    stream$.next({ requestId: 'ws', kind: 'close', data: '', time: '' });
    expect(state()).toEqual([false, false]);
  });
});
