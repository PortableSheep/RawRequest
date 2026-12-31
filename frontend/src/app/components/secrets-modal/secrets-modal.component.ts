import { Component, computed, effect, ElementRef, HostListener, inject, untracked, viewChild } from '@angular/core';

import { FormsModule } from '@angular/forms';
import { SecretService } from '../../services/secret.service';
import { ToastService } from '../../services/toast.service';
import { PanelVisibilityService } from '../../services/panel-visibility.service';
import { WorkspaceStateService } from '../../services/workspace-state.service';
import { FocusTrapDirective } from '../../directives/focus-trap.directive';
import { IconComponent } from '../icon/icon.component';
import {
  SecretRow, SortColumn, SortDirection,
  buildSecretRows, sortSecretRows, filterSecretRows, countSecretUsage, toggleSort,
  describeSecretBucket,
} from './secrets-modal.logic';
import { fileBaseName, fileScopedEnv, secretIdentity } from '../../services/secret-scope.logic';
import {
  normalizeEnvName,
  buildSecretSavedToast,
  buildSecretDeletedToast,
  buildVaultExportedToast,
  buildVaultFileName,
} from '../../logic/app/app.component.logic';

@Component({
  selector: 'app-secrets-modal',
  standalone: true,
  imports: [FormsModule, FocusTrapDirective, IconComponent],
  templateUrl: './secrets-modal.component.html',
  styleUrls: ['./secrets-modal.component.scss']
})
export class SecretsModalComponent {
  private readonly secretService = inject(SecretService);
  private readonly toast = inject(ToastService);
  readonly panels = inject(PanelVisibilityService);
  private readonly ws = inject(WorkspaceStateService);

  readonly isOpen = this.panels.showSecretsModal;
  readonly environments = this.ws.currentFileEnvironments;
  readonly allSecrets = this.secretService.allSecrets;
  readonly vaultInfo = this.secretService.vaultInfo;
  readonly fileContent = computed(() => this.ws.currentFileView().content);
  readonly currentFilePath = computed(() => this.ws.currentFileView().filePath || '');
  readonly currentFileName = computed(() => {
    const path = this.currentFilePath();
    return path ? fileBaseName(path) : '';
  });
  readonly orphanedFiles = computed<string[]>(() => this.vaultInfo()?.orphanedFiles ?? []);

  // Internal form state
  targetEnv = '';
  /** 'global' = shared by every file; 'file' = only the active tab's file. */
  targetScope: 'global' | 'file' = 'global';
  newKey = '';
  newValue = '';
  showValue = false;
  resetConfirmText = '';
  showResetConfirm = false;

  // Sort & filter state
  sortColumn: SortColumn = 'key';
  sortDirection: SortDirection = 'asc';
  filterQuery = '';
  filterEnvironment = '';
  editingSecret: { env: string; key: string } | null = null;
  editKey = '';
  editValue = '';
  savingEdit = false;
  private revealGeneration = 0;
  private failedValues = new Set<string>();

  // Delete confirmation state
  showDeleteConfirm = false;
  secretToDelete: { env: string; key: string } | null = null;
  secretToOverwrite: { env: string; key: string; value: string } | null = null;

  private wasOpen = false;

  constructor() {
    effect(() => {
      const open = this.isOpen();
      if (open && !this.wasOpen) {
        const draftKey = untracked(() => this.panels.secretDraftKey() ?? '');
        if (draftKey) this.newKey = draftKey;
        this.targetEnv = '';
        this.targetScope = 'global';
        this.resetConfirmText = '';
        this.showResetConfirm = false;
        this.filterQuery = '';
        this.filterEnvironment = '';
        this.isValuesRevealed = false;
        this.revealedValues = {};
        this.failedValues.clear();
        this.cancelEdit();
        this.showMasterPasswordPrompt = false;
        this.masterPasswordInput = '';
        this.masterPasswordConfirmInput = '';
        this.masterPasswordError = '';
        this.masterPasswordAttempt = 0;
        this.masterPasswordShake = false;
        this.showForgotPasswordConfirm = false;
        this.showDeleteConfirm = false;
        this.secretToDelete = null;
        this.secretToOverwrite = null;

        void this.initModalState();
      } else if (!open && this.wasOpen) {
        this.hideValues();
        this.masterPasswordInput = '';
        this.masterPasswordConfirmInput = '';
      }
      this.wasOpen = open;
    });
  }

