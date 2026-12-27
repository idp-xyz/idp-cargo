import { afterEach, describe, expect, it, vi } from 'vitest';
import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { useState, type ReactNode } from 'react';
import { chosen, keepPeople, namesOf, nobodyTyped, peopleQuery, personOf, who, type Person } from '../api/people';
import { configureApi } from '../api/http';
import { FilterPerson, PersonInput } from '../components/PersonInput';
import { basisShown } from '../pages/customs/release';
import { reasonShown } from '../pages/settings/rules';
import { zhCN } from '../i18n/zh-CN';

// The people's names in place of their ids (V2.199; 验收标准_阶段12_试点准备.md 六).

const dora = { actor_id: '0b8f7c1e-0000-4000-8000-000000000001', name: '李朵', roles: ['docs'], recent: true };
const otto = { actor_id: 'fc92a315-0000-4000-8000-000000000002', name: '王伟', roles: ['ops'], recent: false };
const other = { actor_id: '77aa0b1c-0000-4000-8000-000000000003', name: '王伟', roles: ['finance'], recent: true };
const people: Person[] = [dora, otto, other];

afterEach(() => { cleanup(); keepPeople(null); vi.unstubAllGlobals(); });

describe('who did a thing', () => {
  it('is said by name, two of one name apart, an unknown id as it is, nobody as nothing', () => {
    expect(who(dora.actor_id)).toBe(dora.actor_id); // before the people are read
    keepPeople(people);
    expect([who(dora.actor_id), who(otto.actor_id), who(other.actor_id), who('ops-1'), who(undefined), who('')]).toEqual(['李朵', '王伟（fc92a315）', '王伟（77aa0b1c）', 'ops-1', '', '']);
    expect([who('cargo-worker'), who('inbound:IC-1')]).toEqual(['后台程序', '承运人报文（IC-1）']);
    keepPeople(null); // another person signs in
    expect(who(dora.actor_id)).toBe(dora.actor_id);
  });
  it('is named also inside the sentences the server writes (V2.199’s review, M3)', () => {
    keepPeople(people);
    expect(basisShown(`FIN has no decision; overridden by ${dora.actor_id} at 2026-12-27T02:00:00Z: the bank confirmed`)).toMatch(/^财务没有结论，李朵 在 .* 写明原因放行：the bank confirmed$/);
    expect(basisShown('the consignee is not named: a document to order is released against originals')).toBe('收货人不是记名的：凭指示的分单要凭正本放货');
    expect(reasonShown(`onboarding OB-1 withdrawn by ${dora.actor_id} at 2026-12-27T02:00:00Z; the reason is in the onboarding's record`)).toContain('李朵');
    expect(reasonShown(`onboarding OB-1: proposed by ${dora.actor_id} at 2026-12-27T02:00:00Z; held until the customer's owner confirms the onboarding, which approves it`)).toContain('李朵 提出');
  });
  it('is read once for the session, and a failure leaves the ids', async () => {
    configureApi({ session: () => ({ token: 't', login: 'L' }), onUnauthorized: () => {} });
    const answer = (status: number, body: unknown) => vi.stubGlobal('fetch', () => Promise.resolve(new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } })));
    answer(200, { items: people });
    await new QueryClient().fetchQuery(peopleQuery);
    expect(who(dora.actor_id)).toBe('李朵');
    keepPeople([]);
    answer(500, {});
    await expect(new QueryClient().fetchQuery(peopleQuery)).rejects.toThrow();
    expect(who(dora.actor_id)).toBe(dora.actor_id);
  });
});

