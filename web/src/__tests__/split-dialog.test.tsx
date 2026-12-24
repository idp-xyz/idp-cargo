import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { configureApi } from '../api/http';
import { zhCN } from '../i18n/zh-CN';
import { SplitDialog } from '../pages/operations/split';

// V2.189's review (M2, L1, L4): the split's dialog while what it shows is read again: the plan changed by someone else, a
// read that fails, targets that were not read.

vi.mock('@tanstack/react-router', async (original) => ({ ...(await original<object>()), useNavigate: () => () => {} }));

const json = (status: number, body: unknown) => new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } });
const kg = (amount: number) => ({ unit: 'KGM', amount });
const part = (id: string, packs: number, weight: number) => ({ obligation_id: id, obligation_version: 1, packs, obligation_packs: packs, gross_weight: kg(weight) });

let parts: ReturnType<typeof part>[];
let down: string[]; // the reads that fail
let sent: Array<Record<string, unknown>>;
let client: QueryClient;

beforeEach(() => {
  parts = [part('OB-1', 10, 500), part('OB-2', 8, 400)];
  [down, sent] = [[], []];
  vi.stubGlobal('fetch', (url: string, init?: RequestInit) => {
    if (init?.method === 'POST') {
      sent.push(JSON.parse(String(init.body)) as Record<string, unknown>);
      return Promise.resolve(json(201, { operation_id: 'OP-1', state: 'DONE' }));
    }
    if (down.some((d) => url.includes(d))) return Promise.resolve(json(500, { code: 'INTERNAL', status: 500 }));
    if (url.includes('/consol-membership')) return Promise.resolve(json(200, { live: true, consolidation: { consolidation_id: 'C-1', state: 'OPEN', kind: 'AIR_CONSOL' } }));
    if (url.includes('/cargo-lots')) return Promise.resolve(json(200, { items: [] }));
    if (url.includes('/v1/shipments/')) return Promise.resolve(json(200, { shipment_id: 'SH-1', parts }));
    if (url.includes('/v1/consolidations?')) return Promise.resolve(json(200, { items: [{ consolidation_id: 'C-2', planned_departure: '2026-12-26T00:00:00Z' }] }));
    if (url.includes('/v1/consolidations/')) return Promise.resolve(json(200, { consolidation_id: 'C-1', mode: 'AIR', kind: 'AIR_CONSOL', state: 'OPEN' }));
    return Promise.resolve(json(200, { items: [] }));
  });
  configureApi({ session: () => ({ token: 't', login: 'L' }), onUnauthorized: () => {} });
  client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
});
afterEach(() => {
  cleanup();
  client.clear();
  vi.unstubAllGlobals();
});

const show = () => render(<QueryClientProvider client={client}><SplitDialog shipmentId="SH-1" kind="SHORT_SHIP" onClose={() => {}} /></QueryClientProvider>);
const input = (label: string) => screen.getByLabelText(label, { exact: false }) as HTMLInputElement;
const type = (label: string, value: string) => fireEvent.change(input(label), { target: { value } });
// the query client tells the components in a timer of its own, after the reads are done: the form has them once that ran
const again = () => act(async () => { await client.refetchQueries(); await new Promise((told) => setTimeout(told)); });
const submit = () => fireEvent.click(screen.getByRole('button', { name: zhCN.command.submit }));
const retry = /重试|Retry/; // the design system's own word, English outside the app's language provider
async function filled() {
  show();
  await waitFor(() => input('分配'));
  type('分配', 'OB-1|1');
  type('留下的件数', '6');
  type('留下的毛重', '300');
  type('原因', '少到四件，明天补');
}

describe('the split’s dialog, read again', () => {
  it('sends the obligation chosen though the parts come in another order', async () => {
    await filled();
    parts = [parts[1]!, parts[0]!];
    await again();
    submit();
    await waitFor(() => expect(sent).toHaveLength(1));
    expect(sent[0]).toMatchObject({ obligation_id: 'OB-1', packs: 6, gross_weight: kg(300) });
  });

  it('sends nothing once the obligation chosen was changed, and says so; the choice is made again', async () => {
    await filled();
    parts = [parts[1]!, part('OB-1', 9, 450)];
    await again();
    await waitFor(() => expect(screen.getByRole('alert').textContent).toBe(zhCN.split.planChanged));
    expect(input('分配').value).toBe('');
    submit();
    expect(sent).toHaveLength(0);
    type('分配', 'OB-1|1');
    expect(screen.queryByRole('alert')?.textContent).not.toBe('');
    submit();
    await waitFor(() => expect(sent).toHaveLength(1));
    expect(sent[0]).toMatchObject({ obligation_id: 'OB-1', packs: 6 });
  });

  it('keeps the form when a read again fails', async () => {
    await filled();
    down = ['/v1/shipments/', '/v1/consolidations/'];
    await again();
    expect(input('留下的件数').value).toBe('6');
    submit();
    await waitFor(() => expect(sent).toHaveLength(1));
  });

  it('says in the dialog that it could not be read, and that the targets could not, each to be read again', async () => {
    down = ['/v1/shipments/SH-1'];
    show();
    await waitFor(() => screen.getByRole('button', { name: retry }));
    expect(screen.getByRole('dialog').textContent).toContain('SH-1');
    down = ['/v1/consolidations?'];
    fireEvent.click(screen.getByRole('button', { name: retry }));
    await waitFor(() => input('留下的件数'));
    await waitFor(() => screen.getByRole('button', { name: retry }));
    down = [];
    fireEvent.click(screen.getByRole('button', { name: retry }));
    await waitFor(() => expect(screen.queryByRole('button', { name: retry })).toBeNull());
    expect(screen.getByRole('option', { name: /C-2/ })).toBeTruthy();
  });
});
