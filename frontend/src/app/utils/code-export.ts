import type { RequestPreview } from '../models/http.models';
import { headerLines, shellQuote } from './history-export';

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
  const headers = headerLines(request.headers);
  const names = headers.map(([name]) => name.toLowerCase());
  const repeated = [...new Set(headers.map(([name]) => name).filter((name, i) => names.indexOf(name.toLowerCase()) !== i))];
  const { url, body } = request;
  switch (format) {
    case 'curl':
      return [
        // A body would turn curl's default into POST.
        `curl${method === 'GET' && !body ? '' : ` -X ${method}`} ${shellQuote(url)}`,
        ...headers.map(([k, v]) => `-H ${shellQuote(`${k}: ${v}`)}`),
        ...(body ? [`--data-raw ${shellQuote(body)}`] : []),
      ].join(' \\\n  ');
    case 'javascript': {
      const options = { method, ...(headers.length ? { headers: repeated.length ? headers : request.headers } : {}), ...(body ? { body } : {}) };
      return `const response = await fetch(${JSON.stringify(url)}, ${JSON.stringify(options, null, 2)});\nconsole.log(response.status, await response.text());`;
    }
    case 'python': {
      // A dict holds one value per name, which is all that requests can send.
      const combined = new Map<string, string>();
      for (const [name, value] of headers) {
        const before = combined.get(name);
        combined.set(name, before === undefined ? value : before + (name.toLowerCase() === 'cookie' ? '; ' : ', ') + value);
      }
      const note = repeated.length
        ? `# requests cannot repeat a header, so these are combined into one line: ${repeated.join(', ')}\n` : '';
      // A JSON string is also a valid Python string.
      const args = [
        JSON.stringify(url),
        ...(headers.length ? [`headers={\n${[...combined].map(([k, v]) => `        ${JSON.stringify(k)}: ${JSON.stringify(v)},`).join('\n')}\n    }`] : []),
        ...(body ? [`data=${JSON.stringify(body)}.encode()`] : []),
      ];
      return `import requests\n\n${note}response = requests.request(\n    ${[JSON.stringify(method), ...args].join(',\n    ')},\n)\nprint(response.status_code, response.text)`;
    }
    case 'http':
      return [`${request.method} ${url}`, ...headers.map(([k, v]) => `${k}: ${v}`), ...(body ? ['', body] : [])].join('\n');
  }
}
