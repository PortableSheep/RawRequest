import { TestBed } from '@angular/core/testing';
import { ConfirmDialogService } from './confirm-dialog.service';

describe('ConfirmDialogService', () => {
  let service: ConfirmDialogService;

  beforeEach(() => {
    TestBed.configureTestingModule({});
    service = TestBed.inject(ConfirmDialogService);
  });

  it('exposes the pending request and resolves with the chosen action', async () => {
    const promise = service.ask({ title: 'Delete?', message: 'Sure?' });
    expect(service.current()?.title).toBe('Delete?');

    service.resolve('confirm');
    await expect(promise).resolves.toBe('confirm');
    expect(service.current()).toBeNull();
  });

  it('supports the extra (third) action', async () => {
    const promise = service.ask({ title: 'Unsaved', message: 'm', extraLabel: "Don't save" });
    service.resolve('extra');
    await expect(promise).resolves.toBe('extra');
  });

  it('answers a dialog that is replaced by another', async () => {
    const first = service.ask({ title: 'first', message: 'm' });
    const second = service.ask({ title: 'second', message: 'm' });
    await expect(first).resolves.toBe('cancel');
    expect(service.current()?.title).toBe('second');
    service.resolve('confirm');
    await expect(second).resolves.toBe('confirm');
  });

  it('resolves cancel when dismissed', async () => {
    const promise = service.ask({ title: 't', message: 'm' });
    service.resolve('cancel');
    await expect(promise).resolves.toBe('cancel');
  });
});
