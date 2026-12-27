import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { useState } from 'react';
import { CommandDialog } from '../components/CommandDialog';
import { SelectField, TextField } from '../components/Fields';
import { configureApi } from '../api/http';
import { formatAmount } from '../components/Values';
import { clearSession, setSession } from '../auth/session';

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

  it('a refusal because something else changed keeps its reason and may be read again; a re-read that fails says so', async () => {
    let read: () => Promise<string> = () => Promise.reject(new Error('offline'));
    const Dialog = () => {
      const [name, setName] = useState('');
      return (
        <CommandDialog open onOpenChange={() => {}} title="T" path="/v1/parties/P-1/english-name" revision={3} onReload={() => read()} body={() => ({ english_name: name, evidence_ref: 'E' })}>
          <TextField label="英文名" value={name} onChange={setName} />
        </CommandDialog>
      );
    };
    answers = [() => json(422, { code: 'FIN_ACCRUAL_CLOSED', status: 422 })];
    render(<Dialog />);
    fill('ACME');
    submit();
    const again = await screen.findByRole('button', { name: '重新读取' });
    expect(screen.getByRole('alert').textContent).toContain('这笔预提已经最终匹配或释放');
    fireEvent.click(again);
    await waitFor(() => expect(screen.getByRole('status').textContent).toContain('没有读到最新的内容'));
    expect(screen.getByRole('alert').textContent).toContain('这笔预提已经最终匹配或释放'); // the reason stays
    read = () => Promise.resolve('"8"');
    fireEvent.click(screen.getByRole('button', { name: '重新读取' }));
    await waitFor(() => expect(screen.getByRole('status').textContent).toContain('已重新读取'));
    expect((screen.getByLabelText('英文名') as HTMLInputElement).value).toBe('ACME');
    answers = [() => json(200, { new_revision: 9 })];
    submit();
    await waitFor(() => expect(sent).toHaveLength(2));
    expect(new Headers(sent[1]!.init.headers).get('If-Match')).toBe('"8"'); // the revision read again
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

describe('a kept command (十一之三 复查 N1, N3)', () => {
  const far = Date.now() + 3_600_000;
  afterEach(() => clearSession());
  it('belongs to the sign-in that sent it: another person opening the same action starts afresh', async () => {
    setSession({ token: 'a', expiresAt: far, kind: 'dev', principal: 'dev:t/a', login: 'LA' });
    const gone = () => json(504, {});
    answers = [gone, gone, gone, gone];
    const path = '/v1/parties/P-3/english-name';
    const first = render(<Probe path={path} />);
    fill('ACME');
    submit();
    await waitFor(() => expect(screen.getByRole('alert').textContent).toContain('结果不明'), { timeout: 8000 });
    expect(screen.getByText(/"english_name": "ACME"/)).toBeTruthy(); // what would be resent is shown
    first.unmount();
    setSession({ token: 'b', expiresAt: far, kind: 'dev', principal: 'dev:t/b', login: 'LB' });
    render(<Probe path={path} />);
    expect(screen.queryByRole('button', { name: '用同一个操作编号重发' })).toBeNull();
    expect(screen.getByRole('button', { name: '提交' })).toBeTruthy();
  }, 15000);

  it('can be discarded by whoever kept it, to fill a new one', async () => {
    setSession({ token: 'a', expiresAt: far, kind: 'dev', principal: 'dev:t/a', login: 'LC' });
    const gone = () => json(504, {});
    answers = [gone, gone, gone, gone];
    render(<Probe path="/v1/parties/P-4/english-name" />);
    fill('ACME');
    submit();
    await waitFor(() => expect(screen.getByRole('alert').textContent).toContain('结果不明'), { timeout: 8000 });
    fireEvent.click(screen.getByRole('button', { name: '确认没有生效，放弃这条重新填' }));
    expect(screen.getByRole('button', { name: '提交' })).toBeTruthy();
  }, 15000);

  it('reads a revision given as a function when sending, from the page as it is then (十一之三 复查二 N4)', async () => {
    // like the ULD proposal: the revision depends on what the form says (the type), held in the page's state
    function Live() {
      const [type, setType] = useState('PMC');
      const revisions: Record<string, number> = { PMC: 2 };
      return (
        <CommandDialog open onOpenChange={() => {}} title="T" path="/v1/parties/P-5/uld-specs" revision={() => revisions[type] ?? 0}
          body={() => ({ uld_type: type, figures: [], evidence_ref: 'E' })}>
          <TextField label="板型" value={type} onChange={setType} />
        </CommandDialog>
      );
    }
    answers = [() => json(201, { new_revision: 1 })];
    render(<Live />);
    fireEvent.change(screen.getByLabelText('板型'), { target: { value: 'AKE' } });
    submit();
    await waitFor(() => expect(screen.getByRole('status').textContent).toContain('已提交'));
    expect(new Headers(sent[0]!.init.headers).get('If-Match')).toBe('"0"');
  });
});

describe('a choice from a list', () => {
  const texts = () => screen.getAllByRole('option').map((o) => o.textContent);
  it('says there is nothing to choose only while there is nothing', () => {
    const list = (options: { value: string; label: string }[]) => <SelectField label="批次" value="" onChange={() => {}} none="没有可装的批次" options={options} />;
    const { rerender } = render(list([]));
    expect(texts()).toEqual(['没有可装的批次']);
    rerender(list([{ value: 'L-1', label: 'L-1 · 6' }]));
    expect(texts()).toEqual(['请选择', 'L-1 · 6']);
  });
  it('keeps what choosing nothing means', () => {
    render(<SelectField label="舱位" value="" onChange={() => {}} empty="哪层都行" options={[{ value: 'LOWER', label: '下舱' }]} />);
    expect(texts()).toEqual(['哪层都行', '下舱']);
  });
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
