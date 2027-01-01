import type { EditorState, Text } from '@codemirror/state';
import type { ParserDiagnostic } from '../../services/app-bridge.contract';
import type { EditorView } from '@codemirror/view';
import { computeRequestBlockIndex } from './editor-request-indexer.logic';
import { syntaxTree } from '@codemirror/language';
import { Diagnostic, linter, lintGutter } from '@codemirror/lint';

import {
  extractDependsTarget,
  extractPlaceholders,
  extractSetVarKeys,
  ENV_PLACEHOLDER_REGEX,
  isMethodLine,
  isSeparatorLine,
  REQUEST_REF_PLACEHOLDER_REGEX,
  SECRET_PLACEHOLDER_REGEX
} from '../../utils/http-file-analysis';

import { LOAD_TEST_KEYS } from './editor.constants';
import {
  buildChainVarsCache,
  buildDependsIndex,
  buildKnownLoadKeysSet,
  buildNameToIndex,
  buildSetVarsByRequest,
  collectDependsCycleDiagnostics,
  collectTimeoutDiagnosticsForLine,
  collectUnknownDependsDiagnostics,
  collectUnknownLoadKeyDiagnosticsForLine,
  collectUnknownVariableDiagnosticsForLine
} from './editor.lint.logic';

export type LintDeps = {
  getRequests: () => any[];
  getVariables: () => { [key: string]: string };
  getEnvironments: () => { [env: string]: { [key: string]: string } };
  getCurrentEnv: () => string;
  getSecrets: () => Partial<Record<string, string[]>>;
  getRequestIndexAtPos: (state: EditorState, pos: number) => number | null;
  /** Asks the parser that runs requests; optional so tests need no backend. */
  lintWithService?: (content: string) => Promise<ParserDiagnostic[]>;
};

export function createEditorLintExtensions(deps: LintDeps) {
  const sources = [linter((view) => computeDiagnostics(view, deps), { delay: 500 })];
  if (deps.lintWithService) {
    const ask = deps.lintWithService;
    sources.push(linter(async (view) => {
      try {
        return toEditorDiagnostics(view.state.doc, await ask(view.state.doc.toString()));
      } catch {
        return []; // the editor's own checks still apply
      }
    }, { delay: 800 }));
  }
  return [lintGutter(), ...sources];
}

/** The editor already reports these itself; showing both would repeat them. */
const COVERED_HERE = new Set(['load-unknown-key', 'bad-timeout']);

/** Converts the service parser's 1-based line/column findings to document offsets. */
export function toEditorDiagnostics(doc: Text, found: ParserDiagnostic[] | null | undefined): Diagnostic[] {
  const out: Diagnostic[] = [];
  for (const d of found ?? []) {
    if (COVERED_HERE.has(d.code) || d.line < 1 || d.line > doc.lines) continue;
    const line = doc.line(d.line);
    const from = Math.min(line.to, line.from + Math.max(0, d.column - 1));
    const endLine = d.endLine >= d.line && d.endLine <= doc.lines ? doc.line(d.endLine) : line;
    const to = Math.max(from, Math.min(endLine.to, endLine.from + Math.max(0, d.endColumn - 1)));
    out.push({ from, to: to > from ? to : line.to, severity: d.severity === 'error' ? 'error' : 'warning', message: d.message });
  }
  return out;
}

