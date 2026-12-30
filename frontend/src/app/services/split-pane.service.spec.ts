import { TestBed } from '@angular/core/testing';
import { SplitPaneService } from './split-pane.service';
import { defaultLeftPx, SPLIT_LAYOUT_BREAKPOINT_PX } from '../utils/split-layout';

describe('SplitPaneService', () => {
  let service: SplitPaneService;
  let mockStorage: Record<string, string>;
  const STORAGE_KEY = 'rawrequest_editor_pane_width_px';

  beforeEach(() => {
    mockStorage = {};
    vi.spyOn(Storage.prototype, 'getItem').mockImplementation(
      (key: string) => mockStorage[key] ?? null,
    );
    vi.spyOn(Storage.prototype, 'setItem').mockImplementation(
      (key: string, value: string) => { mockStorage[key] = value; },
    );

    vi.spyOn(Storage.prototype, 'removeItem').mockImplementation((key: string) => { delete mockStorage[key]; });

    TestBed.configureTestingModule({});
    service = TestBed.inject(SplitPaneService);
  });

  afterEach(() => {
    vi.restoreAllMocks();
    document.body.style.cursor = '';
    document.body.style.userSelect = '';
  });

  it('should be created with default values', () => {
    expect(service).toBeTruthy();
    expect(service.isSplitLayout).toBe(false);
    expect(service.editorPaneWidthPx).toBeNull();
    expect(service.splitGridTemplateColumns).toBeNull();
  });

  describe('restoreSplitState', () => {
    it('should restore width from localStorage', () => {
      mockStorage[STORAGE_KEY] = '700';
      service.restoreSplitState();
      expect(service.editorPaneWidthPx).toBe(700);
    });

    it('should keep default when localStorage has no value', () => {
      service.restoreSplitState();
      expect(service.editorPaneWidthPx).toBeNull();
    });

    it('should keep default when localStorage has invalid value', () => {
      mockStorage[STORAGE_KEY] = 'abc';
      service.restoreSplitState();
      expect(service.editorPaneWidthPx).toBeNull();
    });
  });

  describe('refreshSplitLayoutState', () => {
    it('should set isSplitLayout to true when window is wide enough', () => {
      Object.defineProperty(window, 'innerWidth', { value: SPLIT_LAYOUT_BREAKPOINT_PX, configurable: true });
      service.refreshSplitLayoutState();
      expect(service.isSplitLayout).toBe(true);
      expect(service.splitGridTemplateColumns).not.toBeNull();
    });

    it('should set isSplitLayout to false when window is narrow', () => {
      Object.defineProperty(window, 'innerWidth', { value: SPLIT_LAYOUT_BREAKPOINT_PX - 1, configurable: true });
      service.refreshSplitLayoutState();
      expect(service.isSplitLayout).toBe(false);
      expect(service.splitGridTemplateColumns).toBeNull();
    });
  });

  describe('onContainerResize', () => {
    it('stacks the panes when the container is narrow, however wide the window is', () => {
      Object.defineProperty(window, 'innerWidth', { value: 3000, configurable: true });
      const at = (width: number) => ({ getBoundingClientRect: () => ({ width }) }) as HTMLElement;
      service.onContainerResize(at(SPLIT_LAYOUT_BREAKPOINT_PX - 1));
      expect(service.isSplitLayout).toBe(false);
      service.onContainerResize(at(SPLIT_LAYOUT_BREAKPOINT_PX));
      expect(service.isSplitLayout).toBe(true);
    });

    it('should refresh layout state', () => {
      Object.defineProperty(window, 'innerWidth', { value: SPLIT_LAYOUT_BREAKPOINT_PX, configurable: true });
      service.onContainerResize(undefined);
      expect(service.isSplitLayout).toBe(true);
    });

    it('should clamp width when container is provided', () => {
      Object.defineProperty(window, 'innerWidth', { value: SPLIT_LAYOUT_BREAKPOINT_PX, configurable: true });
      service.editorPaneWidthPx = 9999;
      const container = { getBoundingClientRect: () => ({ width: 800 }) } as HTMLElement;
      service.onContainerResize(container);
      expect(service.editorPaneWidthPx).toBeLessThan(9999);
    });
  });

  describe('onSplitMouseDown', () => {
    it('should start dragging when in split layout', () => {
      service.isSplitLayout = true;
      const event = { clientX: 500, preventDefault: vi.fn() } as unknown as MouseEvent;
      service.onSplitMouseDown(event);
      expect(event.preventDefault).toHaveBeenCalled();
    });

    it('should not start dragging when not in split layout', () => {
      service.isSplitLayout = false;
      const event = { clientX: 500, preventDefault: vi.fn() } as unknown as MouseEvent;
      service.onSplitMouseDown(event);
      expect(event.preventDefault).not.toHaveBeenCalled();
    });
  });

  describe('onMouseMove', () => {
    it('should return false when not dragging', () => {
      const event = { clientX: 600, preventDefault: vi.fn() } as unknown as MouseEvent;
      const result = service.onMouseMove(event, undefined);
      expect(result).toBe(false);
    });

    it('should update width during drag', () => {
      service.isSplitLayout = true;
      const downEvent = { clientX: 500, preventDefault: vi.fn() } as unknown as MouseEvent;
      service.onSplitMouseDown(downEvent);

      const container = { getBoundingClientRect: () => ({ width: 1200 }) } as HTMLElement;
      const moveEvent = { clientX: 550, preventDefault: vi.fn() } as unknown as MouseEvent;
      const result = service.onMouseMove(moveEvent, container);
      expect(result).toBe(true);
      expect(service.editorPaneWidthPx).toBe(defaultLeftPx(1200) + 50);
      expect(service.splitGridTemplateColumns).not.toBeNull();
    });

    it('should return false when not in split layout', () => {
      service.isSplitLayout = true;
      const downEvent = { clientX: 500, preventDefault: vi.fn() } as unknown as MouseEvent;
      service.onSplitMouseDown(downEvent);

      service.isSplitLayout = false;
      const moveEvent = { clientX: 550, preventDefault: vi.fn() } as unknown as MouseEvent;
      const result = service.onMouseMove(moveEvent, undefined);
      expect(result).toBe(false);
    });
  });

  describe('onMouseUp', () => {
    it('should stop dragging and persist width', () => {
      service.isSplitLayout = true;
      const downEvent = { clientX: 500, preventDefault: vi.fn() } as unknown as MouseEvent;
      service.onSplitMouseDown(downEvent);

      const container = { getBoundingClientRect: () => ({ width: 1200 }) } as HTMLElement;
      const moveEvent = { clientX: 550, preventDefault: vi.fn() } as unknown as MouseEvent;
      service.onMouseMove(moveEvent, container);

      service.onMouseUp();
      expect(document.body.style.cursor).toBe('');
      expect(document.body.style.userSelect).toBe('');
      expect(mockStorage[STORAGE_KEY]).toBe(String(service.editorPaneWidthPx));
    });

    it('should do nothing when not dragging', () => {
      service.onMouseUp();
      expect(mockStorage[STORAGE_KEY]).toBeUndefined();
    });
  });

  describe('resetSplit', () => {
    it('should go back to equal panes', () => {
      service.isSplitLayout = true;
      service.editorPaneWidthPx = 800;
      mockStorage[STORAGE_KEY] = '800';
      service.resetSplit();
      expect(service.editorPaneWidthPx).toBeNull();
      expect(mockStorage[STORAGE_KEY]).toBeUndefined();
    });
  });

  describe('clampSplitWidthToContainer', () => {
    it('should do nothing when not in split layout', () => {
      service.isSplitLayout = false;
      service.editorPaneWidthPx = 9999;
      service.clampSplitWidthToContainer(undefined);
      expect(service.editorPaneWidthPx).toBe(9999);
    });

    it('should clamp width when exceeding container', () => {
      service.isSplitLayout = true;
      service.editorPaneWidthPx = 9999;
      const container = { getBoundingClientRect: () => ({ width: 800 }) } as HTMLElement;
      service.clampSplitWidthToContainer(container);
      expect(service.editorPaneWidthPx).toBeLessThan(9999);
    });

    it('should not change width when within bounds', () => {
      service.isSplitLayout = true;
      service.editorPaneWidthPx = 400;
      const container = { getBoundingClientRect: () => ({ width: 1200 }) } as HTMLElement;
      service.clampSplitWidthToContainer(container);
      expect(service.editorPaneWidthPx).toBe(400);
    });
  });
});
