const ENTITIES: Record<string, string> = { '&lt;': '<', '&gt;': '>', '&quot;': '"', '&#39;': "'", '&amp;': '&' };

/** Splits highlighted HTML into tags, entities and single characters. */
function tokenize(html: string): string[] {
  return html.match(/<[^>]*>|&(?:lt|gt|quot|#39|amp);|[\s\S]/gu) ?? [];
}

/** The text a token shows, or '' for a tag. */
function tokenText(token: string): string {
  return ENTITIES[token] ?? (token.length > 1 && token[0] === '<' ? '' : token);
}

/** Plain text of highlighted HTML (tags removed, entities decoded). Not a sanitizer. */
export function htmlToText(html: string): string {
  return tokenize(html).map(tokenText).join('');
}

/** Wraps every case-insensitive occurrence of `query` in <mark>, across tags. */
export function markHtml(html: string, query: string): string {
  if (!query) return html;
  const tokens = tokenize(html);
  // Lowercasing can change a character's length, so keep the token each
  // lowercase position came from.
  let text = '';
  const source: number[] = [];
  tokens.forEach((token, index) => {
    const lower = tokenText(token).toLowerCase();
    text += lower;
    for (let i = 0; i < lower.length; i++) source.push(index);
  });
  const needle = query.toLowerCase();
  const marked = new Set<number>();
  for (let at = text.indexOf(needle); at >= 0; at = text.indexOf(needle, at + needle.length)) {
    for (let i = 0; i < needle.length; i++) marked.add(source[at + i]);
  }
  if (!marked.size) return html;
  let out = '';
  let open = false;
  tokens.forEach((token, index) => {
    const mark = marked.has(index);
    if (open && !mark) out += '</mark>';
    if (mark && !open) out += '<mark>';
    open = mark;
    out += token;
  });
  return open ? out + '</mark>' : out;
}
