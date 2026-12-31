import { InjectionToken, inject } from '@angular/core';
import type { CookieInfo } from '../models/http.models';
import type { RunPayload } from './http/run-payload';
import type { RunResult } from './http/run-result';
import { ServiceBackendClientService } from './service-backend-client.service';

export interface BackendClientContract {
  run(payload: RunPayload): Promise<RunResult>;
  cancelRequest(requestId: string): Promise<void>;
  startLoadTest(payload: RunPayload & { loadConfigJson: string }): Promise<void>;
  sendSessionMessage(id: string, message: string): Promise<void>;
  listCookies(fileId: string, filePath: string): Promise<CookieInfo[]>;
  clearSession(fileId: string, filePath: string): Promise<void>;
  loadFileHistoryFromDir(fileId: string, dir: string): Promise<string>;
  loadFileHistoryFromRunLocation(fileId: string): Promise<string>;
  clearFileHistory(fileId: string, httpFilePath: string): Promise<void>;
  saveResponseFile(requestFilePath: string, responseJson: string): Promise<string>;
  saveResponseFileToRunLocation(fileId: string, responseJson: string): Promise<string>;
  getScriptLogs(): Promise<Array<{ timestamp: string; level: string; source: string; message: string }>>;
  clearScriptLogs(): Promise<void>;
  recordScriptLog(level: string, source: string, message: string): Promise<void>;

  // Secret management
  listSecrets(): Promise<Record<string, string[]>>;
  saveSecret(env: string, key: string, value: string): Promise<Record<string, string[]>>;
  deleteSecret(env: string, key: string): Promise<Record<string, string[]>>;
  getSecretValue(env: string, key: string): Promise<string>;
  getVaultInfo(): Promise<any>;
  hasMasterPassword(): Promise<boolean>;
  setMasterPassword(password: string): Promise<void>;
  verifyMasterPassword(password: string): Promise<boolean>;
  resetVault(): Promise<Record<string, string[]>>;
  exportSecrets(): Promise<Record<string, Record<string, string>>>;
}

export const BACKEND_CLIENT = new InjectionToken<BackendClientContract>('BACKEND_CLIENT', {
  providedIn: 'root',
  factory: () => inject(ServiceBackendClientService),
});
