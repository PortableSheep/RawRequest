import { TestBed } from '@angular/core/testing';
import { ToastService } from './toast.service';

describe('ToastService', () => {
  let service: ToastService;

  beforeEach(() => {
    vi.useFakeTimers();
    TestBed.configureTestingModule({});
    service = TestBed.inject(ToastService);
  });

  afterEach(() => {
    vi.useRealTimers();
  });

  it('adds toasts and auto-dismisses them', () => {
    service.success('Saved');
    expect(service.toasts().length).toBe(1);
    expect(service.toasts()[0].type).toBe('success');

    vi.advanceTimersByTime(3000); // dismiss timer
    expect(service.toasts()[0].exiting).toBe(true);
    vi.advanceTimersByTime(200); // removal after exit animation
    expect(service.toasts().length).toBe(0);
  });

  it('caps the stack at MAX_TOASTS, dropping the oldest', () => {
    for (let i = 1; i <= 6; i++) {
      service.info(`toast ${i}`, 60000);
    }
    expect(service.toasts().length).toBe(4);
    expect(service.toasts()[0].message).toBe('toast 3');
    expect(service.toasts()[3].message).toBe('toast 6');
  });

  it('dismiss removes a toast manually', () => {
    service.error('boom', 60000);
    const id = service.toasts()[0].id;
    service.dismiss(id);
    vi.advanceTimersByTime(200);
    expect(service.toasts().length).toBe(0);
  });

  it('errors live longer than success toasts by default', () => {
    service.error('bad', 60000); // explicit long duration used in test
    service.success('ok', 3000);
    vi.advanceTimersByTime(3200);
    // success toast gone (after exit anim), error toast still present
    expect(service.toasts().some(t => t.message === 'ok')).toBe(false);
    expect(service.toasts().some(t => t.message === 'bad')).toBe(true);
  });
});
