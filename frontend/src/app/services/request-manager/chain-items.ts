import type { ChainEntryPreview, Request, ResponseData, ResponsePreview } from '../../models/http.models';

export function toResponsePreview(response: ResponseData): ResponsePreview {
  const { requestPreview: _request, chainItems: _chain, processedUrl: _url, loadTestMetrics: _metrics, ...preview } = response;
  return preview;
}

export function buildChainItems(
  entries: Array<{ request: Request; index: number; response: ResponseData }>,
  primaryIndex: number
): ChainEntryPreview[] {
  return entries.map(({ request, index, response }) => {
    const sent = response.requestPreview ?? { name: request.name, method: request.method, url: request.url, headers: { ...request.headers } };
    return {
      id: `${request.name || request.method}-${index}`,
      label: request.name || request.title || `${request.method} ${sent.url}`.trim(),
      request: { ...sent, name: sent.name || request.name },
      response: toResponsePreview(response),
      isPrimary: index === primaryIndex
    };
  });
}
