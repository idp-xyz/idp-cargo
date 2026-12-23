import { AlertTriangle, FileSearch, Lock, DatabaseZap, RefreshCw } from 'lucide-react';
import { Button } from './button';
import { useUIMessages } from './messages';

interface BaseStateProps {
  title: string;
  description: string;
  actionLabel?: string;
  onAction?: () => void;
}

function StateShell({ icon, title, description, actionLabel, onAction }: BaseStateProps & { icon: React.ReactNode }) {
  return (
    <div className="flex h-full w-full items-center justify-center bg-idpxyz-editor">
      <div className="max-w-[420px] rounded-md border border-idpxyz-border bg-idpxyz-sidebar px-6 py-5 text-center">
        <div className="mb-3 flex justify-center text-idpxyz-textMuted">{icon}</div>
        <h3 className="text-[14px] font-semibold text-idpxyz-textBright">{title}</h3>
        <p className="mt-1 text-[12px] leading-5 text-idpxyz-textMuted">{description}</p>
        {actionLabel && onAction && (
          <div className="mt-4">
            <Button variant="outline" size="sm" onClick={onAction}>
              {actionLabel}
            </Button>
          </div>
        )}
      </div>
    </div>
  );
}

export function LoadingState({ title, description }: Partial<BaseStateProps>) {
  const m = useUIMessages();
  return (
    <StateShell
      icon={<RefreshCw size={18} className="animate-spin" />}
      title={title ?? m.pageStates.loadingTitle}
      description={description ?? m.pageStates.loadingDescription}
    />
  );
}

export function FilteredEmptyState({ onReset }: { onReset?: () => void }) {
  const m = useUIMessages();
  return (
    <StateShell
      icon={<FileSearch size={18} />}
      title={m.pageStates.filteredTitle}
      description={m.pageStates.filteredDescription}
      actionLabel={onReset ? m.pageStates.clearFilters : undefined}
      onAction={onReset}
    />
  );
}

export function TrulyEmptyState({ title, description, onCreate }: { title?: string; description?: string; onCreate?: () => void }) {
  const m = useUIMessages();
  return (
    <StateShell
      icon={<DatabaseZap size={18} />}
      title={title ?? m.pageStates.emptyTitle}
      description={description ?? m.pageStates.emptyDescription}
      actionLabel={onCreate ? m.pageStates.createFirst : undefined}
      onAction={onCreate}
    />
  );
}

export function NoPermissionState() {
  const m = useUIMessages();
  return (
    <StateShell
      icon={<Lock size={18} />}
      title={m.pageStates.forbiddenTitle}
      description={m.pageStates.forbiddenDescription}
    />
  );
}

export function UnavailableState({ onRetry }: { onRetry?: () => void }) {
  const m = useUIMessages();
  return (
    <StateShell
      icon={<AlertTriangle size={18} className="text-yellow-400" />}
      title={m.pageStates.unavailableTitle}
      description={m.pageStates.unavailableDescription}
      actionLabel={onRetry ? m.retry : undefined}
      onAction={onRetry}
    />
  );
}

export function SectionErrorState({ message, onRetry }: { message: string; onRetry?: () => void }) {
  const m = useUIMessages();
  return (
    <div className="rounded border border-red-500/30 bg-red-500/5 px-3 py-2 text-[12px] text-idpxyz-text">
      <div className="flex items-center gap-2 text-red-400">
        <AlertTriangle size={13} />
        <span className="font-medium">{m.pageStates.sectionFailed}</span>
      </div>
      <p className="mt-1 text-idpxyz-textMuted">{message}</p>
      {onRetry && (
        <Button className="mt-2" variant="outline" size="sm" onClick={onRetry}>
          {m.retry}
        </Button>
      )}
    </div>
  );
}
