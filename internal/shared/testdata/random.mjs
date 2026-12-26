// Seeded random text and changes, with multi-byte text, emoji and combining marks.
export function rng(seed) {
  let a = seed >>> 0;
  const next = () => {
    a = (a + 0x6d2b79f5) >>> 0;
    let t = a;
    t = Math.imul(t ^ (t >>> 15), t | 1);
    t ^= t + Math.imul(t ^ (t >>> 7), t | 61);
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
  };
  next.int = (n) => Math.floor(next() * n);
  next.of = (list) => list[Math.floor(next() * list.length)];
  return next;
}

const atoms = [
  'a', 'b', ' ', ' ', 'the ', '.', '/', '!', '"', '\\', '<', '>', '&', '\t', '\n', '\n',
  'é', 'e\u0301', 'ß', 'ñ', 'Ω', 'ا', 'क\u094d\u200dष', '漢', '字', '한', 'ก\u0e49',
  '😀', '🙈', '👍🏽', '👩‍👩‍👧', '🇮🇩', '𝔘', '1️⃣', '\u202e', '\u200b', '\u2028', '\ufeff', '\ufffd', '\u0000',
];

export function text(r, max = 6) {
  let s = '';
  for (let n = 1 + r.int(max); n > 0; n--) s += r.of(atoms);
  return s;
}

// boundary moves a position that is inside a surrogate pair to its start.
export function boundary(s, i) {
  if (i > 0 && i < s.length && (s.charCodeAt(i) & 0xfc00) === 0xdc00 && (s.charCodeAt(i - 1) & 0xfc00) === 0xd800) return i - 1;
  return i;
}

// changes returns up to four changes of doc (a string with \n), for ChangeSet.of.
export function changes(r, doc, maxLen = 400) {
  const out = [];
  const count = r() < 0.85 ? 1 : 2 + r.int(3);
  for (let n = 0; n < count; n++) {
    let from = boundary(doc, r.int(doc.length + 1));
    let to = from;
    if (r() < 0.3 || doc.length > maxLen) to = boundary(doc, Math.min(doc.length, from + 1 + r.int(doc.length > maxLen ? 60 : 8)));
    const insert = to > from && r() < 0.5 ? '' : text(r, r() < 0.05 ? 60 : 6);
    if (to > from || insert) out.push({ from, to, insert });
  }
  out.sort((a, b) => a.from - b.from);
  // ChangeSet.of takes all ranges as positions of the same document. They must not overlap.
  return out.filter((c, i) => i === 0 || c.from >= out[i - 1].to);
}
