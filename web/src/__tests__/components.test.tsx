import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { useState } from 'react';
import { CommandDialog } from '../components/CommandDialog';
import { TextField } from '../components/Fields';
import { configureApi } from '../api/http';
import { formatAmount } from '../components/Values';

// 十一 7, 17: the command dialog in each of its outcomes, and the amounts.

type Sent = { url: string; init: RequestInit };
let sent: Sent[] = [];
let answers: Array<() => Response | Promise<Response>> = [];
const json = (status: number, body: unknown, headers: Record<string, string> = {}) =>
  new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json', ...headers } });

beforeEach(() => {
  sent = [];
  answers = [];
  vi.stubGlobal('fetch', (url: string, init: RequestInit) => {
    sent.push({ url, init });
    const next = answers.shift();
    if (!next) throw new Error('no answer left');
    return Promise.resolve(next());
  });
  configureApi({ session: () => ({ token: 't', login: 'L' }), onUnauthorized: () => {} });
});
afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

function Probe({ onReload, path = '/v1/parties/P-1/english-name' }: { onReload?: () => void; path?: string }) {
  const [name, setName] = useState('');
  const [rev, setRev] = useState(3);
  return (
    <CommandDialog open onOpenChange={() => {}} title="T" path={path} revision={rev} onReload={onReload ? () => { onReload(); setRev(5); } : undefined}
      body={() => (name ? { english_name: name, evidence_ref: 'E' } : '请填写英文名')}>
      <TextField label="英文名" value={name} onChange={setName} />
    </CommandDialog>
  );
}

const fill = (v: string) => fireEvent.change(screen.getByLabelText('英文名'), { target: { value: v } });
const submit = () => fireEvent.click(screen.getByRole('button', { name: '提交' }));

describe('the command dialog', () => {
  it('says what is missing before sending anything', () => {
    render(<Probe />);
    submit();
    expect(screen.getByRole('alert').textContent).toBe('请填写英文名');
    expect(sent).toHaveLength(0);
  });

  it('on success says 已提交 and cannot send the same form again', async () => {
    answers = [() => json(200, { new_revision: 4 }, { ETag: '"4"' })];
    render(<Probe />);
    fill('ACME');
    submit();
    await waitFor(() => expect(screen.getByRole('status').textContent).toContain('已提交'));
    expect(screen.getByRole('status').textContent).toContain('4');
    expect(screen.queryByRole('button', { name: '提交' })).toBeNull();
    expect(new Headers(sent[0]!.init.headers).get('If-Match')).toBe('"3"');
  });

  it('on a refusal says why in Chinese by its code and keeps the form', async () => {
    answers = [() => json(422, { code: 'ORG_PARTY_NOT_ACTIVE', status: 422, detail: 'party not active' })];
    render(<Probe />);
    fill('ACME');
    submit();
    await waitFor(() => expect(screen.getByRole('alert').textContent).toContain('交易方不是有效状态'));
    expect((screen.getByLabelText('英文名') as HTMLInputElement).value).toBe('ACME');
    expect(screen.getByRole('button', { name: '提交' })).toBeTruthy();
  });

  it('on a conflict asks to re-read, keeping the form', async () => {
    const reload = vi.fn();
    answers = [() => json(409, { code: 'VERSION_CONFLICT', status: 409 })];
    render(<Probe onReload={reload} />);
    fill('ACME');
    submit();
    await waitFor(() => expect(screen.getByRole('alert').textContent).toContain('被改过'));
    expect((screen.getByLabelText('英文名') as HTMLInputElement).value).toBe('ACME');
    fireEvent.click(screen.getByRole('button', { name: '重新读取' }));
    expect(reload).toHaveBeenCalled();
    // the dialog stays, the form kept; the record read again, its new revision is the one the next submit sends
    await waitFor(() => expect(screen.getByRole('status').textContent).toContain('已重新读取'));
    expect((screen.getByLabelText('英文名') as HTMLInputElement).value).toBe('ACME');
    answers = [() => json(200, { new_revision: 6 })];
    submit();
    await waitFor(() => expect(screen.getAllByRole('status').some((s) => s.textContent?.includes('已提交'))).toBe(true));
    expect(new Headers(sent[1]!.init.headers).get('If-Match')).toBe('"5"');
  });

  it('shows another 409 as its own reason, not as changed meanwhile', async () => {
    answers = [() => json(409, { code: 'ORG_ENTRY_EXISTS', status: 409 })];
    render(<Probe onReload={() => {}} />);
    fill('ACME');
    submit();
    await waitFor(() => expect(screen.getByRole('alert').textContent).toContain('这个编号已经用过了'));
    expect(screen.queryByRole('button', { name: '重新读取' })).toBeNull();
  });

  it('keeps an unknown result across closing: opening the dialog again resends the same command', async () => {
    const gone = () => json(504, {});
    answers = [gone, gone, gone, gone];
    const path = '/v1/parties/P-2/english-name';
    const first = render(<Probe path={path} />);
    fill('ACME');
    submit();
    await waitFor(() => expect(screen.getByRole('alert').textContent).toContain('结果不明'), { timeout: 8000 });
    first.unmount(); // the person closes it to go and look
    answers = [() => json(200, { new_revision: 4 })];
    render(<Probe path={path} />);
    expect(screen.getByRole('alert').textContent).toContain('结果不明');
    fireEvent.click(screen.getByRole('button', { name: '用同一个操作编号重发' }));
    await waitFor(() => expect(screen.getByRole('status').textContent).toContain('重发后服务器确认已经生效'));
    expect(new Set(sent.map((s) => new Headers(s.init.headers).get('Idempotency-Key'))).size).toBe(1);
  }, 15000);

  it('on an unknown result keeps the very command and resends it with the same key', async () => {
    const gone = () => json(504, {});
    answers = [gone, gone, gone, gone, () => json(200, { new_revision: 4 })];
    render(<Probe />);
    fill('ACME');
    submit();
    await waitFor(() => expect(screen.getByRole('alert').textContent).toContain('结果不明'), { timeout: 8000 });
    fireEvent.click(screen.getByRole('button', { name: '用同一个操作编号重发' }));
    await waitFor(() => expect(screen.getByRole('status').textContent).toContain('重发后服务器确认已经生效'));
    const keys = new Set(sent.map((s) => new Headers(s.init.headers).get('Idempotency-Key')));
    expect(keys.size).toBe(1);
    expect(new Set(sent.map((s) => s.init.body)).size).toBe(1);
  }, 15000);
});

describe('amounts', () => {
  it('read in their currency’s digits, with separators, never through a float', () => {
    expect(formatAmount('1234567.5', 2)).toBe('1,234,567.50');
    expect(formatAmount('-0.1', 2)).toBe('-0.10');
    expect(formatAmount('100', 0)).toBe('100');
    expect(formatAmount('12345678901234567.89', 2)).toBe('12,345,678,901,234,567.89');
    expect(formatAmount('1.005', 2)).toBe('1.005');
    expect(formatAmount('abc', 2)).toBe('abc');
  });
});