export function computeDiagnostics(view: EditorView, deps: LintDeps): Diagnostic[] {
  const diagnostics: Diagnostic[] = [];
  const requests = deps.getRequests() || [];

  const tree = syntaxTree(view.state);
  const knownLoadKeys = buildKnownLoadKeysSet(LOAD_TEST_KEYS);

  const nameToIndex = buildNameToIndex(requests);

  const vars = deps.getVariables() || {};
  const envs = deps.getEnvironments() || {};
  const envName = (deps.getCurrentEnv() || 'default').trim() || 'default';
  const currentEnvVars = envName ? envs[envName] || {} : {};

  const secrets = deps.getSecrets() || {};
  const secretKeys = new Set<string>([...(secrets[envName] || []), ...(secrets['default'] || [])]);

  const setVarsByRequest = buildSetVarsByRequest(requests);

  // Associate @depends lines to the next request method line so we can underline exactly the target token.
  const dependsTokenByRequestIndex: Array<{ target: string; from: number; to: number } | null> = [];
  let pendingDepends: { target: string; from: number; to: number } | null = null;
  let requestIndexForLine = -1;
  const blocks = computeRequestBlockIndex(view.state.doc);
  // Set below a request line until the first blank line, where the body starts.
  let inRequestHead = false;

  for (let lineNo = 1; lineNo <= view.state.doc.lines; lineNo++) {
    const line = view.state.doc.line(lineNo);
    const text = line.text;

    if (isSeparatorLine(text) || !text.trim()) {
      inRequestHead = false;
    }

    const trimmedStartIndex = text.length - text.trimStart().length;
    const lineType = tree.resolve(line.from + trimmedStartIndex, 1).name;

    // @load diagnostics (unknown keys)
    const trimmed = text.trimStart();
    if (lineType === 'AnnotationLine' && trimmed.toLowerCase().startsWith('@load')) {
      diagnostics.push(
        ...collectUnknownLoadKeyDiagnosticsForLine({
          lineFrom: line.from,
          trimmedStartIndex,
          trimmedText: trimmed,
          knownLoadKeys
        })
      );
    }

    // @timeout diagnostics (non-numeric)
    if (lineType === 'AnnotationLine' && trimmed.toLowerCase().startsWith('@timeout')) {
      diagnostics.push(
        ...collectTimeoutDiagnosticsForLine({
          lineFrom: line.from,
          trimmedStartIndex,
          trimmedText: trimmed
        })
      );
    }

    const depends = lineType === 'AnnotationLine' ? extractDependsTarget(text) : null;
    if (depends) {
      pendingDepends = { target: depends.target, from: line.from + depends.start, to: line.from + depends.end };
    }

    // Only count real request-start method lines; additional method lines within the same
    // request block are treated as invalid (must be separated by a real separator line).
    const block = blocks[requestIndexForLine + 1]?.line === line.from;
    if (block || (lineType === 'MethodLine' && isMethodLine(text))) {
      if (!block && inRequestHead) {
        const from = line.from + trimmedStartIndex;
        const to = Math.min(line.to, from + text.trimStart().length);
        diagnostics.push({
          from,
          to,
          severity: 'warning',
          message: 'Only one request line allowed per block; add a separator (### ...) before the next request or comment it out'
        });
      } else if (block) {
        requestIndexForLine++;
        inRequestHead = true;

        if (pendingDepends) {
          dependsTokenByRequestIndex[requestIndexForLine] = pendingDepends;
          pendingDepends = null;
        }
      } else if (/^\s*\S+\s*$/.test(text)) {
        diagnostics.push({
          from: line.from + trimmedStartIndex,
          to: line.to,
          severity: 'warning',
          message: 'Method line should include a URL (e.g. GET https://example.com)'
        });
      }
    }
  }

  // Build dependency graph using parsed requests, and emit errors for unknown targets/cycles.
  const dependsIndex = buildDependsIndex(requests, nameToIndex);

  diagnostics.push(
    ...collectUnknownDependsDiagnostics({
      requests,
      nameToIndex,
      dependsTokenByRequestIndex
    })
  );

  diagnostics.push(
    ...collectDependsCycleDiagnostics({
      dependsIndex,
      dependsTokenByRequestIndex
    })
  );

  // Structural request-block diagnostics using the Lezer tree.
  // These don't depend on the parsed request model and help catch structural mistakes early.
  {
    const doc = view.state.doc;
    const seenNames = new Map<string, { from: number; to: number }>();
    tree.iterate({
      enter: (node) => {
        if (node.type.name !== 'RequestBlock') return;

        let reqNode: any = tree.resolve(node.from, 1);
        while (reqNode && reqNode.name !== 'RequestBlock') reqNode = reqNode.parent;
        if (!reqNode) return;

        let sawBody = false;
        let multipartLikely = false;
        let sawContentBodyLine = false;

        // MethodLine is a direct child of RequestBlock (not wrapped in RequestLine).
        const methodNode = reqNode.getChild('MethodLine');
        const sawMethod = !!methodNode;
        const methodEnd = methodNode ? methodNode.to : -1;

    // Track whether we're inside a brace-based script block (< { ... } / > { ... }).
    // Lezer intentionally keeps the grammar simple and may classify script lines as HeaderLine
    // (e.g. JSON key/value pairs). We must suppress structural header/annotation diagnostics
    // while inside scripts.
    let pendingBraceScript = false;
    let inBraceScript = false;
    let braceDepth = 0;
    let braceStarted = false;
    const countChars = (text: string, ch: string): number => {
      let c = 0;
      for (let i = 0; i < text.length; i++) if (text[i] === ch) c++;
      return c;
    };
    const maybeUpdateScriptStateAndIsScriptLine = (fullLineText: string): boolean => {
      const trimmed = fullLineText.trimStart();

      const applyBraceCounts = () => {
        const openCount = countChars(fullLineText, '{');
        const closeCount = countChars(fullLineText, '}');
        if (openCount > 0) braceStarted = true;
        braceDepth += openCount - closeCount;
        if (braceStarted && braceDepth <= 0) {
          inBraceScript = false;
          braceDepth = 0;
          braceStarted = false;
        }
      };

      if (inBraceScript) {
        applyBraceCounts();
        return true;
      }

      if (pendingBraceScript) {
        // Common style: '<' then '{' on the next line.
        if (trimmed.startsWith('{')) {
          pendingBraceScript = false;
          inBraceScript = true;
          braceDepth = 0;
          braceStarted = false;
          applyBraceCounts();
          return true;
        }
        // If we didn't get '{' right after, stop treating this as a script block.
        pendingBraceScript = false;
      }

      if (trimmed === '<' || trimmed === '>') {
        pendingBraceScript = true;
        return true;
      }
      if ((trimmed.startsWith('<') || trimmed.startsWith('>')) && trimmed.includes('{')) {
        const rest = trimmed.slice(1).trimStart();
        if (rest.startsWith('{')) {
          inBraceScript = true;
          braceDepth = 0;
          braceStarted = false;
          applyBraceCounts();
          return true;
        }
      }
      return false;
    };
        const isIgnorableBodyLine = (text: string): boolean => {
          const t = text.trimStart();
          if (!t) return true;
          // Common comment styles in .http files / scripts.
          if (t.startsWith('#')) return true;
          if (t.startsWith('//')) return true;
          // Some users use ';' as a comment prefix.
          if (t.startsWith(';')) return true;
          return false;
        };
        const requestLines = reqNode.getChildren('RequestLine');
        for (const rl of requestLines) {
          const child = rl.firstChild;
          if (!child) continue;

          const kind = child.name;
          const raw = doc.sliceString(child.from, child.to);
          const trimmed = raw.trimStart();
          const lower = trimmed.toLowerCase();

      // Script blocks can be misclassified as headers/annotations (e.g. JSON with ':'),
      // but should not participate in structural ordering lint.
      const fullLineText = doc.lineAt(child.from).text;
      if (maybeUpdateScriptStateAndIsScriptLine(fullLineText)) {
        continue;
      }

          if (kind === 'BodyLine') {
            const bodyText = trimmed.trim();
            if (bodyText.length) {
              sawBody = true;
              if (!isIgnorableBodyLine(trimmed)) {
                sawContentBodyLine = true;
              }
              // Heuristics: common file upload / multipart payloads contain header-like lines in the body.
              if (bodyText.startsWith('--') || bodyText.includes('multipart/form-data')) {
                multipartLikely = true;
              }
              if (bodyText.startsWith('< ')) {
                multipartLikely = true;
              }
            }
            continue;
          }

          if (kind === 'HeaderLine') {
            // If the request itself declares multipart, don't warn about header-looking lines later.
            if (lower.startsWith('content-type:') && lower.includes('multipart/form-data')) {
              multipartLikely = true;
            }
          }

          if (sawMethod && kind === 'AnnotationLine' && !sawBody && child.from >= methodEnd) {
            if (
              lower.startsWith('@name') ||
              lower.startsWith('@depends') ||
              lower.startsWith('@timeout') ||
              lower.startsWith('@load') ||
              lower.startsWith('@no-history') ||
              lower.startsWith('@auth')
            ) {
              diagnostics.push({
                from: child.from,
                to: child.to,
                severity: 'warning',
                message: 'Annotation should appear before the request method line'
              });
              continue;
            }
          }

          if (sawBody && (kind === 'HeaderLine' || kind === 'AnnotationLine')) {
            if (kind === 'HeaderLine') {
              // Suppress for multipart/file-upload bodies where header-like lines are expected.
              if (!multipartLikely && sawContentBodyLine) {
                diagnostics.push({
                  from: child.from,
                  to: child.to,
                  severity: 'info',
                  message: 'Header appears after body content started'
                });
              }
              continue;
            }

            // AnnotationLine: only flag request-scoped annotations; ignore global var/env lines.
            if (
              sawContentBodyLine &&
              (lower.startsWith('@name') ||
                lower.startsWith('@depends') ||
                lower.startsWith('@timeout') ||
                lower.startsWith('@load') ||
                lower.startsWith('@no-history'))
            ) {
              diagnostics.push({
                from: child.from,
                to: child.to,
                severity: 'info',
                message: 'Annotation appears after body content started'
              });
            }
            continue;
          }

          if (kind === 'AnnotationLine') {
            if (lower.startsWith('@name')) {
              const nameArg = trimmed.slice('@name'.length).trim();
              if (!nameArg) {
                diagnostics.push({
                  from: child.from,
                  to: child.to,
                  severity: 'warning',
                  message: 'Missing @name value'
                });
              } else {
                const prev = seenNames.get(nameArg);
                if (prev) {
                  diagnostics.push({
                    from: child.from,
                    to: child.to,
                    severity: 'error',
                    message: `Duplicate @name "${nameArg}"`
                  });
                } else {
                  seenNames.set(nameArg, { from: child.from, to: child.to });
                }
              }
            }

            if (lower.startsWith('@depends')) {
              const dep = extractDependsTarget(trimmed);
              if (!dep) {
                diagnostics.push({
                  from: child.from,
                  to: child.to,
                  severity: 'warning',
                  message: 'Missing @depends target'
                });
              }
            }
          }
        }
      }
    });
  }

  // Precompute chain-variable availability per request (ancestors scripts + current pre-script).
  const chainVarsCache = buildChainVarsCache({ requests, dependsIndex, setVarsByRequest });

  // Scan document placeholders and warn on unknown variables.
  for (let lineNo = 1; lineNo <= view.state.doc.lines; lineNo++) {
    const line = view.state.doc.line(lineNo);
    const text = line.text;

    const trimmedStartIndex = text.length - text.trimStart().length;
    const requestIndexForPlaceholderLine = deps.getRequestIndexAtPos(view.state, line.from + trimmedStartIndex);

    const localMockParams = new Set<string>();
    if (
      requestIndexForPlaceholderLine !== null &&
      requestIndexForPlaceholderLine >= 0 &&
      requestIndexForPlaceholderLine < requests.length
    ) {
      const req = requests[requestIndexForPlaceholderLine];
      if (req && req.isMock && req.url) {
        const paramRegex = /\{\{([^}]+)\}\}/g;
        let match: RegExpExecArray | null;
        while ((match = paramRegex.exec(req.url)) !== null) {
          localMockParams.add(match[1].trim());
        }
      }
    }

    diagnostics.push(
      ...collectUnknownVariableDiagnosticsForLine({
        text,
        lineFrom: line.from,
        envName,
        vars,
        envs,
        currentEnvVars,
        secretKeys,
        requestIndexForPlaceholderLine,
        chainVarsCache,
        localMockParams
      })
    );
  }

  return diagnostics;
}
