// Matching a concrete API path to the contract's templates ("/v1/consolidations/{consolidation_id}").

/** A segment a path may have (十之三 L1, 十一之三 M5): an id as encodeURIComponent writes it (so a Chinese id or one with
 * a colon is fine) or the plain characters of an id; never "." or "..", nor anything that decodes to a slash, a backslash
 * or a control character, nor a spelling the browser would rewrite before sending. */
function goodSegment(seg: string): boolean {
  let decoded: string;
  try {
    decoded = decodeURIComponent(seg);
  } catch {
    return false;
  }
  // eslint-disable-next-line no-control-regex
  if (decoded === '' || /^\.+$/.test(decoded) || /[/\\\u0000-\u001f\u007f]/.test(decoded)) return false;
  return seg === encodeURIComponent(decoded) || /^[A-Za-z0-9_.~:@-]+$/.test(seg);
}

/** A carrier's own message number (V2.195) may be any printable characters, a slash among them: it is one segment as
 * encodeURIComponent or Go's url.PathEscape writes it, as long as none of its parts between slashes is empty or dots alone, so
 * that whatever decodes the address on its way finds no other path in it. */
function goodMessageId(seg: string): boolean {
  let decoded: string;
  try {
    decoded = decodeURIComponent(seg);
  } catch {
    return false;
  }
  return /^(?:[A-Za-z0-9_.~$&+=:@!'()*-]|%[0-9A-Fa-f]{2})+$/.test(seg) && /^[!-~]+$/.test(decoded) && decoded.split(/[/\\]/).every((part) => part !== '' && !/^\.+$/.test(part));
}

/** Reports whether path, concrete, fits template segment by segment. */
export function matchesTemplate(path: string, template: string): boolean {
  const a = path.split('/');
  const b = template.split('/');
  if (a.length !== b.length) return false;
  return b.every((seg, i) => {
    const got = a[i]!;
    if (i > 0 && !goodSegment(got) && !(seg === '{message_id}' && goodMessageId(got))) return false;
    return seg.startsWith('{') && seg.endsWith('}') ? !got.includes('{') : seg === got;
  });
}