  Object = Object;
  readonly secretIdentity = secretIdentity;

  private async initModalState(): Promise<void> {
    const info = await this.secretService.loadVaultInfo();
    if (this.isOpen() && info && !info.hasMasterPassword && this.getTotalSecretCount() > 0) {
      this.masterPasswordMode = 'set';
      this.masterPasswordInput = '';
      this.masterPasswordError = '';
      this.showMasterPasswordPrompt = true;
      this.focusMasterPasswordField();
    }
  }

  // Master password & value reveal state
  showMasterPasswordPrompt = false;
  masterPasswordInput = '';
  masterPasswordConfirmInput = '';
  masterPasswordMode: 'set' | 'verify' = 'verify';
  masterPasswordError = '';
  masterPasswordAttempt = 0;
  masterPasswordShake = false;
  showForgotPasswordConfirm = false;
  isValuesRevealed = false;
  revealedValues: Record<string, string> = {};

  private readonly masterPasswordField = viewChild<ElementRef<HTMLInputElement>>('masterPasswordField');

  private focusMasterPasswordField(): void {
    // Defer until after the @if block renders the input.
    setTimeout(() => {
      this.masterPasswordField()?.nativeElement.focus();
    }, 0);
  }

  @HostListener('document:keydown.escape')
  handleEscape(): void {
    if (!this.isOpen()) return;
    if (this.showDeleteConfirm) {
      this.cancelDelete();
      return;
    }
    if (this.secretToOverwrite) {
      this.cancelOverwrite();
      return;
    }
    if (this.showMasterPasswordPrompt) {
      if (this.showForgotPasswordConfirm) {
        this.showForgotPasswordConfirm = false;
        return;
      }
      this.showMasterPasswordPrompt = false;
      return;
    }
    if (this.showResetConfirm) {
      this.cancelReset();
      return;
    }
    if (this.editingSecret) {
      this.cancelEdit();
      return;
    }
    this.close();
  }

  close(): void {
    this.hideValues();
    this.masterPasswordInput = '';
    this.masterPasswordConfirmInput = '';
    this.panels.showSecretsModal.set(false);
  }

  handleShellClick(event: MouseEvent): void {
    if (event.target === event.currentTarget) {
      this.close();
    }
  }

  toggleShowValue(): void {
    this.showValue = !this.showValue;
  }

  getDisplayRows(): SecretRow[] {
    const usageCounts = countSecretUsage(this.fileContent());
    const rows = buildSecretRows(this.allSecrets(), usageCounts, this.orphanedFiles());
    const filtered = filterSecretRows(rows, this.filterQuery)
      .filter(row => !this.filterEnvironment || row.displayEnv === this.filterEnvironment);
    return sortSecretRows(filtered, this.sortColumn, this.sortDirection);
  }

  getFilterEnvironments(): string[] {
    const rows = buildSecretRows(this.allSecrets(), {});
    return [...new Set(rows.map(row => row.displayEnv))].sort((a, b) =>
      a === 'default' ? -1 : b === 'default' ? 1 : a.localeCompare(b));
  }

  describeBucket(bucket: string): string {
    return describeSecretBucket(bucket);
  }

  fileName(path: string): string {
    return fileBaseName(path);
  }

  /** Vault bucket the add form will write to. */
  resolveTargetBucket(): string {
    const env = normalizeEnvName(this.targetEnv);
    if (this.targetScope === 'file' && this.currentFilePath()) {
      return fileScopedEnv(this.currentFilePath(), env);
    }
    return env;
  }

