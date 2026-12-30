import { Injectable } from '@angular/core';

export interface ServiceConnection {
  baseUrl: string;
  token: string;
}

/**
 * Address and access token of the local service. They are only known once the
 * desktop shell has started it, so callers wait for `ready`.
 */
@Injectable({ providedIn: 'root' })
export class ServiceConnectionService {
  private resolveReady!: () => void;
  private readonly started = new Promise<void>((resolve) => (this.resolveReady = resolve));
  private connection: ServiceConnection = { baseUrl: '', token: '' };

  connect(connection: ServiceConnection): void {
    this.connection = { ...connection, baseUrl: connection.baseUrl.replace(/\/+$/, '') };
    this.resolveReady();
  }

  async ready(): Promise<ServiceConnection> {
    await this.started;
    return this.connection;
  }
}
