// A PDF the API answers as base64 in JSON (DOC's rendered versions and dispatch copies), saved by the browser under a
// name: decoded here, handed over as a Blob and its object URL released at once.

export function base64Bytes(b64: string): Uint8Array {
  const bin = atob(b64);
  const out = new Uint8Array(bin.length);
  for (let i = 0; i < bin.length; i++) out[i] = bin.charCodeAt(i);
  return out;
}

export function saveBase64(name: string, b64: string, type = 'application/pdf'): void {
  saveBlob(name, new Blob([base64Bytes(b64) as BlobPart], { type }));
}

export function saveBlob(name: string, blob: Blob): void {
  const url = URL.createObjectURL(blob);
  const a = document.createElement('a');
  a.href = url;
  a.download = name;
  a.rel = 'noopener';
  document.body.appendChild(a);
  a.click();
  a.remove();
  setTimeout(() => URL.revokeObjectURL(url), 0);
}
