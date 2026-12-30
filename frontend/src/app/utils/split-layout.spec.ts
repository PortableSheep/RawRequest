import {
  clampSplitWidthToContainerPx,
  computeDragSplitWidthPx,
  computeSplitGridTemplateColumns,
  defaultLeftPx,
  MIN_LEFT_PX,
  MIN_RIGHT_PX,
  SPLIT_LAYOUT_BREAKPOINT_PX,
  SPLITTER_COL_WIDTH_PX
} from './split-layout';

describe('split-layout', () => {
  it('computes grid template columns string', () => {
    expect(computeSplitGridTemplateColumns(520)).toBe('minmax(340px, 520px) 10px minmax(380px, 1fr)');
    expect(computeSplitGridTemplateColumns(null)).toBe('minmax(340px, 1fr) 10px minmax(380px, 1fr)');
    expect(defaultLeftPx(1410)).toBe(700);
    expect(defaultLeftPx(760)).toBe(370);
  });

  it('fits side by side in the default window with the sidebar open', () => {
    const windowWidth = 1024, shellPadding = 24, sidebarAndGap = 260;
    expect(windowWidth - shellPadding - sidebarAndGap).toBeGreaterThanOrEqual(SPLIT_LAYOUT_BREAKPOINT_PX);
  });

  it('clamps left width to min/max based on container', () => {
    const containerWidth = MIN_LEFT_PX + MIN_RIGHT_PX + SPLITTER_COL_WIDTH_PX;

    expect(clampSplitWidthToContainerPx(containerWidth, 1)).toBe(MIN_LEFT_PX);
    expect(clampSplitWidthToContainerPx(containerWidth, 10_000)).toBe(MIN_LEFT_PX);

    expect(clampSplitWidthToContainerPx(containerWidth + 500, MIN_LEFT_PX + 100)).toBe(MIN_LEFT_PX + 100);
  });

  it('computes drag width with clamping and rounding', () => {
    const containerWidth = 2000;

    expect(computeDragSplitWidthPx(containerWidth, 520, 0)).toBe(520);
    expect(computeDragSplitWidthPx(containerWidth, 520, -10_000)).toBe(MIN_LEFT_PX);

    const dx = 33.4;
    const w = computeDragSplitWidthPx(containerWidth, 500.2, dx);
    expect(Number.isInteger(w)).toBe(true);
  });
});
