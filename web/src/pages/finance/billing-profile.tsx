import { useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { Button, LoadingState } from '@idpxyz/ui-primitives';
import type { components } from '../../api/schema';
import { getJSON } from '../../api/http';
import { ApiError } from '../../api/problem';
import { useEnums } from '../../api/enums';
import { useCan } from '../../api/grants';
import { who } from '../../api/people';
import { zhCN } from '../../i18n/zh-CN';
import { DataTable } from '../../components/DataTable';
import { CommandDialog } from '../../components/CommandDialog';
import { SelectField, TextField } from '../../components/Fields';
import { Facts, Section } from '../../components/DetailPage';
import { ProblemView } from '../../components/ProblemView';
import { DateTime, Unset } from '../../components/Values';
import { enc, latest, maskedAccount, referenceProblem } from './shared';

// 开票资料 (验收标准_阶段11_界面.md 二十一 9), on the party's page: what a debit note and a fapiao print for the party. Its
// title and taxpayer number are ORG's, frozen by FIN at each version; the address, telephone and bank account are typed.
// Only whoever keeps the profiles or asks for fapiao sees the whole account.

const b = zhCN.finance.billing;
type Profile = components['schemas']['fin.BillingProfile'];
type Version = components['schemas']['fin.BillingProfileVersion'];

export interface ProfileForm {
  kind: string;
  address: string;
  phone: string;
  bank: string;
  account: string;
  evidence: string;
}

/** A new version's body on the version the person saw, or what is wrong with it: the bank and its account together. */
export function profileBody(form: ProfileForm, version: number): Record<string, unknown> | string {
  if (!form.kind) return zhCN.command.required(b.kind);
  const account = form.account.trim().toUpperCase();
  if (form.phone.trim() && !/^[0-9+() -]{3,30}$/.test(form.phone.trim())) return b.phoneWrong;
  if (!form.bank.trim() !== !account) return b.bankTogether;
  if (account && !/^[0-9A-Z ]{4,40}$/.test(account)) return b.accountWrong;
  return referenceProblem(b.evidence, form.evidence) ?? {
    buyer_kind: form.kind, registered_address: form.address.trim(), registered_phone: form.phone.trim(), bank_name: form.bank.trim(), bank_account: account, evidence_ref: form.evidence.trim(), expected_version: version,
  };
}

export function BillingProfilePanel({ partyId, country }: { partyId: string; country: string }) {
  const enums = useEnums();
  const allowed = useCan();
  const [editing, setEditing] = useState(false);
  const q = useQuery({
    queryKey: ['fin-billing-profile', partyId],
    queryFn: async ({ signal }) => {
      try {
        return (await getJSON<Profile>(`/v1/fin/billing-profiles/${enc(partyId)}`, signal)).data;
      } catch (e) {
        if (e instanceof ApiError && e.problem.status === 404) return null; // none set yet
        throw e;
      }
    },
  });
  if (q.isPending) return <LoadingState title={zhCN.states.loading} />;
  if (q.data === undefined) return <ProblemView error={q.error} onRetry={() => void q.refetch()} />;
  const versions = q.data?.versions ?? [];
  const now = latest(versions);
  const whole = allowed('fin:SetBillingProfile') || allowed('fin:RequestFapiao');
  const account = (v?: Version) => (whole ? v?.bank_account : maskedAccount(v?.bank_account));
  return (
    <>
      <Section title={b.title} actions={allowed('fin:SetBillingProfile') && <Button variant="outline" className="text-[14px]" onClick={() => setEditing(true)}>{now ? b.change : b.set}</Button>}>
        {!now ? <p role="status">{b.none}</p> : (
          <Facts rows={[
            [b.kind, enums.name('fin.buyer.kind', now.buyer_kind)],
            [zhCN.finance.notes.title, now.title],
            [b.taxpayer, now.taxpayer_number || <Unset />],
            [b.address, now.registered_address || <Unset />],
            [b.phone, now.registered_phone || <Unset />],
            [b.bank, now.bank_name || <Unset />],
            [b.account, account(now) || <Unset />],
            [b.evidence, now.evidence_ref],
            [b.version, String(now.version ?? '')],
          ]} />
        )}
        <p className="text-[13px] text-idpxyz-textMuted">{b.fromParty}</p>
      </Section>
      {versions.length > 0 && (
        <Section title={b.versions}>
          <DataTable caption={b.versions} rows={[...versions].reverse()} rowKey={(v) => String(v.version)}
            columns={[
              { id: 'version', header: b.version, accessorFn: (v) => v.version ?? 0, sortFn: 'basic' },
              { id: 'kind', header: b.kind, accessorFn: (v) => enums.name('fin.buyer.kind', v.buyer_kind) },
              { id: 'title', header: zhCN.finance.notes.title, accessorFn: (v) => v.title ?? '' },
              { id: 'taxpayer', header: b.taxpayer, accessorFn: (v) => v.taxpayer_number ?? '' },
              { id: 'bank', header: b.bank, accessorFn: (v) => [v.bank_name, account(v)].filter(Boolean).join(' ') },
              { id: 'by', header: b.setBy, accessorFn: (v) => who(v.set_by) },
              { id: 'at', header: b.setAt, accessorFn: (v) => v.set_at ?? '', cell: (c) => <DateTime at={c.row.original.set_at} /> },
            ]} />
        </Section>
      )}
      {editing && <ProfileDialog partyId={partyId} now={now} country={country} reload={() => void q.refetch()} close={() => setEditing(false)} />}
    </>
  );
}

function ProfileDialog({ partyId, now, country, reload, close }: { partyId: string; now?: Version; country: string; reload: () => void; close: () => void }) {
  const enums = useEnums();
  const qc = useQueryClient();
  const [version, setVersion] = useState(now?.version ?? 0); // the version the person saw when opening
  const [form, setForm] = useState<ProfileForm>({
    kind: now?.buyer_kind ?? (country === 'CN' ? 'CN_ENTERPRISE' : 'FOREIGN'), address: now?.registered_address ?? '', phone: now?.registered_phone ?? '', bank: now?.bank_name ?? '', account: now?.bank_account ?? '', evidence: '',
  });
  const set = (k: keyof ProfileForm) => (v: string) => setForm((x) => ({ ...x, [k]: v }));
  const newer = (now?.version ?? 0) !== version;
  return (
    <CommandDialog open onOpenChange={(v) => { if (!v) close(); }} title={now ? b.change : b.set} description={b.note} path={`/v1/fin/billing-profiles/${enc(partyId)}`}
      body={() => profileBody(form, version)} onReload={reload} onDone={() => { void qc.invalidateQueries({ queryKey: ['fin-billing-profile', partyId] }); close(); }}>
      {newer && <p role="status">{b.changedMeanwhile(now?.version ?? 0)} <Button variant="outline" className="text-[13px]" onClick={() => setVersion(now?.version ?? 0)}>{b.goOn}</Button></p>}
      <SelectField label={b.kind} value={form.kind} onChange={set('kind')} options={enums.options('fin.buyer.kind')} />
      <TextField label={b.address} value={form.address} onChange={set('address')} maxLength={300} />
      <TextField label={b.phone} hint={b.phoneHint} value={form.phone} onChange={set('phone')} maxLength={30} />
      <TextField label={b.bank} value={form.bank} onChange={set('bank')} maxLength={200} />
      <TextField label={b.account} value={form.account} onChange={set('account')} maxLength={40} />
      <TextField label={b.evidence} hint={zhCN.finance.referenceHint} value={form.evidence} onChange={set('evidence')} required maxLength={200} />
    </CommandDialog>
  );
}
