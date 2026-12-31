import { Injectable, inject } from '@angular/core';
import type { CookieInfo } from '../models/http.models';
import type { BackendClientContract } from './backend-client.contract';
import type { RunPayload } from './http/run-payload';
import type { RunResult } from './http/run-result';
import { ServiceConnectionService } from './service-connection.service';

@Injectable({
  providedIn: 'root'
})
export class ServiceBackendClientService implements BackendClientContract {
  private readonly service = inject(ServiceConnectionService);

  private async postText(path: string, payload: object): Promise<string> {
    const { baseUrl, token } = await this.service.ready();
    let response: Response;
    try {
      response = await fetch(baseUrl + path, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json', Authorization: `Bearer ${token}` },
        body: JSON.stringify(payload),
      });
    } catch {
      throw new Error('The RawRequest service is not responding. Restart the app if this continues.');
    }
    const body = await response.text();
    if (!response.ok) {
      throw new Error(body.trim() || `Service error ${response.status} on ${path}`);
    }
    return body;
  }

  private async postVoid(path: string, payload: object): Promise<void> {
    await this.postText(path, payload);
  }

  private async postJSON<T>(path: string, payload: object): Promise<T> {
    const raw = await this.postText(path, payload);
    try {
      return JSON.parse(raw) as T;
    } catch (error) {
      throw new Error(`[ServiceBackend] ${path} returned invalid JSON: ${String(error)}`);
    }
  }

  run(payload: RunPayload): Promise<RunResult> {
    return this.postJSON('/v1/run', payload);
  }

  cancelRequest(requestId: string): Promise<void> {
    return this.postVoid('/v1/cancel-request', { requestId });
  }

  startLoadTest(payload: RunPayload & { loadConfigJson: string }): Promise<void> {
    return this.postVoid('/v1/start-load-test', payload);
  }

  sendSessionMessage(id: string, message: string): Promise<void> {
    return this.postVoid('/v1/session-send', { id, message });
  }

  listCookies(fileId: string, filePath: string): Promise<CookieInfo[]> {
    return this.postJSON('/v1/list-cookies', { fileId, filePath });
  }

  clearSession(fileId: string, filePath: string): Promise<void> {
    return this.postVoid('/v1/clear-session', { fileId, filePath });
  }

  loadFileHistoryFromDir(fileId: string, dir: string): Promise<string> {
    return this.postText('/v1/load-file-history-from-dir', { fileId, dir });
  }

  loadFileHistoryFromRunLocation(fileId: string): Promise<string> {
    return this.postText('/v1/load-file-history-from-run-location', { fileId });
  }

  clearFileHistory(fileId: string, httpFilePath: string): Promise<void> {
    return this.postVoid('/v1/clear-file-history', { fileId, httpFilePath });
  }

  saveResponseFile(requestFilePath: string, responseJson: string): Promise<string> {
    return this.postText('/v1/save-response-file', { requestFilePath, responseJson });
  }

  saveResponseFileToRunLocation(fileId: string, responseJson: string): Promise<string> {
    return this.postText('/v1/save-response-file-to-run-location', { fileId, responseJson });
  }

  getScriptLogs(): Promise<Array<{ timestamp: string; level: string; source: string; message: string }>> {
    return this.postJSON('/v1/get-script-logs', {});
  }

  clearScriptLogs(): Promise<void> {
    return this.postVoid('/v1/clear-script-logs', {});
  }

  recordScriptLog(level: string, source: string, message: string): Promise<void> {
    return this.postVoid('/v1/record-script-log', { level, source, message });
  }

  listSecrets(): Promise<Record<string, string[]>> {
    return this.postJSON('/v1/list-secrets', {});
  }

  saveSecret(env: string, key: string, value: string): Promise<Record<string, string[]>> {
    return this.postJSON('/v1/save-secret', { env, key, value });
  }

  deleteSecret(env: string, key: string): Promise<Record<string, string[]>> {
    return this.postJSON('/v1/delete-secret', { env, key });
  }

  getSecretValue(env: string, key: string): Promise<string> {
    return this.postText('/v1/get-secret-value', { env, key });
  }

  getVaultInfo(): Promise<any> {
    return this.postJSON('/v1/get-vault-info', {});
  }

  async hasMasterPassword(): Promise<boolean> {
    const res = await this.postJSON<{ result: boolean }>('/v1/has-master-password', {});
    return res.result;
  }

  setMasterPassword(password: string): Promise<void> {
    return this.postVoid('/v1/set-master-password', { password });
  }

  async verifyMasterPassword(password: string): Promise<boolean> {
    const res = await this.postJSON<{ result: boolean }>('/v1/verify-master-password', { password });
    return res.result;
  }

  resetVault(): Promise<Record<string, string[]>> {
    return this.postJSON('/v1/reset-vault', {});
  }

  exportSecrets(): Promise<Record<string, Record<string, string>>> {
    return this.postJSON('/v1/export-secrets', {});
  }
}
