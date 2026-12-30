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

  it('resolves cancel when dismissed', async () => {
    const promise = service.ask({ title: 't', message: 'm' });
    service.resolve('cancel');
    await expect(promise).resolves.toBe('cancel');
  });
});
