// Matching a concrete API path to the contract's templates ("/v1/consolidations/{consolidation_id}").

/** A segment a path may not have: empty, "." or "..", plain or percent-encoded (the browser would resolve it). */
function badSegment(seg: string): boolean {
  return seg === '' || /^(\.|%2e)+$/i.test(seg);
}

/** Reports whether path, concrete, fits template segment by segment. */
export function matchesTemplate(path: string, template: string): boolean {
  const a = path.split('/');
  const b = template.split('/');
  if (a.length !== b.length) return false;
  return b.every((seg, i) => {
    const got = a[i]!;
    if (i > 0 && badSegment(got)) return false;
    return seg.startsWith('{') && seg.endsWith('}') ? !got.includes('{') : seg === got;
  });
}
