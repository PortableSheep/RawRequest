import { getActiveEnvNameForFile, getCombinedVariablesForFile, previewText } from './env-vars';
import { buildChainItems } from './chain-items';
import type { FileTab } from '../../models/http.models';

describe('request-manager helpers', () => {
  describe('env-vars', () => {
    it('prefers file.selectedEnv over global env', () => {
      const file = {
        id: 'f1',
        name: 'n',
        filePath: '',
        content: '',
        variables: {},
        environments: { dev: { token: 'x' } },
        selectedEnv: 'dev',
        requests: [],
        responseData: []
      } as unknown as FileTab;

      expect(getActiveEnvNameForFile(file, 'prod')).toBe('dev');
    });

    it('falls back to global env, then default', () => {
      const file = {
        id: 'f1',
        name: 'n',
        filePath: '',
        content: '',
        variables: {},
        environments: {},
        selectedEnv: '',
        requests: [],
        responseData: []
      } as unknown as FileTab;

      expect(getActiveEnvNameForFile(file, 'prod')).toBe('prod');
      expect(getActiveEnvNameForFile(file, '')).toBe('default');
    });

    it('merges base vars then env vars (env overrides)', () => {
      const file = {
        id: 'f1',
        name: 'n',
        filePath: '',
        content: '',
        variables: { baseUrl: 'a', token: 'base' },
        environments: { dev: { token: 'dev', extra: '1' } },
        selectedEnv: 'dev',
        requests: [],
        responseData: []
      } as unknown as FileTab;

      const vars = getCombinedVariablesForFile(file, 'ignored');
      expect(vars['baseUrl']).toBe('a');
      expect(vars['token']).toBe('dev');
      expect(vars['extra']).toBe('1');
    });
  });

  it('previews known variables and leaves the rest', () => {
    expect(previewText('{{ host }}/{{id}}?k={{secret:k}}', { host: '{{base}}', base: 'http://b' })).toBe('http://b/{{id}}?k={{secret:k}}');
    expect(previewText('{{a}}', { a: '{{a}}' })).toBe('{{a}}');
  });

  it('builds chain items without nesting the chain inside itself', () => {
    const request = { method: 'GET', url: '{{h}}/u', headers: {} };
    const response = { status: 200, statusText: 'OK', headers: {}, body: 'x', responseTime: 1, isBinary: true, chainItems: [], requestPreview: { method: 'GET', url: 'http://h/u', headers: {} } };
    const [item] = buildChainItems([{ request, index: 3, response }], 3);
    expect(item).toMatchObject({ label: 'GET http://h/u', isPrimary: true, response: { isBinary: true } });
    expect(item.response).not.toHaveProperty('chainItems');
  });
});