  async cleanupOrphanedSecrets(): Promise<void> {
    const orphans = buildSecretRows(this.allSecrets(), {}, this.orphanedFiles()).filter((r) => r.isOrphan);
    if (!orphans.length) return;
    try {
      for (const row of orphans) {
        await this.secretService.removeSecret(row.env, row.key);
      }
      this.toast.info(`Removed ${orphans.length} orphaned secret${orphans.length === 1 ? '' : 's'}`);
    } catch (error) {
      console.error('Failed to clean up orphaned secrets', error);
      this.toast.error('Failed to clean up orphaned secrets');
    }
  }

  onSortClick(column: SortColumn) {
    const result = toggleSort(this.sortColumn, this.sortDirection, column);
    this.sortColumn = result.column;
    this.sortDirection = result.direction;
  }

  getSortIndicator(column: SortColumn): string {
    if (this.sortColumn !== column) return '';
    return this.sortDirection === 'asc' ? ' ▲' : ' ▼';
  }

  async handleSave() {
    if (!this.newKey.trim() || !this.newValue) return;
    const normalizedEnv = this.resolveTargetBucket();
    const normalizedKey = this.newKey.trim();
    if (this.allSecrets()[normalizedEnv]?.includes(normalizedKey)) {
      this.secretToOverwrite = {
        env: normalizedEnv,
        key: normalizedKey,
        value: this.newValue,
      };
      return;
    }
    await this.saveSecret(normalizedEnv, normalizedKey, this.newValue);
  }

  async confirmOverwrite(): Promise<void> {
    if (!this.secretToOverwrite) return;
    const { env, key, value } = this.secretToOverwrite;
    await this.saveSecret(env, key, value);
  }

  cancelOverwrite(): void {
    this.secretToOverwrite = null;
  }

  private async saveSecret(env: string, key: string, value: string): Promise<void> {
    try {
      await this.secretService.saveSecret(env, key, value);
      if (this.isValuesRevealed) {
        this.revealedValues[secretIdentity(env, key)] = value;
        this.failedValues.delete(secretIdentity(env, key));
      }
      this.toast.success(buildSecretSavedToast({ key, env: describeSecretBucket(env) }));
      this.newKey = '';
      this.newValue = '';
      this.secretToOverwrite = null;
    } catch (error) {
      console.error('Failed to save secret', error);
      this.toast.error('Failed to save secret');
    }
  }

  // --- Delete flow ---

  confirmDeleteSecret(env: string, key: string): void {
    this.secretToDelete = { env, key };
    this.secretService.confirmDeleteSecret(env, key);
    this.showDeleteConfirm = true;
  }

  async deleteSecret(): Promise<void> {
    try {
      const deletedKey = await this.secretService.deleteConfirmedSecret();
      if (deletedKey) {
        this.toast.info(buildSecretDeletedToast(deletedKey));
      }
    } catch (error) {
      console.error('Failed to delete secret', error);
      this.toast.error('Failed to delete secret');
    }
    this.showDeleteConfirm = false;
    this.secretToDelete = null;
  }

  cancelDelete(): void {
    this.showDeleteConfirm = false;
    this.secretToDelete = null;
    this.secretService.cancelDeleteSecret();
  }

  // --- Export / Reset ---

  async triggerExport(): Promise<void> {
    try {
      const payload = await this.secretService.exportVault();
      const fileName = buildVaultFileName(new Date());
      this.downloadSecretsFile(payload, fileName);
      this.toast.success(buildVaultExportedToast(fileName));
    } catch (error) {
      console.error('Failed to export secrets', error);
      this.toast.error('Failed to export secrets');
    }
  }

  confirmReset() {
    this.showResetConfirm = true;
    this.resetConfirmText = '';
  }

  cancelReset() {
    this.showResetConfirm = false;
    this.resetConfirmText = '';
  }

  async executeReset(): Promise<void> {
    if (!this.isResetEnabled) return;
    try {
      await this.secretService.resetVaultAndClear();
      this.hideValues();
      this.toast.info('Vault reset. Add new secrets to continue.');
    } catch (error) {
      console.error('Failed to reset vault', error);
      this.toast.error('Failed to reset vault');
    }
    this.showResetConfirm = false;
    this.resetConfirmText = '';
  }

  get isResetEnabled(): boolean {
    return this.resetConfirmText.trim().toUpperCase() === 'RESET';
  }

