import type { RequestPreview } from '../models/http.models';
import { shellQuote } from './history-export';

export type CodeFormat = 'curl' | 'javascript' | 'python' | 'http';

export const CODE_FORMATS: ReadonlyArray<{ id: CodeFormat; label: string }> = [
  { id: 'curl', label: 'cURL' },
  { id: 'javascript', label: 'JavaScript (fetch)' },
  { id: 'python', label: 'Python (requests)' },
  { id: 'http', label: 'HTTP request' },
];

/**
 * Renders a sent request as code. Credentials in the preview are already
 * masked, so they have to be filled in before the code works.
 */
export function requestToCode(request: RequestPreview, format: CodeFormat): string {
  const graphql = request.method === 'GRAPHQL';
  const method = graphql ? 'POST' : request.method;
  const headers = Object.entries(request.headers ?? {});
  const { url, body } = request;
  switch (format) {
    case 'curl':
      return [
        `curl${method === 'GET' ? '' : ` -X ${method}`} ${shellQuote(url)}`,
        ...headers.map(([k, v]) => `-H ${shellQuote(`${k}: ${v}`)}`),
        ...(body ? [`--data-raw ${shellQuote(body)}`] : []),
      ].join(' \\\n  ');
    case 'javascript': {
      const options = { method, ...(headers.length ? { headers: request.headers } : {}), ...(body ? { body } : {}) };
      return `const response = await fetch(${JSON.stringify(url)}, ${JSON.stringify(options, null, 2)});\nconsole.log(response.status, await response.text());`;
    }
    case 'python': {
      // A JSON string is also a valid Python string.
      const args = [
        JSON.stringify(url),
        ...(headers.length ? [`headers={\n${headers.map(([k, v]) => `        ${JSON.stringify(k)}: ${JSON.stringify(v)},`).join('\n')}\n    }`] : []),
        ...(body ? [`data=${JSON.stringify(body)}.encode()`] : []),
      ];
      return `import requests\n\nresponse = requests.request(\n    ${[JSON.stringify(method), ...args].join(',\n    ')},\n)\nprint(response.status_code, response.text)`;
    }
    case 'http':
      return [`${request.method} ${url}`, ...headers.map(([k, v]) => `${k}: ${v}`), ...(body ? ['', body] : [])].join('\n');
  }
}
