import {
  Component,
  ChangeDetectionStrategy,
  ChangeDetectorRef,
  OnInit,
  OnDestroy,
  inject,
  ViewChild,
  HostListener,
  AfterViewInit,
  NgZone,
  ElementRef,
  effect,
} from "@angular/core";
import { CommonModule } from "@angular/common";
import { FormsModule } from "@angular/forms";
import { EditorComponent } from "./features/editor";
import {
  HeaderComponent,
  ResponsePanelComponent,
  HistorySidebarComponent,
  HistoryDetailModalComponent,
  LoadTestResultsModalComponent,
  DonationModalComponent,
  SecretsModalComponent,
  ConsoleDrawerComponent,
  UpdateNotificationComponent,
  ScriptSnippetModalComponent,
  ConfirmDialogComponent,
} from "./components";
import { OutlinePanelComponent } from "./components/outline-panel/outline-panel.component";
import { CommandPaletteComponent } from "./components/command-palette/command-palette.component";
import type { PaletteItem } from "./components/command-palette/command-palette.logic";
import { buildPaletteItems } from "./logic/app/palette-items.logic";
import { SharedEnvService, WorkspaceFolderService, WorkspaceSidebarComponent, type WorkspaceRequestRef } from "./features/workspace";
import { runnableIndexes } from "./services/http/run-payload";
import { ActiveRequestOverlayComponent } from "./components/active-request-overlay/active-request-overlay.component";
import { ToastContainerComponent } from "./components/toast-container/toast-container.component";
import { VersionManagerComponent } from "./components/version-manager/version-manager.component";
import {
  FileTab,
  ChainEntryPreview,
} from "./models/http.models";
import { SecretService } from "./services/secret.service";
import { ToastService } from "./services/toast.service";
import { ConfirmDialogService } from "./services/confirm-dialog.service";
import { ScriptSnippet } from "./services/script-snippet.service";
import { ThemeService } from "./services/theme.service";
import { KeyboardShortcutService } from "./services/keyboard-shortcut.service";
import { EventTransportService } from "./services/event-transport.service";
import { APP_BRIDGE } from "./services/app-bridge.contract";
import { SHORTCUT_CATALOG, shortcutHint } from "./logic/app/shortcut-catalog";
import { SplitPaneService } from "./services/split-pane.service";
import { PanelVisibilityService } from "./services/panel-visibility.service";
import { Subject } from "rxjs";
import {
  buildLastResponseSummary,
  decideFooterStatus,
} from "./logic/app/app.component.logic";
import { LoadTestVisualizationService } from "./services/load-test-visualization.service";
import { RequestExecutionService } from "./services/request-execution.service";
import { WorkspaceStateService } from "./services/workspace-state.service";
import { FileSaveService } from "./services/file-save.service";
import { LiveSessionService } from "./services/live-session.service";
import { StartupService } from "./services/startup.service";
import { DiagnosticLoggerService } from "./services/diagnostic-logger.service";

