import { Injectable, inject } from '@angular/core';
import { Subject } from 'rxjs';

import { HttpService } from './http.service';
import { NotificationService } from './notification.service';
import { MockServerService } from './mock-server.service';
import { WorkspaceStateService } from './workspace-state.service';
import { FileTab, Request, ResponseData, ActiveRunProgress } from '../models/http.models';
import { buildChainItems } from './request-manager/chain-items';
import { buildRunPayload, isRelativeUrl, type RunPayload } from './http/run-payload';
import { isSuccessful, toResponseData, type RunStep } from './http/run-result';
import {
  applyResponseDataForFileId,
  applySessionVariables,
  buildCancelledResponse,
  buildFailureResponse,
  buildHistoryItem,
  buildLoadTestSummaryResponse,
  buildRequestId,
  decideLoadTestStatusText,
  explainMockServerOffline
} from './request-manager/request-manager.logic';

/**
 * Runs one request at a time (with its dependencies, or as a load test) and
 * writes the outcome into the workspace. The service process resolves
 * variables and secrets and executes scripts; this class only builds the
 * payload and stores results.
 */
@Injectable({
  providedIn: 'root'
})
export class RequestManagerService {
  private readonly httpService = inject(HttpService);
  private readonly notificationService = inject(NotificationService);
  private readonly mockServer = inject(MockServerService);
  private readonly ws = inject(WorkspaceStateService);

  readonly requestExecuted = new Subject<{ requestIndex: number; response: ResponseData }>();
  readonly requestProgress = new Subject<ActiveRunProgress>();

  private activeRequestId: string | null = null;

  async executeRequestByIndex(requestIndex: number, requestId?: string, indexes?: number[]): Promise<void> {
    const file = this.ws.files()[this.ws.currentFileIndex()];
    const request = file?.requests[requestIndex];
    if (!request || this.activeRequestId) return;

    const id = requestId ?? buildRequestId(file.id, requestIndex, Date.now());
    this.activeRequestId = id;
    const mock = this.mockServer.status();
    const payload = buildRunPayload({
      id,
      file,
      index: requestIndex,
      indexes,
      currentEnv: this.ws.currentEnv(),
      mockBaseUrl: mock.running ? `http://localhost:${mock.port}` : undefined
    });

    let response: ResponseData;
    try {
      if (isRelativeUrl(request.url) && !mock.running) {
        throw Object.assign(new Error(), { mockOffline: true });
      } else if (request.loadTest) {
        response = await this.runLoadTest(file, request, payload);
      } else {
        response = await this.run(file, requestIndex, payload);
      }
    } catch (error) {
      response = buildFailureResponse(error, request);
      if ((error as { mockOffline?: boolean })?.mockOffline) response = explainMockServerOffline(response, request.url);
      if (request.noHistory) response.noHistory = true;
      this.storeResponse(file.id, requestIndex, response);
    }

    this.activeRequestId = null;
    // Emit last, so a queued request cannot start while this one is running.
    this.requestExecuted.next({ requestIndex, response });
  }

  private async run(file: FileTab, requestIndex: number, payload: RunPayload): Promise<ResponseData> {
    const { steps, session } = await this.httpService.run(payload);
    const entries = steps.map((step) => {
      // A step from another file (@depends ../auth/login.http#login) has no
      // request in this one; show it from what was sent.
      const request = file.requests[step.index] ?? externalRequest(step);
      const response = toResponseData(step);
      const mockOffline = !!step.error && !step.skipped && isRelativeUrl(step.request?.url ?? step.url);
      return { request, index: step.index, response: mockOffline ? explainMockServerOffline(response, request.url) : response };
    });
    this.ws.onFilesChange(applySessionVariables(this.ws.files(), file.id, session));

    const primary = entries.find((entry) => entry.index === requestIndex);
    if (!primary || primary.response.cancelled) {
      const cancelled = buildCancelledResponse();
      this.storeResponse(file.id, requestIndex, cancelled);
      return cancelled;
    }

    const chainItems = buildChainItems(entries, requestIndex);
    // One private step makes the whole chain private: later steps can echo it.
    const noHistory = entries.some((entry) => !!entry.request.noHistory);
    const response: ResponseData = { ...primary.response, chainItems, ...(noHistory ? { noHistory } : {}) };
    this.storeResponse(file.id, requestIndex, response);
    await this.pushHistory(file, primary.request, response, noHistory);

    if (entries.length > 1) {
      const totalTime = entries.reduce((sum, entry) => sum + entry.response.responseTime, 0);
      this.notificationService.notifyChainComplete(entries.length, totalTime, entries.every((e) => isSuccessful(e.response)));
    } else {
      this.notificationService.notifyRequestComplete(primary.request.name, response.status, response.responseTime);
    }
    return response;
  }

  private async runLoadTest(file: FileTab, request: Request, payload: RunPayload): Promise<ResponseData> {
    const requestIndex = payload.index;
    const results = await this.httpService.executeLoadTest(
      payload,
      request.loadTest!,
      (progress) => this.requestProgress.next(progress)
    );
    const metrics = this.httpService.calculateLoadTestMetrics(results);
    const response = buildLoadTestSummaryResponse({
      metrics,
      results,
      statusText: decideLoadTestStatusText(results),
      method: request.method,
      url: request.url,
      name: request.name
    });
    if (request.noHistory) response.noHistory = true;
    this.storeResponse(file.id, requestIndex, response);
    await this.pushHistory(file, { ...request, method: `${request.method} (Load Test)` }, response, !!request.noHistory);
    this.notificationService.notifyLoadTestComplete(
      request.name,
      metrics.totalRequests,
      results.endTime - results.startTime,
      metrics.averageResponseTime
    );
    return response;
  }

  private storeResponse(fileId: string, requestIndex: number, response: ResponseData): void {
    this.ws.onFilesChange(applyResponseDataForFileId(this.ws.files(), fileId, requestIndex, response));
  }

  private async pushHistory(file: FileTab, request: Request, response: ResponseData, noHistory: boolean): Promise<void> {
    const entry = buildHistoryItem({ now: new Date(), method: request.method, fallbackUrl: request.url, response });
    const history = await this.httpService.addToHistory(file.id, entry, file.filePath, { noHistory });
    this.ws.onHistoryUpdated({ fileId: file.id, history });
  }

  async cancelActiveRequest(): Promise<void> {
    if (this.activeRequestId) await this.httpService.cancelRequest(this.activeRequestId);
  }
}

/** Stands in for a request that lives in another file. */
function externalRequest(step: RunStep): Request {
  return {
    name: step.request?.name || step.requestName || '',
    method: step.request?.method ?? step.method,
    url: step.request?.url ?? step.url,
    headers: {},
  } as Request;
}
