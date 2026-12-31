import { TestBed } from '@angular/core/testing';
import { FileSaveService } from './file-save.service';
import { WorkspaceStateService } from './workspace-state.service';
import { HttpService } from './http.service';
import { HistoryStoreService } from './history-store.service';
import { WorkspaceFacadeService } from './workspace-facade.service';
import { ToastService } from './toast.service';
import { APP_BRIDGE, type AppBridgeContract } from './app-bridge.contract';

describe('FileSaveService', () => {
  let service: FileSaveService;
  let mockState: any;
  let mockHttp: any;
  let mockHistoryStore: any;
  let appBridgeMock: vi.Mocked<Partial<AppBridgeContract>>;

  beforeEach(() => {
    mockState = {
      getCurrentFile: vi.fn(),
      currentFileIndex: vi.fn().mockReturnValue(0),
      files: vi.fn().mockReturnValue([]),
      replaceFileAtIndex: vi.fn(),
      history: { set: vi.fn() },
    };
    mockHttp = {
      saveFiles: vi.fn(),
      loadHistory: vi.fn().mockResolvedValue([]),
    };
    mockHistoryStore = {
      delete: vi.fn(),
      set: vi.fn(),
    };
    appBridgeMock = {
      saveFileContents: vi.fn(),
      showSaveDialog: vi.fn(),
      migrateResponsesFromRunLocationToHttpFile: vi.fn(),
    };

    TestBed.configureTestingModule({
      providers: [
        FileSaveService,
        { provide: WorkspaceStateService, useValue: mockState },
        { provide: HttpService, useValue: mockHttp },
        { provide: HistoryStoreService, useValue: mockHistoryStore },
        { provide: WorkspaceFacadeService, useValue: {} },
        { provide: ToastService, useValue: { success: vi.fn(), error: vi.fn(), info: vi.fn() } },
        { provide: APP_BRIDGE, useValue: appBridgeMock },
      ],
    });
    service = TestBed.inject(FileSaveService);
  });

  /** Point both getCurrentFile() and files() at the same file, like the real state service. */
  function setCurrentFile(file: any): void {
    mockState.getCurrentFile.mockReturnValue(file);
    mockState.files.mockReturnValue(file ? [file] : []);
  }

  describe('saveCurrentFile', () => {
    it('should do nothing if no current file', async () => {
      mockState.getCurrentFile.mockReturnValue(null);
      await service.saveCurrentFile();
      expect(appBridgeMock.saveFileContents).not.toHaveBeenCalled();
    });

    it('should save to existing path without dialog', async () => {
      setCurrentFile({
        id: 'file1',
        filePath: '/test/file.http',
        content: 'GET /api',
        name: 'file.http',
      });
      appBridgeMock.saveFileContents.mockResolvedValue(undefined);

      const result = await service.saveCurrentFile();

      expect(result).toBe('saved');
      expect(appBridgeMock.saveFileContents).toHaveBeenCalledWith('/test/file.http', 'GET /api');
      expect(appBridgeMock.showSaveDialog).not.toHaveBeenCalled();
    });

    it('should show save dialog for new files', async () => {
      setCurrentFile({
        id: 'unsaved-1',
        filePath: '',
        content: 'POST /api',
        name: 'Untitled',
      });
      appBridgeMock.showSaveDialog.mockResolvedValue('/new/path.http');
      appBridgeMock.saveFileContents.mockResolvedValue(undefined);
      appBridgeMock.migrateResponsesFromRunLocationToHttpFile.mockResolvedValue(undefined);

      await service.saveCurrentFile();

      expect(appBridgeMock.showSaveDialog).toHaveBeenCalled();
      expect(appBridgeMock.saveFileContents).toHaveBeenCalledWith('/new/path.http', 'POST /api');
    });

    it('should not save if dialog is cancelled', async () => {
      setCurrentFile({
        id: 'unsaved-1',
        filePath: '',
        content: 'POST /api',
        name: 'Untitled',
      });
      appBridgeMock.showSaveDialog.mockResolvedValue('');

      const result = await service.saveCurrentFile();

      expect(result).toBe('cancelled');
      expect(appBridgeMock.saveFileContents).not.toHaveBeenCalled();
    });

    it('should treat "no path selected" as a cancel, not an error', async () => {
      setCurrentFile({
        id: 'unsaved-1',
        filePath: '',
        content: 'POST /api',
        name: 'Untitled',
      });
      appBridgeMock.showSaveDialog.mockRejectedValue(new Error('no path selected'));
      const spy = vi.spyOn(console, 'error').mockImplementation();

      const result = await service.saveCurrentFile();

      expect(result).toBe('cancelled');
      expect(spy).not.toHaveBeenCalled();
      spy.mockRestore();
    });

    it('should handle save errors gracefully', async () => {
      setCurrentFile({
        id: 'file1',
        filePath: '/test/file.http',
        content: 'GET /api',
        name: 'file.http',
      });
      appBridgeMock.saveFileContents.mockRejectedValue(new Error('disk full'));
      const spy = vi.spyOn(console, 'error').mockImplementation();

      const result = await service.saveCurrentFile();

      expect(result).toBe('error');
      expect(spy).toHaveBeenCalledWith('Failed to save file:', expect.any(Error));
      spy.mockRestore();
    });
  });

  describe('saveCurrentFileAs', () => {
    it('should do nothing if no current file', async () => {
      mockState.getCurrentFile.mockReturnValue(null);
      await service.saveCurrentFileAs();
      expect(appBridgeMock.showSaveDialog).not.toHaveBeenCalled();
    });

    it('should show dialog and save to new path', async () => {
      mockState.getCurrentFile.mockReturnValue({
        id: 'file1',
        filePath: '/old/path.http',
        content: 'GET /api',
        name: 'path.http',
      });
      appBridgeMock.showSaveDialog.mockResolvedValue('/new/path.http');
      appBridgeMock.saveFileContents.mockResolvedValue(undefined);
      mockState.files.mockReturnValue([{ id: 'new-id' }]);
      mockHttp.loadHistory.mockResolvedValue([]);

      await service.saveCurrentFileAs();

      expect(appBridgeMock.showSaveDialog).toHaveBeenCalled();
      expect(appBridgeMock.saveFileContents).toHaveBeenCalledWith('/new/path.http', 'GET /api');
      expect(mockState.replaceFileAtIndex).toHaveBeenCalled();
      expect(mockHttp.saveFiles).toHaveBeenCalled();
    });

    it('should not save if dialog is cancelled', async () => {
      mockState.getCurrentFile.mockReturnValue({
        id: 'file1',
        filePath: '/old/path.http',
        content: 'GET /api',
        name: 'path.http',
      });
      appBridgeMock.showSaveDialog.mockResolvedValue('');

      await service.saveCurrentFileAs();

      expect(appBridgeMock.saveFileContents).not.toHaveBeenCalled();
    });

    it('should handle errors gracefully', async () => {
      mockState.getCurrentFile.mockReturnValue({
        id: 'file1',
        filePath: '/old/path.http',
        content: 'GET /api',
        name: 'path.http',
      });
      appBridgeMock.showSaveDialog.mockRejectedValue(new Error('dialog error'));
      const spy = vi.spyOn(console, 'error').mockImplementation();

      await service.saveCurrentFileAs();

      expect(spy).toHaveBeenCalledWith('Failed to save file as:', expect.any(Error));
      spy.mockRestore();
    });
  });
});
