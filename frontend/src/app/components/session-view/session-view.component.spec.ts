import { signal } from '@angular/core';
import { TestBed } from '@angular/core/testing';
import { Subject } from 'rxjs';
import { HttpService } from '../../services/http.service';
import { RequestManagerService } from '../../services/request-manager.service';
import { WorkspaceStateService } from '../../services/workspace-state.service';
import { SessionViewComponent } from './session-view.component';

describe('SessionViewComponent', () => {
  it('shows variables and cookies, refreshes after a run, and clears', async () => {
    const requestExecuted = new Subject<void>();
    const listCookies = vi.fn().mockResolvedValue([]);
    const ws = {
      currentFileView: signal({ id: 'a', name: 'a.http', sessionVariables: { token: 'abc' } }),
      tabsLocked: signal(false),
      clearSession: vi.fn().mockResolvedValue(undefined),
    };
    TestBed.configureTestingModule({
      providers: [
        { provide: WorkspaceStateService, useValue: ws },
        { provide: HttpService, useValue: { listCookies } },
        { provide: RequestManagerService, useValue: { requestExecuted } },
      ],
    });
    const fixture = TestBed.createComponent(SessionViewComponent);
    const text = () => (fixture.nativeElement as HTMLElement).textContent!;
    fixture.detectChanges();
    await fixture.whenStable();
    expect(text()).toContain('abc');

    listCookies.mockResolvedValue([{ name: 'sid', value: 'xyz', domain: 'x.test', path: '/', secure: false, httpOnly: false }]);
    requestExecuted.next();
    await fixture.whenStable();
    fixture.detectChanges();
    expect(text()).toContain('xyz');

    fixture.nativeElement.querySelector('button').click();
    await fixture.whenStable();
    fixture.detectChanges();
    expect(ws.clearSession).toHaveBeenCalled();
    expect(text()).not.toContain('xyz');
  });
});
