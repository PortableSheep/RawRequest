import { TestBed, type ComponentFixture } from '@angular/core/testing';
import { PanelVisibilityService } from '../../services/panel-visibility.service';
import { CommandPaletteComponent } from './command-palette.component';
import type { PaletteItem } from './command-palette.logic';

describe('CommandPaletteComponent', () => {
  let fixture: ComponentFixture<CommandPaletteComponent>;
  let panels: PanelVisibilityService;
  let ran: string[];
  const el = () => fixture.nativeElement as HTMLElement;
  const options = () => [...el().querySelectorAll('[role=option]')] as HTMLElement[];
  const input = () => el().querySelector('input')!;
  const key = (name: string) => {
    input().dispatchEvent(new KeyboardEvent('keydown', { key: name, bubbles: true }));
    fixture.detectChanges();
  };

  beforeEach(() => {
    vi.useFakeTimers();
    ran = [];
    const items: PaletteItem[] = ['One', 'Two', 'Three'].map((title) => ({
      id: title, kind: 'request', method: 'GET', title, run: () => ran.push(`run ${title}`), open: () => ran.push(`open ${title}`),
    }));
    fixture = TestBed.createComponent(CommandPaletteComponent);
    fixture.componentRef.setInput('source', () => items);
    panels = TestBed.inject(PanelVisibilityService);
    panels.showCommandPalette.set(true);
    fixture.detectChanges();
  });
  afterEach(() => vi.useRealTimers());

  it('is only there while open', () => {
    expect(options()).toHaveLength(3);
    panels.showCommandPalette.set(false);
    fixture.detectChanges();
    expect(el().querySelector('.palette')).toBeNull();
  });

  it('runs with Enter after moving, and wraps around', () => {
    key('ArrowUp');
    expect(options()[2].getAttribute('aria-selected')).toBe('true');
    expect(input().getAttribute('aria-activedescendant')).toBe(options()[2].id);
    key('ArrowDown');
    key('ArrowDown');
    key('Enter');
    vi.runAllTimers();
    expect(ran).toEqual(['run Two']);
    expect(panels.showCommandPalette()).toBe(false);
  });

  it('opens with a click', () => {
    options()[0].click();
    vi.runAllTimers();
    expect(ran).toEqual(['open One']);
  });

  it('filters, and says when nothing matches', () => {
    fixture.componentInstance.setQuery('thr');
    fixture.detectChanges();
    expect(options().map((o) => o.textContent)).toEqual([expect.stringContaining('Three')]);
    fixture.componentInstance.setQuery('zzz');
    fixture.detectChanges();
    expect(el().textContent).toContain('Nothing matches');
    key('Enter');
    expect(ran).toEqual([]);
  });

  it('closes with Escape or a click outside', () => {
    key('Escape');
    expect(panels.showCommandPalette()).toBe(false);
    panels.showCommandPalette.set(true);
    fixture.detectChanges();
    (el().querySelector('.palette') as HTMLElement).click();
    expect(panels.showCommandPalette()).toBe(false);
  });
});
