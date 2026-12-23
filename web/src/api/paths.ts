// Matching a concrete API path to the contract's templates ("/v1/consolidations/{consolidation_id}").

/** A segment a path may have: the characters of an id (letters, digits, - _ . ~ : @), not "." or ".." and nothing the
 * browser would rewrite before sending (a backslash, a tab, a percent-encoded character) (十之三 L1). */
function goodSegment(seg: string): boolean {
  return /^[A-Za-z0-9_.~:@-]+$/.test(seg) && !/^\.+$/.test(seg);
}

/** Reports whether path, concrete, fits template segment by segment. */
export function matchesTemplate(path: string, template: string): boolean {
  const a = path.split('/');
  const b = template.split('/');
  if (a.length !== b.length) return false;
  return b.every((seg, i) => {
    const got = a[i]!;
    if (i > 0 && !goodSegment(got)) return false;
    return seg.startsWith('{') && seg.endsWith('}') ? !got.includes('{') : seg === got;
  });
}
