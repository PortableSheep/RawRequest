export const SPLITTER_COL_WIDTH_PX = 10;
export const MIN_LEFT_PX = 340;
export const MIN_RIGHT_PX = 380;

/** Narrower than this, the panes are stacked. Fits the default window with the sidebar open. */
export const SPLIT_LAYOUT_BREAKPOINT_PX = MIN_LEFT_PX + SPLITTER_COL_WIDTH_PX + MIN_RIGHT_PX;

/** Before the user drags the splitter, both panes are equally wide. */
export function defaultLeftPx(containerWidthPx: number): number {
  return clampSplitWidthToContainerPx(containerWidthPx, (containerWidthPx - SPLITTER_COL_WIDTH_PX) / 2);
}

export function clampSplitWidthToContainerPx(containerWidthPx: number, leftWidthPx: number): number {
  const maxLeft = Math.max(MIN_LEFT_PX, containerWidthPx - MIN_RIGHT_PX - SPLITTER_COL_WIDTH_PX);
  const clamped = Math.max(MIN_LEFT_PX, Math.min(maxLeft, leftWidthPx));
  return Math.round(clamped);
}

export function computeSplitGridTemplateColumns(leftWidthPx: number | null): string {
  const left = leftWidthPx === null ? '1fr' : `${leftWidthPx}px`;
  return `minmax(${MIN_LEFT_PX}px, ${left}) ${SPLITTER_COL_WIDTH_PX}px minmax(${MIN_RIGHT_PX}px, 1fr)`;
}

export function computeDragSplitWidthPx(containerWidthPx: number, dragStartWidthPx: number, dxPx: number): number {
  const maxLeft = Math.max(MIN_LEFT_PX, containerWidthPx - MIN_RIGHT_PX - SPLITTER_COL_WIDTH_PX);
  const next = Math.max(MIN_LEFT_PX, Math.min(maxLeft, dragStartWidthPx + dxPx));
  return Math.round(next);
}
