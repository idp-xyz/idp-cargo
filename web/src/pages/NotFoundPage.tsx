import { Link } from '@tanstack/react-router';
import { zhCN } from '../i18n/zh-CN';

export function NotFoundPage() {
  return (
    <div className="flex-1 flex flex-col items-center justify-center gap-2 bg-idpxyz-editor p-6 h-full">
      <h1 className="text-[16px] font-medium text-idpxyz-textBright">{zhCN.shell.notFound}</h1>
      <Link to="/" className="text-[14px] text-idpxyz-accent underline">{zhCN.shell.backHome}</Link>
    </div>
  );
}
