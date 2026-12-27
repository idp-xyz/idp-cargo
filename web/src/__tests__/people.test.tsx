import { afterEach, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { useState } from 'react';
import { keepPeople, namesOf, peopleQuery, personOf, who, type Person } from '../api/people';
import { configureApi } from '../api/http';
import { PersonInput } from '../components/PersonInput';

// The people's names in place of their ids (V2.199; 验收标准_阶段12_试点准备.md 六).

const dora = { actor_id: '0b8f7c1e-0000-4000-8000-000000000001', name: '李朵', roles: ['docs'], recent: true };
const otto = { actor_id: 'fc92a315-0000-4000-8000-000000000002', name: '王伟', roles: ['ops'], recent: false };
const other = { actor_id: '77aa0b1c-0000-4000-8000-000000000003', name: '王伟', roles: ['finance'], recent: true };
const people: Person[] = [dora, otto, other];

afterEach(() => { cleanup(); keepPeople([]); vi.unstubAllGlobals(); });

describe('who did a thing', () => {
  it('is said by name, two of one name apart, an unknown id as it is, nobody as nothing', () => {
    expect(who(dora.actor_id)).toBe(dora.actor_id); // before the people are read
    keepPeople(people);
    expect([who(dora.actor_id), who(otto.actor_id), who(other.actor_id), who('ops-1'), who(undefined), who('')]).toEqual(['李朵', '王伟（fc92a315）', '王伟（77aa0b1c）', 'ops-1', '', '']);
    expect([who('cargo-worker'), who('inbound:IC-1')]).toEqual(['后台程序', '承运人报文（IC-1）']);
    keepPeople([]); // another person signs in
    expect(who(dora.actor_id)).toBe(dora.actor_id);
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
  it('by the name shown, by a name only one has, by the id; what names nobody stays what it is', () => {
    keepPeople(people);
    expect(namesOf(people).size).toBe(3);
    expect(['李朵', ' 李朵 ', '王伟（77aa0b1c）', dora.actor_id, '王伟', 'ops-7', ''].map((t) => personOf(people, t))).toEqual([dora.actor_id, dora.actor_id, other.actor_id, dora.actor_id, '王伟', 'ops-7', '']);
  });
  it('is given by the id and said by the name, which the hint tells apart from an id typed', async () => {
    keepPeople(people);
    configureApi({ session: () => ({ token: 't', login: 'L' }), onUnauthorized: () => {} });
    vi.stubGlobal('fetch', (url: string) => Promise.resolve(new Response(JSON.stringify({ items: url.includes('/v1/people') ? people : [] }), { status: 200, headers: { 'Content-Type': 'application/json' } })));
    let given = '';
    function Form() {
      const [id, setId] = useState('');
      given = id;
      return <PersonInput label="转交给" value={id} onChange={setId} />;
    }
    const { container } = render(<QueryClientProvider client={new QueryClient()}><Form /></QueryClientProvider>);
    // those seen lately first
    await waitFor(() => expect([...container.querySelectorAll('option')].map((o) => o.value)).toEqual(['李朵', '王伟（77aa0b1c）', '王伟（fc92a315）']));
    const input = screen.getByRole('combobox', { name: '转交给' });
    fireEvent.change(input, { target: { value: '李朵' } });
    expect(given).toBe(dora.actor_id);
    expect((input as HTMLInputElement).value).toBe('李朵');
    screen.getByText(`李朵，用户编号 ${dora.actor_id}`);
    fireEvent.change(input, { target: { value: '李' } });
    expect(given).toBe('李');
    screen.getByText('名单里没有，按用户编号 李 提交');
  });
});