  getTotalSecretCount(): number {
    const secrets = this.allSecrets();
    return Object.values(secrets).reduce((sum, keys) => sum + (keys?.length || 0), 0);
  }

  onRevealClick() {
    const info = this.vaultInfo();
    if (info?.hasMasterPassword) {
      this.masterPasswordMode = 'verify';
    } else {
      this.masterPasswordMode = 'set';
    }
    this.masterPasswordInput = '';
    this.masterPasswordConfirmInput = '';
    this.masterPasswordError = '';
    this.masterPasswordAttempt = 0;
    this.masterPasswordShake = false;
    this.showForgotPasswordConfirm = false;
    this.showMasterPasswordPrompt = true;
    this.focusMasterPasswordField();
  }

  onMasterPasswordInput(): void {
    if (this.masterPasswordError || this.masterPasswordShake) {
      this.masterPasswordError = '';
      this.masterPasswordShake = false;
    }
  }

  onMasterPasswordShakeEnd(): void {
    this.masterPasswordShake = false;
  }

  hideValues() {
    this.revealGeneration++;
    this.isValuesRevealed = false;
    this.revealedValues = {};
    this.failedValues.clear();
    this.cancelEdit();
  }

  getRevealedValue(env: string, key: string): string | undefined {
    return this.revealedValues[secretIdentity(env, key)];
  }

  async loadSecretValue(env: string, key: string): Promise<void> {
    const generation = this.revealGeneration;
    const id = secretIdentity(env, key);
    try {
      // Exact bucket lookup: the table shows each stored value, not the
      // value that would win after scope/env fallback.
      const result = await this.secretService.getSecretValueExact(env, key);
      if (generation !== this.revealGeneration) return;
      if (result.found) {
        this.revealedValues[id] = result.value;
        this.failedValues.delete(id);
      } else {
        this.revealedValues[id] = '(error)';
        this.failedValues.add(id);
      }
    } catch (error) {
      console.error('Failed to get secret value', error);
      if (generation !== this.revealGeneration) return;
      this.revealedValues[id] = '(error)';
      this.failedValues.add(id);
    }
  }

  canUseValue(env: string, key: string): boolean {
    return this.isValuesRevealed && this.getRevealedValue(env, key) !== undefined
      && !this.failedValues.has(secretIdentity(env, key));
  }

  async copySecret(env: string, key: string): Promise<void> {
    if (!this.canUseValue(env, key)) return;
    try {
      await navigator.clipboard.writeText(this.getRevealedValue(env, key)!);
      this.toast.success('Secret copied to clipboard');
    } catch (error) {
      console.error('Failed to copy secret', error);
      this.toast.error('Failed to copy secret');
    }
  }

  startEdit(env: string, key: string): void {
    if (!this.canUseValue(env, key)) return;
    this.editingSecret = { env, key };
    this.editKey = key;
    this.editValue = this.getRevealedValue(env, key)!;
  }

  cancelEdit(): void {
    this.editingSecret = null;
    this.editKey = '';
    this.editValue = '';
  }

  async saveEdit(): Promise<void> {
    const original = this.editingSecret;
    const key = this.editKey.trim();
    const value = this.editValue;
    const generation = this.revealGeneration;
    if (!original || !key || !value || this.savingEdit) return;
    if (key !== original.key && this.allSecrets()[original.env]?.includes(key)) {
      this.toast.error('A secret with that key already exists in this environment and scope');
      return;
    }
    this.savingEdit = true;
    try {
      await this.secretService.saveSecret(original.env, key, value);
      if (this.isValuesRevealed && generation === this.revealGeneration) {
        this.revealedValues[secretIdentity(original.env, key)] = value;
      }
      if (key !== original.key) {
        try {
          await this.secretService.removeSecret(original.env, original.key);
          delete this.revealedValues[secretIdentity(original.env, original.key)];
        } catch (error) {
          console.error('Failed to remove original secret after rename', error);
          this.toast.error('New secret saved, but the original could not be removed');
          this.cancelEdit();
          return;
        }
      }
      this.toast.success(buildSecretSavedToast({ key, env: describeSecretBucket(original.env) }));
      this.cancelEdit();
    } catch (error) {
      console.error('Failed to update secret', error);
      this.toast.error('Failed to update secret');
    } finally {
      this.savingEdit = false;
    }
  }