describe('a colleague chosen (六 4)', () => {
  it('by the name shown, by a name only one has, by the id; a name two have or nobody has is nobody', () => {
    keepPeople(people);
    expect(namesOf(people).size).toBe(3);
    expect(['李朵', ' 李朵 ', '王伟（77aa0b1c）', dora.actor_id, '王伟', 'ops-7', ''].map(personOf))
      .toEqual([{ id: dora.actor_id }, { id: dora.actor_id }, { id: other.actor_id }, { id: dora.actor_id }, { shared: 2 }, { shared: 0 }, { shared: 0 }]);
  });
  it('people of one name whose ids begin alike are told apart, and nobody reads as the system (L4)', () => {
    const alike: Person[] = [{ actor_id: 'ops-user-1', name: '王伟' }, { actor_id: 'ops-user-2', name: '王伟' }, { actor_id: 'x-1', name: '后台程序' }];
    keepPeople(alike);
    expect(alike.map((p) => who(p.actor_id))).toEqual(['王伟（ops-user-1）', '王伟（ops-user-2）', '后台程序（x-1）']);
    expect(personOf('王伟（ops-user-2）')).toEqual({ id: 'ops-user-2' });
  });
  it('what is sent is an id or nothing: a shared name and an unknown one say why, an unknown id is asked about', () => {
    keepPeople(people);
    const k = zhCN.people;
    expect([chosen({ text: ' 李朵 ', asID: false }), chosen({ text: '王伟', asID: true }), chosen({ text: '李', asID: true }), chosen({ text: 'wang wei', asID: true }), chosen({ text: 'ops-7', asID: false }), chosen({ text: 'ops-7', asID: true })])
      .toEqual([{ id: dora.actor_id }, { problem: k.shared('王伟', 2), mayBeID: false }, { problem: k.nobody('李'), mayBeID: false }, { problem: k.nobody('wang wei'), mayBeID: false }, { problem: k.sayID('ops-7'), mayBeID: true }, { id: 'ops-7' }]);
    keepPeople([]); // read, and nobody in it
    expect(chosen({ text: '李朵', asID: false })).toEqual({ problem: k.nobody('李朵'), mayBeID: false });
    keepPeople(null);
    expect([chosen({ text: '李朵', asID: false }), chosen({ text: 'ops-7', asID: false }), chosen({ text: 'ops-7', asID: true })])
      .toEqual([{ problem: k.unread, mayBeID: false }, { problem: k.sayIDUnread('ops-7'), mayBeID: true }, { id: 'ops-7' }]);
  });

  const show = (form: () => ReactNode) => {
    keepPeople(people);
    configureApi({ session: () => ({ token: 't', login: 'L' }), onUnauthorized: () => {} });
    vi.stubGlobal('fetch', (url: string) => Promise.resolve(new Response(JSON.stringify({ items: url.includes('/v1/people') ? people : [] }), { status: 200, headers: { 'Content-Type': 'application/json' } })));
    const Form = form;
    return render(<QueryClientProvider client={new QueryClient()}><Form /></QueryClientProvider>);
  };
  it('the field says whom the text was taken for, and asks whether an unknown id is one', async () => {
    let given = nobodyTyped;
    const { container } = show(function Form() {
      const [x, setX] = useState(nobodyTyped);
      given = x;
      return <PersonInput label="转交给" value={x} onChange={setX} />;
    });
    // those seen lately first
    await waitFor(() => expect([...container.querySelectorAll('option')].map((o) => o.value)).toEqual(['李朵', '王伟（77aa0b1c）', '王伟（fc92a315）']));
    const input = screen.getByRole('combobox', { name: '转交给' });
    const type = (value: string) => fireEvent.change(input, { target: { value } });
    type('李朵');
    expect(chosen(given)).toEqual({ id: dora.actor_id });
    expect(screen.getByRole('status').textContent).toBe(`李朵，用户编号 ${dora.actor_id}`);
    type('王伟');
    expect(screen.getByRole('status').textContent).toBe('有 2 个人叫“王伟”：从名单里选，名字后面带编号');
    expect(screen.queryByRole('checkbox')).toBeNull();
    type('ops-7');
    const box = screen.getByRole('checkbox', { name: '“ops-7”是用户编号，这个人还没登录过' });
    fireEvent.click(box);
    expect(chosen(given)).toEqual({ id: 'ops-7' });
    type('ops-8'); // another text is asked about anew
    expect('problem' in chosen(given)).toBe(true);
  });
  it('the fields follow the list when it is read after the text was typed (the recheck’s N3)', async () => {
    configureApi({ session: () => ({ token: 't', login: 'L' }), onUnauthorized: () => {} });
    let answer: (r: Response) => void = () => {};
    let filter = '';
    vi.stubGlobal('fetch', (url: string) => (url.includes('/v1/people') ? new Promise<Response>((done) => { answer = done; }) : Promise.resolve(new Response('{"items":[]}', { status: 200, headers: { 'Content-Type': 'application/json' } }))));
    function Form() {
      const [x, setX] = useState(nobodyTyped);
      const [id, setId] = useState('');
      filter = id;
      return <><PersonInput label="转交给" value={x} onChange={setX} /><FilterPerson label="处理人" value={id} onChange={setId} /></>;
    }
    render(<QueryClientProvider client={new QueryClient()}><Form /></QueryClientProvider>);
    const said = () => screen.getAllByRole('status').map((s) => s.textContent);
    const type = (name: string, value: string) => fireEvent.change(screen.getByRole('combobox', { name }), { target: { value } });
    type('转交给', dora.actor_id);
    type('处理人', '李朵');
    fireEvent.click(screen.getByRole('checkbox', { name: `“${dora.actor_id}”是用户编号` }));
    expect(said()).toEqual(['', '姓名名单没有读到，按编号查找']);
    await waitFor(() => { answer(new Response(JSON.stringify({ items: people }), { status: 200, headers: { 'Content-Type': 'application/json' } })); expect(said()).toEqual([`李朵，用户编号 ${dora.actor_id}`, '']); });
    expect(filter).toBe(dora.actor_id);
    expect(screen.queryByRole('checkbox')).toBeNull();
  });
  it('a filter says below it why a name finds nothing, and is emptied from outside (L6)', async () => {
    let clear = () => {};
    show(function Form() {
      const [id, setId] = useState('');
      clear = () => setId('');
      return <FilterPerson label="处理人" value={id} onChange={setId} />;
    });
    const input = screen.getByRole<HTMLInputElement>('combobox', { name: '处理人' });
    fireEvent.change(input, { target: { value: '王伟' } });
    expect(screen.getByRole('status').textContent).toBe('有 2 个同名的人，从名单里选');
    fireEvent.change(input, { target: { value: '王' } });
    expect(screen.getByRole('status').textContent).toBe('名单里没有，按编号查找');
    fireEvent.change(input, { target: { value: '李朵' } });
    expect([screen.getByRole('status').textContent, input.value]).toEqual(['', '李朵']);
    act(() => clear());
    await waitFor(() => expect(input.value).toBe(''));
  });
});
