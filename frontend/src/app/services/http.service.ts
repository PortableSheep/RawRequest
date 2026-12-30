import { Injectable, inject } from '@angular/core';
import { Subject } from 'rxjs';
import {
  ActiveRunProgress,
  CookieInfo,
  FileTab,
  HistoryItem,
  LoadTestConfig,
  LoadTestMetrics,
  LoadTestResults,
  StreamMessage
} from '../models/http.models';
import { dirname, basename } from '../utils/path';
import { BACKEND_CLIENT } from './backend-client.contract';
import { ScriptConsoleService } from './script-console.service';
import { EventTransportService } from './event-transport.service';
import { calculateLoadTestMetrics as calculateLoadTestMetricsHelper } from './http/load-test-metrics';
import { runLoadTest } from './http/load-test-backend';
import { loadFileTabsFromStorage, saveFileTabsToStorage } from './http/file-tabs-storage';
import {
  addToHistory as addToHistoryHelper,
  clearHistory as clearHistoryHelper,
  loadHistory as loadHistoryHelper,
  type HistoryStorageDeps
} from './http/history-storage';
import type { RunPayload } from './http/run-payload';
import type { RunResult } from './http/run-result';

export interface DownloadProgress {
  requestId: string;
  downloaded: number;
  total: number; // -1 if unknown
}

/** Runs requests through the local service and stores tabs and history. */
@Injectable({
  providedIn: 'root'
})
export class HttpService {
  private readonly backend = inject(BACKEND_CLIENT);
  private readonly scriptConsole = inject(ScriptConsoleService);
  private readonly events = inject(EventTransportService);

  private readonly FILES_KEY = 'rawrequest_files';
  private readonly historyDeps: HistoryStorageDeps = {
    backend: this.backend,
    dirname,
    basename,
    log: { error: console.error, warn: console.warn }
  };

  /** Emits download progress events for large response bodies */
  readonly downloadProgress$ = new Subject<DownloadProgress>();
  /** Messages from WebSocket and streaming responses while they are open. */
  readonly stream$ = new Subject<StreamMessage & { requestId: string }>();

  constructor() {
    this.scriptConsole.init().catch(() => {
      // Console UI will surface errors; swallow to avoid blocking requests
    });
    this.events.on('request:download-progress', (data: any) => {
      if (data?.requestId) {
        this.downloadProgress$.next({
          requestId: data.requestId,
          downloaded: data.downloaded ?? 0,
          total: data.total ?? -1,
        });
      }
    });
    this.events.on('request:stream', (data: any) => {
      if (data?.requestId) this.stream$.next(data);
    });
  }

  /** Executes a request and everything it depends on. */
  run(payload: RunPayload): Promise<RunResult> {
    return this.backend.run(payload);
  }

  executeLoadTest(
    payload: RunPayload,
    config: LoadTestConfig,
    onProgress?: (progress: ActiveRunProgress) => void
  ): Promise<LoadTestResults> {
    return runLoadTest(
      payload.id,
      () => this.backend.startLoadTest({ ...payload, loadConfigJson: JSON.stringify(config) }),
      (event, callback) => this.events.on(event, callback),
      onProgress
    );
  }

  async cancelRequest(requestId: string): Promise<void> {
    if (requestId) await this.backend.cancelRequest(requestId);
  }

  sendMessage(requestId: string, message: string): Promise<void> {
    return this.backend.sendSessionMessage(requestId, message);
  }

  listCookies(file: Pick<FileTab, 'id' | 'filePath'>): Promise<CookieInfo[]> {
    return this.backend.listCookies(file.id, file.filePath ?? '');
  }

  /** Forgets the file's cookies and cached OAuth tokens. */
  clearSession(file: Pick<FileTab, 'id' | 'filePath'>): Promise<void> {
    return this.backend.clearSession(file.id, file.filePath ?? '');
  }

  // History management
  loadHistory(fileId: string, filePath?: string): Promise<HistoryItem[]> {
    return loadHistoryHelper(fileId, filePath, this.historyDeps);
  }

  clearHistory(fileId: string, filePath?: string): Promise<void> {
    return clearHistoryHelper(fileId, filePath, this.historyDeps);
  }

  addToHistory(fileId: string, item: HistoryItem, filePath?: string, options?: { noHistory?: boolean }): Promise<HistoryItem[]> {
    return addToHistoryHelper(fileId, item, filePath, this.historyDeps, options);
  }

  // File management
  loadFiles(): FileTab[] {
    return loadFileTabsFromStorage(this.FILES_KEY, localStorage, { error: console.error });
  }

  saveFiles(files: FileTab[]): void {
    saveFileTabsToStorage(this.FILES_KEY, files, localStorage, { error: console.error });
  }

  calculateLoadTestMetrics(results: LoadTestResults): LoadTestMetrics {
    return calculateLoadTestMetricsHelper(results);
  }
}