  /** Pre-fetch every secret value in the vault so the table renders them
   *  immediately after the user unlocks, rather than requiring a per-row
   *  "Load" click. */
  private async loadAllSecretValues(): Promise<void> {
    const secrets = this.allSecrets();
    const tasks: Promise<void>[] = [];
    for (const [env, keys] of Object.entries(secrets)) {
      if (!keys) continue;
      for (const key of keys) {
        tasks.push(this.loadSecretValue(env, key));
      }
    }
    await Promise.all(tasks);
  }

  async submitMasterPassword(): Promise<void> {
    if (!this.masterPasswordInput) return;
    const generation = this.revealGeneration;
    try {
      if (this.masterPasswordMode === 'set') {
        if (this.masterPasswordInput !== this.masterPasswordConfirmInput) {
          this.masterPasswordError = 'Passwords do not match';
          this.triggerPasswordShake();
          return;
        }
        await this.secretService.setMasterPasswordAndRefresh(this.masterPasswordInput);
        if (generation !== this.revealGeneration) return;
        this.showMasterPasswordPrompt = false;
        this.isValuesRevealed = true;
        this.masterPasswordAttempt = 0;
        this.masterPasswordConfirmInput = '';
        this.masterPasswordInput = '';
        void this.loadAllSecretValues();
      } else {
        const valid = await this.secretService.verifyMasterPassword(this.masterPasswordInput);
        if (generation !== this.revealGeneration) return;
        if (valid) {
          this.showMasterPasswordPrompt = false;
          this.isValuesRevealed = true;
          this.masterPasswordAttempt = 0;
          this.masterPasswordShake = false;
          this.masterPasswordInput = '';
          void this.loadAllSecretValues();
        } else {
          this.masterPasswordAttempt += 1;
          this.masterPasswordError = `Incorrect password${this.masterPasswordAttempt > 1 ? ` (attempt ${this.masterPasswordAttempt})` : ''}`;
          this.triggerPasswordShake();
        }
      }
    } catch (error) {
      console.error('Master password operation failed', error);
      this.masterPasswordError = this.masterPasswordMode === 'set'
        ? 'Failed to set password'
        : 'Verification failed';
      this.triggerPasswordShake();
    }
  }

  private triggerPasswordShake(): void {
    this.masterPasswordShake = false;
    // Force the animation to replay on repeat failures by toggling the class
    // on a microtask boundary so Angular applies a true remove → add.
    queueMicrotask(() => {
      this.masterPasswordShake = true;
    });
  }

  // --- Forgot master password ---

  openForgotPasswordConfirm(): void {
    this.showForgotPasswordConfirm = true;
  }

  cancelForgotPassword(): void {
    this.showForgotPasswordConfirm = false;
  }

  async confirmForgotPasswordReset(): Promise<void> {
    try {
      await this.secretService.resetVaultAndClear();
      this.toast.info('Vault cleared. Set a new master password.');
      this.masterPasswordMode = 'set';
      this.masterPasswordInput = '';
      this.masterPasswordConfirmInput = '';
      this.masterPasswordError = '';
      this.masterPasswordAttempt = 0;
      this.masterPasswordShake = false;
      this.showForgotPasswordConfirm = false;
      this.hideValues();
      this.focusMasterPasswordField();
    } catch (error) {
      console.error('Failed to reset vault during forgot-password flow', error);
      this.toast.error('Failed to reset vault');
      this.showForgotPasswordConfirm = false;
    }
  }

  private downloadSecretsFile(content: string, fileName: string): void {
    const blob = new Blob([content], { type: 'application/json' });
    const url = URL.createObjectURL(blob);
    const anchor = document.createElement('a');
    anchor.href = url;
    anchor.download = fileName;
    anchor.click();
    URL.revokeObjectURL(url);
  }
}
