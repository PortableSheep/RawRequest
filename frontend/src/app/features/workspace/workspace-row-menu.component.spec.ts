import { TestBed, type ComponentFixture } from '@angular/core/testing';
import { menuItems, type FileAction } from './workspace-files.logic';
import { WorkspaceRowMenuComponent } from './workspace-row-menu.component';

describe('WorkspaceRowMenuComponent', () => {
  let fixture: ComponentFixture<WorkspaceRowMenuComponent>;
  const chosen: FileAction[] = [];
  let closed = 0;
  const items = () => Array.from((fixture.nativeElement as HTMLElement).querySelectorAll<HTMLElement>('[role=menuitem]'));
  const press = (key: string) => {
    const event = new KeyboardEvent('keydown', { key, bubbles: true, cancelable: true });
    document.activeElement!.dispatchEvent(event);
    return event;
  };

  beforeEach(async () => {
    chosen.length = 0;
    closed = 0;
    fixture = TestBed.createComponent(WorkspaceRowMenuComponent);
    fixture.componentRef.setInput('items', menuItems('file'));
    fixture.componentRef.setInput('label', 'Actions for list');
    fixture.componentInstance.choose.subscribe((a) => chosen.push(a));
    fixture.componentInstance.closed.subscribe(() => closed++);
    document.body.appendChild(fixture.nativeElement);
    fixture.detectChanges();
    await fixture.whenStable();
  });
  afterEach(() => fixture.nativeElement.remove());

  it('is a labelled menu that starts on its first item', () => {
    const menu = (fixture.nativeElement as HTMLElement).querySelector('[role=menu]')!;
    expect(menu.getAttribute('aria-label')).toBe('Actions for list');
    expect(items().map((i) => i.textContent?.trim())).toEqual(['Rename', 'Duplicate', 'Move to folder…', 'Show in file manager', 'Delete']);
    expect(document.activeElement).toBe(items()[0]);
  });

  it('moves with the arrow keys and wraps around', () => {
    press('ArrowDown');
    expect(document.activeElement).toBe(items()[1]);
    press('ArrowUp');
    press('ArrowUp');
    expect(document.activeElement).toBe(items()[4]);
    press('ArrowDown');
    expect(document.activeElement).toBe(items()[0]);
    press('End');
    expect(document.activeElement).toBe(items()[4]);
    expect(press('Home').defaultPrevented).toBe(true);
    expect(document.activeElement).toBe(items()[0]);
    expect(press('a').defaultPrevented).toBe(false);
  });

  it('reports the chosen action', () => {
    items()[4].click();
    expect(chosen).toEqual(['delete']);
  });

  it('closes on Escape, Tab, and a click or right-click outside', () => {
    press('Escape');
    press('Tab');
    const backdrop = (fixture.nativeElement as HTMLElement).querySelector<HTMLElement>('.rr-menu-backdrop')!;
    backdrop.click();
    backdrop.dispatchEvent(new MouseEvent('contextmenu', { cancelable: true }));
    expect(closed).toBe(4);
    expect(chosen).toEqual([]);
  });
});
