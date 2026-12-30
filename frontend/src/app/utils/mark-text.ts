/** Plain text of highlighted HTML (tags removed, entities decoded). */
export function htmlToText(html: string): string {
  return html.replace(/<[^>]*>/g, '').replace(/&(lt|gt|quot|#39|amp);/g, (_, name: string) => ENTITIES[name]);
}

const ENTITIES: Record<string, string> = { lt: '<', gt: '>', quot: '"', '#39': "'", amp: '&' };

/** Wraps every case-insensitive occurrence of `query` in <mark>, across tags. */
export function markHtml(html: string, query: string): string {
  if (!query) return html;
  const tokens = html.match(/<[^>]*>|&(?:lt|gt|quot|#39|amp);|[\s\S]/g) ?? [];
  const isTag = (t: string) => t.length > 1 && t[0] === '<';
  const text = tokens.filter((t) => !isTag(t)).map((t) => (t.length > 1 ? ENTITIES[t.slice(1, -1)] : t)).join('').toLowerCase();
  const needle = query.toLowerCase();
  const marked = new Set<number>();
  for (let at = text.indexOf(needle); at >= 0; at = text.indexOf(needle, at + needle.length)) {
    for (let i = 0; i < needle.length; i++) marked.add(at + i);
  }
  if (!marked.size) return html;
  let out = '';
  let open = false;
  let pos = 0;
  for (const token of tokens) {
    const mark = !isTag(token) && marked.has(pos);
    if (open && !mark) out += '</mark>';
    if (mark && !open) out += '<mark>';
    open = mark;
    out += token;
    if (!isTag(token)) pos++;
  }
  return open ? out + '</mark>' : out;
}
