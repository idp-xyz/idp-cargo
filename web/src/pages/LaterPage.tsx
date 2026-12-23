import { useParams, Link } from '@tanstack/react-router';
import { findItem } from '../shell/menu';
import { zhCN } from '../i18n/zh-CN';

// A menu item whose screen is not built yet (验收标准_阶段11_界面.md 十 7): which version brings it.

export function LaterPage() {
  const { item } = useParams({ strict: false }) as { item?: string };
  const it = item ? findItem(item) : undefined;
  return (
    <div className="flex-1 flex flex-col items-center justify-center gap-2 bg-idpxyz-editor p-6 h-full">
      <h1 className="text-[16px] font-medium text-idpxyz-textBright">{it?.label ?? zhCN.shell.notFound}</h1>
      {it?.version && <p className="text-[14px] text-idpxyz-text">{zhCN.shell.laterPage(it.version)}</p>}
      <Link to="/" className="text-[14px] text-idpxyz-accent underline">{zhCN.shell.backHome}</Link>
    </div>
  );
}

export function NotFoundPage() {
  return (
    <div className="flex-1 flex flex-col items-center justify-center gap-2 bg-idpxyz-editor p-6 h-full">
      <h1 className="text-[16px] font-medium text-idpxyz-textBright">{zhCN.shell.notFound}</h1>
      <Link to="/" className="text-[14px] text-idpxyz-accent underline">{zhCN.shell.backHome}</Link>
    </div>
  );
}
