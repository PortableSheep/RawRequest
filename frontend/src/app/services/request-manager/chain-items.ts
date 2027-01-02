import type { ChainEntryPreview, Request, ResponseData, ResponsePreview } from '../../models/http.models';

export function toResponsePreview(response: ResponseData): ResponsePreview {
  const { requestPreview: _request, chainItems: _chain, processedUrl: _url, loadTestMetrics: _metrics, ...preview } = response;
  return preview;
}

export function buildChainItems(
  entries: Array<{ request: Request; index: number; response: ResponseData }>,
  primaryIndex: number
): ChainEntryPreview[] {
  return entries.map(({ request, index, response }, position) => {
    const sent = response.requestPreview ?? { name: request.name, method: request.method, url: request.url, headers: { ...request.headers } };
    return {
      // Steps from other files all have index -1, so the position keeps ids apart.
      id: index < 0 ? `${response.source ?? 'external'}-${request.name || request.method}-${position}` : `${request.name || request.method}-${index}`,
      label: (request.name || request.title || `${request.method} ${sent.url}`.trim()) + (response.source ? ` (${response.source})` : ''),
      request: { ...sent, name: sent.name || request.name },
      response: toResponsePreview(response),
      isPrimary: index === primaryIndex
    };
  });
}
