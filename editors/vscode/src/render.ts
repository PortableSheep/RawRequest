import { resultFailed, type RunResult } from './cli';

// Builds the response page. It has no scripts, and every value that comes from
// a response, a file or the CLI goes through escapeHtml before it is placed in
// the markup.

const MAX_BODY_CHARS = 2_000_000;

export function escapeHtml(value: unknown): string {
  return String(value ?? '')
    .replace(/&/g, '&amp;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;')
    .replace(/"/g, '&quot;')
    .replace(/'/g, '&#39;');
}

export function formatBytes(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes < 0) return '0 B';
  if (bytes < 1024) return `${bytes} B`;
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`;
  return `${(bytes / (1024 * 1024)).toFixed(1)} MB`;
}

export function formatDuration(ms: number): string {
  if (!Number.isFinite(ms) || ms < 0) return '0 ms';
  return ms < 1000 ? `${Math.round(ms)} ms` : `${(ms / 1000).toFixed(2)} s`;
}

/** Pretty-prints JSON bodies; anything else is returned as it came. */
export function formatBody(body: string, contentType = ''): { text: string; language: 'json' | 'text' } {
  const trimmed = body.trim();
  const looksJson = /json/i.test(contentType) || /^[[{]/.test(trimmed);
  if (trimmed && looksJson) {
    try {
      return { text: JSON.stringify(JSON.parse(trimmed), null, 2), language: 'json' };
    } catch {
      // not JSON after all
    }
  }
  return { text: body, language: 'text' };
}

export type Outcome = 'ok' | 'redirect' | 'failed' | 'skipped';

export function outcome(result: RunResult): Outcome {
  if (result.skipped) return 'skipped';
  if (resultFailed(result) || result.status >= 400) return 'failed';
  return result.status >= 300 ? 'redirect' : 'ok';
}

export interface RenderContext {
  /** File name shown in the heading. */
  file?: string;
  environment?: string;
  /** Shown instead of results when the run itself failed. */
  error?: string;
  /** Extra text under the error, such as what the CLI wrote to stderr. */
  detail?: string;
}

const STYLE = `
  body { font-family: var(--vscode-font-family); font-size: var(--vscode-font-size); color: var(--vscode-foreground); padding: 0 16px 24px; line-height: 1.45; }
  h1 { font-size: 1.1em; font-weight: 600; margin: 16px 0 4px; }
  .muted { color: var(--vscode-descriptionForeground); }
  .step { border: 1px solid var(--vscode-panel-border, rgba(128,128,128,.35)); border-radius: 4px; margin: 14px 0; padding: 10px 12px; }
  .line { display: flex; flex-wrap: wrap; gap: 8px; align-items: baseline; }
  .badge { font-weight: 600; padding: 1px 8px; border-radius: 3px; border: 1px solid currentColor; white-space: nowrap; }
  .ok { color: var(--vscode-testing-iconPassed, #3fb950); }
  .redirect { color: var(--vscode-charts-blue, #58a6ff); }
  .failed { color: var(--vscode-testing-iconFailed, #f85149); }
  .skipped { color: var(--vscode-descriptionForeground); }
  .method { font-weight: 600; }
  .url { font-family: var(--vscode-editor-font-family); word-break: break-all; }
  .message { margin: 8px 0 0; padding: 6px 8px; border-left: 3px solid currentColor; white-space: pre-wrap; word-break: break-word; }
  .warning { color: var(--vscode-editorWarning-foreground, #d29922); }
  details { margin-top: 10px; }
  summary { cursor: pointer; font-weight: 600; user-select: none; }
  pre { font-family: var(--vscode-editor-font-family); font-size: var(--vscode-editor-font-size); background: var(--vscode-textCodeBlock-background, rgba(128,128,128,.12)); padding: 10px; border-radius: 4px; overflow: auto; white-space: pre-wrap; word-break: break-word; margin: 6px 0 0; }
  table { border-collapse: collapse; margin-top: 6px; width: 100%; }
  td, th { text-align: left; vertical-align: top; padding: 2px 12px 2px 0; font-family: var(--vscode-editor-font-family); word-break: break-word; white-space: pre-wrap; }
  th { font-weight: 600; white-space: nowrap; width: 1%; }
  ul { list-style: none; padding: 0; margin: 6px 0 0; }
  li { padding: 1px 0; white-space: pre-wrap; word-break: break-word; }
  .tag { display: inline-block; min-width: 3.2em; font-weight: 600; }
`;

function section(title: string, content: string, open: boolean): string {
  return `<details${open ? ' open' : ''}><summary>${escapeHtml(title)}</summary>${content}</details>`;
}

function renderBody(result: RunResult): string {
  if (result.isBinary) {
    const kind = result.contentType ? ` (${escapeHtml(result.contentType)})` : '';
    return `<p class="muted">Binary response${kind}, ${escapeHtml(formatBytes(result.size))}. Not shown.</p>`;
  }
  if (!result.body) return '<p class="muted">No body.</p>';
  let { text } = formatBody(result.body, result.contentType);
  let note = '';
  if (text.length > MAX_BODY_CHARS) {
    text = text.slice(0, MAX_BODY_CHARS);
    note = `<p class="muted">Body cut off after ${escapeHtml(formatBytes(MAX_BODY_CHARS))}.</p>`;
  }
  return `<pre class="body">${escapeHtml(text)}</pre>${note}`;
}

function renderStep(result: RunResult, position: number, total: number): string {
  const state = outcome(result);
  const last = position === total;
  const badge = result.skipped
    ? 'Skipped'
    : result.status
      ? `${result.status} ${result.statusText.replace(new RegExp(`^${result.status}\\s*`), '')}`.trim()
      : 'No response';
  const parts: string[] = [];

  const heading = total > 1 ? `<span class="muted">Step ${position} of ${total}</span>` : '';
  const name = result.requestName ? `<strong>${escapeHtml(result.requestName)}</strong>` : '';
  parts.push(
    `<div class="line">${heading}${name}<span class="badge ${state}">${escapeHtml(badge)}</span>` +
      `<span class="muted">${escapeHtml(formatDuration(result.responseTime))}</span>` +
      `<span class="muted">${escapeHtml(formatBytes(result.size))}</span></div>`
  );
  parts.push(
    `<div class="line"><span class="method">${escapeHtml(result.method)}</span><span class="url">${escapeHtml(result.url)}</span></div>`
  );
  if (result.error) parts.push(`<div class="message failed">${escapeHtml(result.error)}</div>`);
  for (const warning of result.warnings) parts.push(`<div class="message warning">${escapeHtml(warning)}</div>`);

  if (result.assertions.length) {
    const passed = result.assertions.filter((a) => a.passed).length;
    const items = result.assertions
      .map(
        (a) =>
          `<li class="${a.passed ? 'ok' : 'failed'}"><span class="tag">${a.passed ? 'PASS' : 'FAIL'}</span>${escapeHtml(a.message)}` +
          (a.stage ? ` <span class="muted">(${escapeHtml(a.stage)})</span>` : '') +
          '</li>'
      )
      .join('');
    parts.push(section(`Tests (${passed}/${result.assertions.length} passed)`, `<ul>${items}</ul>`, true));
  }

  if (!result.skipped) {
    parts.push(section('Body', renderBody(result), last));
    const names = Object.keys(result.headers).sort((a, b) => a.localeCompare(b));
    const rows = names
      .map((key) => `<tr><th>${escapeHtml(key)}</th><td>${escapeHtml(result.headers[key])}</td></tr>`)
      .join('');
    parts.push(
      section(`Headers (${names.length})`, names.length ? `<table>${rows}</table>` : '<p class="muted">None.</p>', false)
    );
  }

  if (result.scriptLogs.length) {
    const items = result.scriptLogs
      .map(
        (log) =>
          `<li><span class="tag muted">${escapeHtml(log.level)}</span>${escapeHtml(log.message)}` +
          (log.source ? ` <span class="muted">(${escapeHtml(log.source)})</span>` : '') +
          '</li>'
      )
      .join('');
    parts.push(section(`Script log (${result.scriptLogs.length})`, `<ul>${items}</ul>`, last));
  }

  if (!result.skipped && result.timing.total > 0) {
    const t = result.timing;
    const rows = (
      [
        ['DNS lookup', t.dnsLookup],
        ['TCP connect', t.tcpConnect],
        ['TLS handshake', t.tlsHandshake],
        ['Time to first byte', t.timeToFirstByte],
        ['Content transfer', t.contentTransfer],
        ['Total', t.total],
      ] as const
    )
      .map(([label, value]) => `<tr><th>${label}</th><td>${escapeHtml(formatDuration(value))}</td></tr>`)
      .join('');
    parts.push(section('Timing', `<table>${rows}</table>`, false));
  }

  return `<section class="step">${parts.join('\n')}</section>`;
}

export function summarize(results: RunResult[]): string {
  // Counted the way the CLI decides its exit code: a 404 without a failing test is not a failure.
  const skipped = results.filter((r) => r.skipped).length;
  const failed = results.filter((r) => !r.skipped && resultFailed(r)).length;
  const passed = results.length - failed - skipped;
  const parts = [`${results.length} ${results.length === 1 ? 'request' : 'requests'}`, `${passed} passed`];
  if (failed) parts.push(`${failed} failed`);
  if (skipped) parts.push(`${skipped} skipped`);
  return parts.join(', ');
}

export function renderResponseHtml(results: RunResult[], context: RenderContext = {}): string {
  const where = [context.file, context.environment ? `environment ${context.environment}` : '']
    .filter(Boolean)
    .map(escapeHtml)
    .join(' &middot; ');
  const parts: string[] = [];
  parts.push(`<h1>${where || 'RawRequest'}</h1>`);
  if (context.error) {
    parts.push(`<div class="message failed">${escapeHtml(context.error)}</div>`);
    if (context.detail?.trim()) parts.push(`<pre>${escapeHtml(context.detail.trim())}</pre>`);
  } else if (!results.length) {
    parts.push('<p class="muted">No requests were run.</p>');
  } else if (results.length > 1) {
    parts.push(`<p class="muted">${escapeHtml(summarize(results))}</p>`);
  }
  results.forEach((result, i) => parts.push(renderStep(result, i + 1, results.length)));

  return `<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="UTF-8">
<meta http-equiv="Content-Security-Policy" content="default-src 'none'; style-src 'unsafe-inline';">
<meta name="viewport" content="width=device-width, initial-scale=1.0">
<title>RawRequest Response</title>
<style>${STYLE}</style>
</head>
<body>
${parts.join('\n')}
</body>
</html>`;
}
