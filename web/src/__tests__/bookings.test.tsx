import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { ReactNode } from 'react';
import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { configureApi } from '../api/http';
import { zhCN } from '../i18n/zh-CN';
import { forgetUnresolved } from '../components/CommandDialog';
import { BookingPage } from '../pages/consolidations/bookings';

// 验收标准_阶段12_试点准备.md 九 5 (V2.201): the carrier's refusal to cancel is recorded while its answer is awaited, by who may,
// with the evidence and the carrier's reason, on the revision the page read.

vi.mock('@tanstack/react-router', async (original) => ({
  ...(await original<object>()), useNavigate: () => vi.fn(), useParams: () => ({ id: 'BK' }), useSearch: () => ({}),
  Link: ({ children, to }: { children: ReactNode; to: string }) => <a href={to}>{children}</a>,
}));

const b = zhCN.bookings;
const sha = 'a'.repeat(64);
const stored = `EV-${'1'.repeat(32)}`;

describe('the carrier’s refusal to cancel (九 5)', () => {
  let client: QueryClient;
  let permissions: string[];
  let status: string;
  let sent: { url: string; body: Record<string, unknown>; ifMatch: string | null }[];
  const json = (body: unknown, code = 200) => Promise.resolve(new Response(JSON.stringify(body), { status: code, headers: { 'Content-Type': 'application/json', ETag: '"7"' } }));
  beforeEach(() => {
    permissions = ['book:*'];
    status = 'CANCELLATION_REQUESTED';
    sent = [];
    forgetUnresolved();
    vi.stubGlobal('fetch', (url: string, init?: RequestInit) => {
      const path = url.split('?')[0]!;
      if (path.endsWith('/v1/evidence-files') && init?.method === 'POST') return json({ storage_id: stored, sha256: sha, media_type: 'message/rfc822', size_bytes: 10 }, 201);
      if (init?.method === 'POST') {
        sent.push({ url: path, body: JSON.parse(String(init.body)) as Record<string, unknown>, ifMatch: new Headers(init.headers).get('If-Match') });
        return json({ booking_id: 'BK', status: 'CONFIRMED', revision: 8 });
      }
      if (path.endsWith('/v1/me')) return json({ actor_id: 'me', permissions, named_actions: [] });
      if (path.endsWith('/v1/bookings/BK')) return json({ booking_id: 'BK', status, kind: 'AIR_CONSOL', carrier_party_id: 'P-MU', legal_entity_id: 'LE', mawb_number: '781-12345675' });
      return json({ items: [] });
    });
    configureApi({ session: () => ({ token: 't', login: 'L' }), onUnauthorized: () => {} });
    client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  });
  afterEach(() => { cleanup(); client.clear(); vi.unstubAllGlobals(); });
  const show = () => render(<QueryClientProvider client={client}><BookingPage /></QueryClientProvider>);

  it('is sent with its evidence and reason, which is asked for first', async () => {
    show();
    fireEvent.click(await screen.findByRole('button', { name: b.actions.cancellationRefused }));
    const dialog = within(await screen.findByRole('dialog'));
    expect(dialog.getByText(b.notes.cancellationRefused)).toBeTruthy();
    fireEvent.change(dialog.getByLabelText(new RegExp(`^${zhCN.evidenceFile.label}`)), { target: { files: [new File(['From: a'], 'no.eml', { type: 'message/rfc822' })] } });
    await dialog.findByText(/no\.eml/);
    fireEvent.click(dialog.getByRole('button', { name: zhCN.command.submit }));
    await dialog.findByText(zhCN.command.required(b.fields.carrierReason));
    expect(sent).toHaveLength(0);
    fireEvent.change(dialog.getByLabelText(new RegExp(`^${b.fields.carrierReason}`)), { target: { value: ' 货已进站 ' } });
    fireEvent.click(dialog.getByRole('button', { name: zhCN.command.submit }));
    await waitFor(() => expect(sent).toHaveLength(1));
    expect(sent[0]).toMatchObject({ ifMatch: '"7"', body: { answer: { channel: 'EMAIL', reason_text: '货已进站', evidence: { storage_id: stored, sha256: sha } } } });
    expect(sent[0]!.url.endsWith('/v1/bookings/BK/cancellation-refused')).toBe(true);
  });

  it('is offered only while the answer is awaited, and only to who may record it', async () => {
    status = 'CONFIRMED';
    show();
    await screen.findByRole('button', { name: b.actions.cancellationRequest });
    expect(screen.queryByRole('button', { name: b.actions.cancellationRefused })).toBeNull();
    cleanup(); client.clear();
    status = 'CANCELLATION_REQUESTED';
    permissions = ['book:RecordCancellationConfirmed'];
    show();
    await screen.findByRole('button', { name: b.actions.cancellationConfirmed });
    expect(screen.queryByRole('button', { name: b.actions.cancellationRefused })).toBeNull();
  });
});
