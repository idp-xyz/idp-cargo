'use client';

import * as React from 'react';
import { useUIMessages } from './messages';
import { cn } from '@idpxyz/ui-utils';
import { ChevronRight } from 'lucide-react';

interface BreadcrumbItem {
  label: string;
  href?: string;
  onClick?: () => void;
}

interface BreadcrumbProps {
  items: BreadcrumbItem[];
  className?: string;
  separator?: React.ReactNode;
}

function Breadcrumb({ items, className, separator }: BreadcrumbProps) {
  const m = useUIMessages();
  return (
    <nav aria-label={m.breadcrumb} className={cn('flex items-center gap-1 text-[12px]', className)}>
      {items.map((item, i) => (
        <React.Fragment key={i}>
          {i > 0 && (separator || <ChevronRight size={12} className="text-idpxyz-textMuted shrink-0" />)}
          {i === items.length - 1 ? (
            <span className="text-idpxyz-textBright font-medium" aria-current="page">{item.label}</span>
          ) : item.onClick ? (
            <button onClick={item.onClick} className="text-idpxyz-textMuted hover:text-idpxyz-text transition-colors">
              {item.label}
            </button>
          ) : item.href ? (
            <a href={item.href} className="text-idpxyz-textMuted hover:text-idpxyz-text transition-colors">
              {item.label}
            </a>
          ) : (
            <span className="text-idpxyz-textMuted">{item.label}</span>
          )}
        </React.Fragment>
      ))}
    </nav>
  );
}

export { Breadcrumb, type BreadcrumbItem };
