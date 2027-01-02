// Colours the .http and shell examples, and adds the copy buttons.
// Everything on the site reads fine without this file.
(() => {
  const esc = (s) => s.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;');
  const span = (cls, text, attrs = '') => `<span class="tok-${cls}"${attrs}>${text}</span>`;
  const vars = (html) => html.replace(/\{\{[^}]*\}\}/g, (m) => span('var', m));
  const METHODS = 'GET|POST|PUT|PATCH|DELETE|HEAD|OPTIONS|GRAPHQL|WEBSOCKET|GRPC';

  function httpLine(raw, state) {
    const line = esc(raw);
    if (/^###/.test(raw)) {
      state.body = false;
      return span('sep', line);
    }
    if (/^\s*(#|\/\/)/.test(raw) && !/^#\s*@/.test(raw)) return span('comment', line);
    if (state.script) {
      if (/^\}/.test(raw)) state.script = false;
      return line.replace(/('[^']*'|"[^"]*")/g, (m) => span('string', m));
    }
    if (/^[<>]\s*\{/.test(raw)) {
      state.script = !/\}\s*$/.test(raw);
      return line;
    }
    let m = raw.match(/^(#\s*)?(@[\w.-]+)(.*)$/);
    if (m && !state.body) return esc(m[1] || '') + span('directive', esc(m[2])) + vars(esc(m[3]));
    m = raw.match(new RegExp(`^(${METHODS})(\\s+)(.*)$`));
    if (m) {
      state.body = false;
      state.headers = true;
      return span('method', m[1], ` data-m="${m[1]}"`) + m[2] + vars(esc(m[3]));
    }
    if (raw.trim() === '') {
      if (state.headers) {
        state.headers = false;
        state.body = true;
      }
      return line;
    }
    m = raw.match(/^([\w-]+):(\s.*)?$/);
    if (m && state.headers) return span('header', esc(m[1]) + ':') + vars(esc(m[2] || ''));
    if (state.body) return vars(line.replace(/(&quot;|")([^"]*)\1(?=\s*:)/g, (s) => span('directive', s)));
    return vars(line);
  }

  function shellLine(raw) {
    if (/^\s*#/.test(raw)) return span('comment', esc(raw));
    return esc(raw).replace(/^(\$ )/, (p) => span('prompt', p));
  }

  for (const code of document.querySelectorAll('pre > code[class*="language-"]')) {
    const lang = code.className.match(/language-(\w+)/)[1];
    const text = code.textContent.replace(/\n$/, '');
    const state = { body: false, headers: false, script: false };
    const paint = lang === 'http' ? (l) => httpLine(l, state) : lang === 'sh' ? shellLine : null;
    if (paint) code.innerHTML = text.split('\n').map(paint).join('\n');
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
