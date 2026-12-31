import { Injectable, inject } from '@angular/core';
import type { HistoryItem } from '../models/http.models';
import { HttpService } from './http.service';

@Injectable({ providedIn: 'root' })
export class HistoryStoreService {
  private readonly http = inject(HttpService);
  private readonly cache = new Map<string, HistoryItem[]>();

  get(fileId: string): HistoryItem[] | undefined {
    return this.cache.get(fileId);
  }

  set(fileId: string, history: HistoryItem[]): void {
    this.cache.set(fileId, history);
  }

  delete(fileId: string): void {
    this.cache.delete(fileId);
  }

  clear(): void {
    this.cache.clear();
  }

  async load(fileId: string, filePath?: string): Promise<HistoryItem[]> {
    const previous = this.cache.get(fileId);
    const history = await this.http.loadHistory(fileId, filePath);
    // A save may publish newer history while this disk read is in flight.
    if (this.cache.get(fileId) !== previous) {
      return this.cache.get(fileId) ?? [];
    }
    this.cache.set(fileId, history);
    return history;
  }

  async ensureLoaded(fileId: string, filePath?: string): Promise<HistoryItem[]> {
    const cached = this.cache.get(fileId);

    if (cached !== undefined && cached.length > 0) {
      return cached;
    }
    return await this.load(fileId, filePath);
  }

  /** Delete stored history for a file (disk + cache). */
  async clearFor(fileId: string, filePath?: string): Promise<void> {
    await this.http.clearHistory(fileId, filePath);
    this.cache.set(fileId, []);
  }
}
