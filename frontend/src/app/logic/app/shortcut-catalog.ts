import type { KeyCombo } from '../../services/keyboard-shortcut.service';

export interface ShortcutEntry {
  id: string;
  combo: KeyCombo;
  label: string;
  group: 'file' | 'navigation' | 'general';
  /** When false the shortcut won't appear in the help popover. Default true. */
  showInHelp?: boolean;
  priority?: number;
}

/**
 * Single source of truth for every global keyboard shortcut.
 * `app.component.ts` attaches actions; the help popover reads labels.
 */
export const SHORTCUT_CATALOG: readonly ShortcutEntry[] = [
  { id: 'app:save',                 combo: { key: 's', ctrl: true },                label: 'Save',              group: 'file' },
  { id: 'app:saveAs',               combo: { key: 's', ctrl: true, shift: true },   label: 'Save As…',          group: 'file',       priority: 1 },
  { id: 'app:open',                 combo: { key: 'o', ctrl: true },                label: 'Open File',         group: 'file' },
  { id: 'app:toggleCommandPalette', combo: { key: 'p', ctrl: true },                label: 'Go to request, file or command', group: 'navigation' },
  { id: 'app:toggleSidebar',        combo: { key: 'b', ctrl: true },                label: 'Toggle Sidebar',    group: 'navigation' },
  { id: 'app:toggleOutline',        combo: { key: 'o', ctrl: true, shift: true },   label: 'Toggle Outline',    group: 'navigation' },
  { id: 'app:toggleHistory',        combo: { key: 'h', ctrl: true, shift: true },   label: 'Toggle History',    group: 'navigation' },
  { id: 'app:find',                  combo: { key: 'f', ctrl: true },                label: 'Find',              group: 'general' },
  { id: 'app:runAll',               combo: { key: 'Enter', ctrl: true, shift: true }, label: 'Run all requests',  group: 'general' },
  { id: 'app:toggleConsole',        combo: { key: 'j', ctrl: true },                label: 'Toggle Console',    group: 'navigation' },
  // Handled by the CodeMirror keymap (Mod-Enter runs the request at cursor);
  // listed here so it shows up in the shortcuts help popover.
  { id: 'app:run',                   combo: { key: 'Enter', ctrl: true },            label: 'Run request at cursor', group: 'general' },
  // Dialogs, menus and search boxes listen for Escape too, so it must reach them.
  { id: 'app:escape',               combo: { key: 'Escape', preventDefault: false, stopPropagation: false },                       label: 'Close / Cancel',    group: 'general', showInHelp: false },
] as const;

const isMac = typeof navigator !== 'undefined' && /Mac|iPhone|iPad|iPod/i.test(navigator.platform ?? navigator.userAgent);

function modSymbol(): string {
  return isMac ? '⌘' : 'Ctrl';
}

/** Render a `KeyCombo` as a human-readable string like "⌘+Shift+S". */
export function formatKeyCombo(combo: KeyCombo): string {
  const parts: string[] = [];
  if (combo.ctrl) parts.push(modSymbol());
  if (combo.shift) parts.push('Shift');
  if (combo.alt) parts.push(isMac ? '⌥' : 'Alt');
  parts.push(friendlyKeyName(combo.key));
  return parts.join('+');
}

function friendlyKeyName(key: string): string {
  if (key.length === 1) return key.toUpperCase();
  switch (key) {
    case 'Escape': return 'Esc';
    case 'ArrowUp': return '↑';
    case 'ArrowDown': return '↓';
    case 'ArrowLeft': return '←';
    case 'ArrowRight': return '→';
    default: return key;
  }
}

/** Return only entries intended for the help popover. */
export function getVisibleShortcuts(): readonly ShortcutEntry[] {
  return SHORTCUT_CATALOG.filter(e => e.showInHelp !== false);
}

/** Look up a catalog entry by id. */
export function findShortcut(id: string): ShortcutEntry | undefined {
  return SHORTCUT_CATALOG.find(e => e.id === id);
}

/** Format the shortcut hint for a given id (e.g. "⌘+P"). Returns empty string if not found. */
export function shortcutHint(id: string): string {
  const entry = findShortcut(id);
  return entry ? formatKeyCombo(entry.combo) : '';
}