@Component({
  selector: "app-root",
  standalone: true,
  imports: [
    CommonModule,
    FormsModule,
    EditorComponent,
    HeaderComponent,
    ResponsePanelComponent,
    HistorySidebarComponent,
    HistoryDetailModalComponent,
    LoadTestResultsModalComponent,
    DonationModalComponent,
    SecretsModalComponent,
    ConsoleDrawerComponent,
    ToastContainerComponent,
    UpdateNotificationComponent,
    ScriptSnippetModalComponent,
    OutlinePanelComponent,
    CommandPaletteComponent,
    ActiveRequestOverlayComponent,
    VersionManagerComponent,
    ConfirmDialogComponent,
    WorkspaceSidebarComponent,
  ],
  templateUrl: "./app.component.html",
  styleUrls: ["./app.component.scss"],
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class AppComponent implements OnInit, AfterViewInit, OnDestroy {
  title = "RawRequest";

  private readonly secretService = inject(SecretService);
  private toast = inject(ToastService);
  private themeService = inject(ThemeService);
  private keyboardShortcuts = inject(KeyboardShortcutService);
  readonly splitPane = inject(SplitPaneService);
  readonly panels = inject(PanelVisibilityService);
  readonly loadTestViz = inject(LoadTestVisualizationService);
  readonly reqExec = inject(RequestExecutionService);
  readonly ws = inject(WorkspaceStateService);
  private readonly fileSave = inject(FileSaveService);
  readonly startup = inject(StartupService);
  private readonly cdr = inject(ChangeDetectorRef);
  private readonly zone = inject(NgZone);
  private splitResize?: ResizeObserver;
  private readonly diagnostics = inject(DiagnosticLoggerService);
  private readonly confirm = inject(ConfirmDialogService);
  private readonly events = inject(EventTransportService);
  private readonly appBridge = inject(APP_BRIDGE);

  readonly workspace = inject(WorkspaceFolderService);
  private readonly sharedEnv = inject(SharedEnvService); // keeps environment files in step
  readonly live = inject(LiveSessionService);

  readonly shortcutHint = shortcutHint;

  @ViewChild("mainSplit") mainSplitEl?: ElementRef<HTMLElement>;
  @ViewChild("editorComponent") editorComponent!: EditorComponent;
  @ViewChild(HeaderComponent) header?: HeaderComponent;
  @ViewChild(ResponsePanelComponent) responsePanel?: ResponsePanelComponent;
  @ViewChild("snippetModal") snippetModal!: ScriptSnippetModalComponent;

  // Delegated signal accessors for template bindings
  get currentFileView() { return this.ws.currentFileView; }
  get currentEnv() { return this.ws.currentEnv; }
  get currentFileRequestNames() { return this.ws.currentFileRequestNames; }
  get isRequestRunningSignal() { return this.reqExec.isRequestRunningSignal; }
  get pendingRequestIndexSignal() { return this.reqExec.pendingRequestIndexSignal; }
  get lastExecutedRequestIndexSignal() { return this.reqExec.lastExecutedRequestIndexSignal; }

  // Imperative accessors for template/logic
  get isRequestRunning() { return this.reqExec.isRequestRunning; }
  get pendingRequestIndex() { return this.reqExec.pendingRequestIndex; }
  get activeRequestInfo() { return this.reqExec.activeRequestInfo; }
  get isCancellingActiveRequest() { return this.reqExec.isCancellingActiveRequest; }
  get serviceStartupError() { return this.startup.serviceStartupError; }
  get allSecrets() { return this.secretService.allSecrets(); }

  private destroy$ = new Subject<void>();
  private parseDebounceTimer: ReturnType<typeof setTimeout> | null = null;
  private pendingParse: string | null = null;
  private readonly PARSE_DEBOUNCE_MS = 150;

  constructor() {
    // Keep the desktop shell informed about unsaved changes so it can block
    // window close (OnBeforeClose) and prompt via the in-app dialog.
    effect(() => {
      const dirty = this.ws.hasUnsavedChanges();
      void this.appBridge.setUnsavedChanges(dirty);
    });
  }

  ngOnInit() {
    this.themeService.init();
    this.splitPane.restoreSplitState();
    this.splitPane.refreshSplitLayoutState();
    this.registerKeyboardShortcuts();
    void this.startup.bootstrap(this.destroy$, (idx) => this.onRequestExecute(idx));

    // Window close was blocked because of unsaved changes: show our dialog.
    this.events.on('app-quit-unsaved-changes', () => this.handleQuitRequest(), 'wails');

    // Telemetry: initial boot log
    this.diagnostics.info("RawRequest App Booting / Initializing");

    // Global drag and drop block to prevent WKWebView reload navigation
    document.addEventListener("dragover", (e) => e.preventDefault(), false);
    document.addEventListener("drop", (e) => e.preventDefault(), false);

    // Global unhandled error capturing
    window.onerror = (message, source, lineno, colno, error) => {
      const errorDetails = `Message: ${message} | Source: ${source}:${lineno}:${colno}`;
      this.diagnostics.log('FATAL', `Unhandled JS Runtime Error: ${errorDetails} | ${error ? error.stack || error : ''}`);
      return false; // Let browser keep its standard console logs as well
    };

    window.onunhandledrejection = (event) => {
      this.diagnostics.log('FATAL', `Unhandled Promise Rejection: ${event.reason?.stack || event.reason}`);
    };
  }

  ngAfterViewInit() {
    const container = this.mainSplitEl?.nativeElement;
    if (!container || typeof ResizeObserver === 'undefined') return;
    // Also fires when the sidebar opens, closes or is resized.
    this.splitResize = new ResizeObserver(() => this.zone.run(() => {
      this.splitPane.onContainerResize(container);
      this.cdr.markForCheck();
    }));
    this.splitResize.observe(container);
  }

  ngOnDestroy() {
    this.splitResize?.disconnect();
    this.diagnostics.info("RawRequest App Destroyed / Shutting Down");
    this.keyboardShortcuts.unregisterMany(this.SHORTCUT_IDS);
    this.destroy$.next();
    this.destroy$.complete();
    if (this.parseDebounceTimer) {
      clearTimeout(this.parseDebounceTimer);
    }
  }

  retryServiceStartup(): void {
    this.startup.retryServiceStartup(this.destroy$, (idx) => this.onRequestExecute(idx));
  }

  // --- Split pane HostListeners ---

  @HostListener("document:mousemove", ["$event"])
  onDocumentMouseMove(event: MouseEvent) {
    this.splitPane.onMouseMove(event, this.mainSplitEl?.nativeElement);
  }

  @HostListener("document:mouseup")
  onDocumentMouseUp() {
    this.splitPane.onMouseUp();
  }

  onSplitMouseDown(event: MouseEvent) {
    this.splitPane.onSplitMouseDown(event);
  }

  resetSplit() {
    this.splitPane.resetSplit();
  }

  // --- Workspace state delegation ---

  onEditorContentChange(content: string) {
    if (this.parseDebounceTimer) {
      clearTimeout(this.parseDebounceTimer);
    }
    this.ws.updateRawContent(content);
    this.pendingParse = content;
    this.parseDebounceTimer = setTimeout(() => this.flushPendingParse(), this.PARSE_DEBOUNCE_MS);
  }

  /**
   * Parses what was typed last, now. Running a request right after typing
   * must send what is on screen, not what was there before the last keys.
   */
  private flushPendingParse(): void {
    if (this.parseDebounceTimer) {
      clearTimeout(this.parseDebounceTimer);
      this.parseDebounceTimer = null;
    }
    if (this.pendingParse === null) return;
    const content = this.pendingParse;
    this.pendingParse = null;
    this.ws.updateFileContent(content);
  }

  // --- Request execution ---

  onRequestExecute(requestIndex: number) {
    this.flushPendingParse();
    this.reqExec.onRequestExecute(
      requestIndex,
      this.ws.files(),
      this.ws.currentFileIndex(),
      this.ws.currentEnv(),
      this.cdr,
    );
  }

  onReplayRequest(entry: ChainEntryPreview) {
    this.reqExec.onReplayRequest(
      entry,
      this.ws.files(),
      this.ws.currentFileIndex(),
      this.ws.currentEnv(),
      this.cdr,
    );
  }

  /** Run a request chosen from the command palette or outline (scrolls to it first). */
  onRunRequestFromNav(requestIndex: number) {
    this.scrollEditorToRequest(requestIndex);
    this.onRequestExecute(requestIndex);
  }

  /** Opens the file of a request from the sidebar or palette and goes to it. */
  async openRequest(ref: WorkspaceRequestRef, run = false): Promise<void> {
    try {
      const switching = this.ws.currentFileView().filePath !== ref.path;
      if (!(await this.ws.openPath(ref.path))) return;
      // The editor loads another file's text on the next render.
      if (switching) await new Promise((resolve) => setTimeout(resolve, 50));
    } catch (e: any) {
      this.toast.error(`Could not open the file: ${e?.message || e}`);
      return;
    }
    this.scrollEditorToRequest(ref.index);
    if (run) this.onRequestExecute(ref.index);
  }

  /** Runs the whole file in order; each step shows in the response panel. */
  runAll(): void {
    this.flushPendingParse();
    const indexes = runnableIndexes(this.currentFile.requests);
    if (this.isRequestRunning) return;
    if (!indexes.length) {
      this.toast.info("This file has no requests to run.");
      return;
    }
    this.reqExec.onRequestExecute(
      indexes[indexes.length - 1],
      this.ws.files(),
      this.ws.currentFileIndex(),
      this.ws.currentEnv(),
      this.cdr,
      indexes,
    );
  }

  private find(): void {
    if (document.activeElement?.closest("app-response-panel")) {
      this.responsePanel?.focusSearch();
    } else {
      this.editorComponent?.openSearchUi(false);
    }
  }

  readonly paletteItems = (): PaletteItem[] => {
    const command = (title: string, run: () => void, id?: string) => ({ title, run, hint: id ? shortcutHint(id) : undefined });
    const shortcut = (title: string, id: string) => command(title, this.shortcutActions[id]!, id);
    return buildPaletteItems({
      tabs: this.ws.files(),
      currentIndex: this.ws.currentFileIndex(),
      currentEnv: this.ws.currentEnv(),
      folderFiles: this.workspace.folder() ? this.workspace.files() : [],
      goTo: (index, run) => (run ? this.onRunRequestFromNav(index) : this.scrollEditorToRequest(index)),
      openRequest: (ref, run) => void this.openRequest(ref, run),
      openTab: (index) => this.ws.onCurrentFileIndexChange(index),
      openPath: (path) => void this.ws.openPath(path).catch((e) => this.toast.error(`Could not open the file: ${e?.message || e}`)),
      setEnv: (env) => this.ws.onCurrentEnvChange(env),
      commands: [
        shortcut("Run all requests in this file", "app:runAll"),
        command("New file", () => this.ws.addNewTab()),
        shortcut("Open files…", "app:open"),
        command("Open folder…", () => void this.workspace.chooseFolder()),
        shortcut("Save", "app:save"),
        shortcut("Save as…", "app:saveAs"),
        command("Import Postman, Insomnia or OpenAPI…", () => void this.header?.importCollection("files")),
        command("Import Bruno folder…", () => void this.header?.importCollection("folder")),
        command("Manage secrets", () => this.panels.openSecretsModal()),
        command("Insert script snippet", () => this.openSnippetModal()),
        shortcut("Toggle sidebar", "app:toggleSidebar"),
        shortcut("Toggle outline", "app:toggleOutline"),
        shortcut("Toggle history", "app:toggleHistory"),
        shortcut("Toggle console", "app:toggleConsole"),
        command("Show mock server", () => this.panels.openConsole("mock")),
        command("Show session variables and cookies", () => this.panels.openConsole("session")),
        command("Search the response", () => this.responsePanel?.focusSearch()),
        command("Switch between light and dark theme", () => this.themeService.toggle()),
      ],
    });
  };

  /** Window close was blocked due to unsaved changes: prompt, then quit. */
  private async handleQuitRequest(): Promise<void> {
    const result = await this.confirm.ask({
      title: 'Quit with unsaved changes?',
      message: 'Some files have unsaved changes. Save them before quitting?',
      confirmLabel: 'Save all & quit',
      cancelLabel: 'Cancel',
      extraLabel: 'Quit without saving',
      danger: true,
    });
    if (result === 'cancel') {
      return;
    }
    if (result === 'confirm') {
      const allSaved = await this.fileSave.saveAllDirty();
      if (!allSaved) {
        return; // Stay open; user can fix or choose to discard.
      }
    }
    await this.appBridge.quitApp();
  }

  // --- UI handlers ---

  scrollEditorToRequest(requestIndex: number) {
    this.editorComponent?.scrollToRequestIndex(requestIndex);
  }

  closeHistoryModal() {
    this.panels.closeHistoryModal();
    this.ws.selectedHistoryItem.set(null);
  }

  // --- File save (delegated to FileSaveService) ---

  saveCurrentFile() { return this.fileSave.saveCurrentFile(); }
  saveCurrentFileAs() { return this.fileSave.saveCurrentFileAs(); }

  // --- Active request helpers ---

  get currentFile(): FileTab { return this.ws.getCurrentFile(); }

  footerStatus(): {
    label: string;
    detail: string;
    tone: "idle" | "pending" | "success" | "warning" | "error";
  } {
    return decideFooterStatus({
      isRequestRunning: this.isRequestRunning,
      isCancellingActiveRequest: this.isCancellingActiveRequest,
      activeRequestMeta: this.reqExec.getActiveRequestMeta(this.currentFile),
      lastResponseSummary: this.lastResponseSummary(),
      activeEnv: this.currentEnv(),
    });
  }

  lastResponseSummary(): { status: string; time: string; code: number } | null {
    return buildLastResponseSummary(
      this.currentFile,
      this.reqExec.lastExecutedRequestIndex,
    );
  }

  // --- Misc UI ---

  openSnippetModal(): void {
    this.panels.showSnippetModal.set(true);
    setTimeout(() => this.snippetModal?.open(), 0);
  }

  onSnippetSelected(event: { snippet: ScriptSnippet; type: "pre" | "post" }): void {
    const { snippet, type } = event;
    const code = type === "pre" ? snippet.preScript : snippet.postScript;
    if (!code) return;
    if (this.isRequestRunning) {
      this.toast.info("Can't insert snippets while a request is running.");
      return;
    }

    const scriptBlock = type === "pre" ? `\n< {\n${code}\n}\n` : `\n> {\n${code}\n}\n`;

    if (this.editorComponent) {
      this.editorComponent.insertAtCursor(scriptBlock);
    } else {
      const file = this.ws.files()[this.ws.currentFileIndex()];
      if (file) {
        this.onEditorContentChange(file.content + scriptBlock);
      }
    }

    this.toast.success(`Inserted "${snippet.name}" snippet`);
    this.panels.showSnippetModal.set(false);
  }

  // --- Keyboard shortcuts ---

  private readonly SHORTCUT_IDS = SHORTCUT_CATALOG.map(e => e.id);

  private readonly shortcutActions: Record<string, () => void> = {
    'app:save': () => void this.saveCurrentFile(),
    'app:saveAs': () => void this.saveCurrentFileAs(),
    'app:open': () => void this.ws.openFilesFromDisk(),
    'app:toggleHistory': () => this.panels.toggleHistory(),
    'app:toggleOutline': () => this.panels.toggleOutlinePanel(),
    'app:toggleCommandPalette': () => this.panels.toggleCommandPalette(),
    'app:toggleSidebar': () => this.workspace.toggleSidebar(),
    'app:toggleConsole': () => this.panels.toggleConsole(),
    'app:runAll': () => this.runAll(),
    'app:find': () => this.find(),
    'app:escape': () => this.handleEscapeKey(),
  };

  private registerKeyboardShortcuts(): void {
    this.keyboardShortcuts.registerMany(
      SHORTCUT_CATALOG
        .filter(entry => !!this.shortcutActions[entry.id])
        .map(entry => ({
          id: entry.id,
          combo: entry.combo,
          priority: entry.priority,
          action: this.shortcutActions[entry.id]!,
        })),
    );
  }

  private handleEscapeKey(): void {
    // Dialogs and menus close themselves, and only the topmost one should.
    if (document.querySelector('[aria-modal="true"], .rr-menu')) {
      return;
    }
    if (this.panels.showOutlinePanel()) {
      this.panels.showOutlinePanel.set(false);
    } else if (this.panels.showHistory()) {
      this.panels.toggleHistory();
    } else if (this.isRequestRunning) {
      void this.reqExec.cancelActiveRequest();
    }
  }
}
