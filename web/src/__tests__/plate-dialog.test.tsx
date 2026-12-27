import { useState } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { configureApi } from '../api/http';
import { zhCN } from '../i18n/zh-CN';
import { PlateDialog } from '../pages/movements/containers';

// V2.198's review (L5, L6): the plate corrected by somebody else while the dialog is open.

type Visit = Parameters<typeof PlateDialog>[0]['visit'];
const visitOf = (plate: Partial<Visit>) => ({ visit_id: 'CV-1', ...plate }) as Visit;
const input = (label: string) => screen.getByLabelText(label, { exact: false }) as HTMLInputElement;
const type = (label: string, value: string) => fireEvent.change(input(label), { target: { value } });
const submit = () => fireEvent.click(screen.getByRole('button', { name: zhCN.command.submit }));

let sent: Array<{ match: string | null; body: Record<string, unknown> }>;
beforeEach(() => {
  sent = [];
  vi.stubGlobal('fetch', (_: string, init?: RequestInit) => {
    sent.push({ match: new Headers(init?.headers).get('If-Match'), body: JSON.parse(String(init?.body)) as Record<string, unknown> });
    const [status, body] = sent.length === 1 ? [409, { code: 'VERSION_CONFLICT', status: 409 }] : [200, { visit_id: 'CV-1' }];
    return Promise.resolve(new Response(JSON.stringify(body), { status: status as number, headers: { 'Content-Type': 'application/json' } }));
  });
  configureApi({ session: () => ({ token: 't', login: 'L' }), onUnauthorized: () => {} });
});
afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

function Page() {
  const [read, setRead] = useState({ visit: visitOf({ tare_kg: 2200, max_gross_kg: 30480, plate_source: 'CSC_PLATE' }), revision: '"4"' });
  return <PlateDialog visit={read.visit} open onOpenChange={() => {}} revision={read.revision} onDone={() => {}}
    onReload={() => setRead({ visit: visitOf({ tare_kg: 2200, max_gross_kg: 32500, plate_source: 'CARRIER' }), revision: '"5"' })} />;
}

describe('the plate corrected (V2.198)', () => {
  it("keeps what the person typed and takes the rest as somebody else corrected it meanwhile", async () => {
    render(<Page />);
    expect(screen.getByText(/现在记的：皮重 2200 千克，最大总重 30480 千克 · CSC 铭牌。/)).toBeTruthy();
    type('箱皮重', '2300');
    type('原因', '看错一位');
    submit();
    fireEvent.click(await screen.findByRole('button', { name: zhCN.command.reload }));
    await waitFor(() => expect(input('最大总重').value).toBe('32500'));
    expect([input('箱皮重').value, input('铭牌来源').value, input('原因').value]).toEqual(['2300', 'CARRIER', '看错一位']);
    expect(screen.getByText(/现在记的：皮重 2200 千克，最大总重 32500 千克 · 承运人提供。/)).toBeTruthy();
    submit();
    await waitFor(() => expect(sent.length).toBe(2));
    expect(sent[1]).toEqual({ match: '"5"', body: expect.objectContaining({ tare_kg: 2300, max_gross_kg: 32500, plate_source: 'CARRIER', reason: '看错一位' }) as Record<string, unknown> });
  });
  it('offers no empty source of a plate recorded; of none recorded, one to choose', () => {
    const show = (visit: Visit) => render(<PlateDialog visit={visit} open onOpenChange={() => {}} revision={'"1"'} onDone={() => {}} onReload={() => {}} />);
    const choices = () => [...(input('铭牌来源') as unknown as HTMLSelectElement).options].map((o) => o.text);
    show(visitOf({ tare_kg: 2200, max_gross_kg: 30480, plate_source: 'CSC_PLATE' }));
    expect(choices()).toEqual(['CSC 铭牌', '承运人提供']);
    cleanup();
    show(visitOf({}));
    expect(choices()).toEqual(['请选择', 'CSC 铭牌', '承运人提供']);
  });
});
