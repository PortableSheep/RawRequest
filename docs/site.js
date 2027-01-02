// Colours the .http and shell examples, and adds the copy buttons.
// Everything on the site reads fine without this file.
(() => {
  // A line becomes a list of [class, text] pieces; class '' is plain text.
  // Pieces are added as elements and text nodes, never as HTML.
  const METHODS = 'GET|POST|PUT|PATCH|DELETE|HEAD|OPTIONS|GRAPHQL|WEBSOCKET|GRPC';

  /** Splits text so that everything `pattern` matches gets the class `cls`. */
  function mark(text, pattern, cls) {
    const out = [];
    let last = 0;
    for (const m of text.matchAll(pattern)) {
      if (m.index > last) out.push(['', text.slice(last, m.index)]);
      out.push([cls, m[0]]);
      last = m.index + m[0].length;
    }
    if (last < text.length) out.push(['', text.slice(last)]);
    return out;
  }
  const vars = (text) => mark(text, /\{\{[^}]*\}\}/g, 'var');

  function httpLine(raw, state) {
    if (/^###/.test(raw)) {
      state.body = false;
      return [['sep', raw]];
    }
    if (/^\s*(#|\/\/)/.test(raw) && !/^#\s*@/.test(raw)) return [['comment', raw]];
    if (state.script) {
      if (/^\}/.test(raw)) state.script = false;
      return mark(raw, /'[^']*'|"[^"]*"/g, 'string');
    }
    if (/^[<>]\s*\{/.test(raw)) {
      state.script = !/\}\s*$/.test(raw);
      return [['', raw]];
    }
    let m = raw.match(/^(#\s*)?(@[\w.-]+)(.*)$/);
    if (m && !state.body) return [['', m[1] || ''], ['directive', m[2]], ...vars(m[3])];
    m = raw.match(new RegExp(`^(${METHODS})(\\s+)(.*)$`));
    if (m) {
      state.body = false;
      state.headers = true;
      return [['method', m[1]], ['', m[2]], ...vars(m[3])];
    }
    if (raw.trim() === '') {
      if (state.headers) {
        state.headers = false;
        state.body = true;
      }
      return [['', raw]];
    }
    m = raw.match(/^([\w-]+:)(\s.*)?$/);
    if (m && state.headers) return [['header', m[1]], ...vars(m[2] || '')];
    if (state.body) {
      // JSON keys stand out; placeholders inside the rest are still marked.
      return mark(raw, /"[^"]*"(?=\s*:)/g, 'directive').flatMap(([cls, text]) => (cls ? [[cls, text]] : vars(text)));
    }
    return vars(raw);
  }

  function shellLine(raw) {
    if (/^\s*#/.test(raw)) return [['comment', raw]];
    return raw.startsWith('$ ') ? [['prompt', '$ '], ['', raw.slice(2)]] : [['', raw]];
  }

  for (const code of document.querySelectorAll('pre > code[class*="language-"]')) {
    const lang = code.className.match(/language-(\w+)/)[1];
    const state = { body: false, headers: false, script: false };
    const paint = lang === 'http' ? (l) => httpLine(l, state) : lang === 'sh' ? shellLine : null;
    if (!paint) continue;
    const lines = code.textContent.replace(/\n$/, '').split('\n');
    const painted = document.createDocumentFragment();
    lines.forEach((line, n) => {
      for (const [cls, text] of paint(line)) {
        if (!text) continue;
        if (!cls) {
          painted.append(text);
          continue;
        }
        const piece = document.createElement('span');
        piece.className = `tok-${cls}`;
        if (cls === 'method') piece.dataset.m = text;
        piece.textContent = text;
        painted.append(piece);
      }
      if (n < lines.length - 1) painted.append('\n');
    });
    code.replaceChildren(painted);
  }

  // Light / dark switch. With no saved choice the page follows the system.
  const root = document.documentElement;
  const systemDark = window.matchMedia('(prefers-color-scheme: dark)');
  const current = () => root.dataset.theme || (systemDark.matches ? 'dark' : 'light');
  function syncPictures() {
    // Screenshots choose light or dark with a media query; follow the switch too.
    for (const source of document.querySelectorAll('picture > source[data-dark]')) {
      source.media = root.dataset.theme ? (root.dataset.theme === 'dark' ? 'all' : 'not all') : '(prefers-color-scheme: dark)';
    }
  }
  syncPictures();
  for (const button of document.querySelectorAll('button.theme')) {
    button.hidden = false;
    button.addEventListener('click', () => {
      const next = current() === 'dark' ? 'light' : 'dark';
      // Choosing what the system already shows goes back to following it.
      if (next === (systemDark.matches ? 'dark' : 'light')) {
        delete root.dataset.theme;
        try { localStorage.removeItem('theme'); } catch {}
      } else {
        root.dataset.theme = next;
        try { localStorage.setItem('theme', next); } catch {}
      }
      syncPictures();
    });
  }

  for (const button of document.querySelectorAll('button.copy')) {
    button.addEventListener('click', async () => {
      const code = button.parentElement.querySelector('code');
      if (!code) return;
      const text = code.textContent.replace(/^\$ /gm, '').trim();
      try {
        await navigator.clipboard.writeText(text);
        const label = button.textContent;
        button.textContent = 'Copied';
        setTimeout(() => (button.textContent = label), 1500);
      } catch {
        // Clipboard not available; the text can still be selected by hand.
      }
    });
  }
})();
