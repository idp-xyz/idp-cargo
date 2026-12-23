import { describe, it, expect } from 'vitest';
import { render, screen } from '@testing-library/react';
import { Alert } from '../alert';
import { Pagination } from '../pagination';
import { ConfirmDialog } from '../confirm-dialog';
import { NoPermissionState } from '../page-states';
import { UIMessagesProvider, enUS, zhCN } from '../messages';

describe('UI messages', () => {
  it('speaks English without a provider, as before', () => {
    render(<Pagination page={2} pageSize={10} total={50} onPageChange={() => {}} />);
    expect(screen.getByLabelText('Next page')).toBeDefined();
    expect(screen.getByLabelText('Previous page')).toBeDefined();
    render(<NoPermissionState />);
    expect(screen.getByText('Permission required')).toBeDefined();
  });

  it('speaks Chinese inside a zh-CN provider', () => {
    render(
      <UIMessagesProvider messages={zhCN}>
        <Pagination page={2} pageSize={10} total={50} onPageChange={() => {}} />
        <Alert variant="info" onDismiss={() => {}}>
          提示
        </Alert>
        <NoPermissionState />
      </UIMessagesProvider>,
    );
    expect(screen.getByLabelText('下一页')).toBeDefined();
    expect(screen.getByLabelText('上一页')).toBeDefined();
    expect(screen.getByLabelText('关闭提示')).toBeDefined();
    expect(screen.getByText('没有权限')).toBeDefined();
  });

  it('lets a component prop win over the provider', () => {
    render(
      <UIMessagesProvider messages={zhCN}>
        <ConfirmDialog
          open
          title="删除？"
          message="删除后不能恢复。"
          confirmLabel="删除"
          onConfirm={() => {}}
          onCancel={() => {}}
        />
      </UIMessagesProvider>,
    );
    expect(screen.getByRole('button', { name: '删除' })).toBeDefined();
    expect(screen.getByRole('button', { name: '取消' })).toBeDefined();
  });

  it('has every English message in Chinese', () => {
    const keys = (o: object, prefix = ''): string[] =>
      Object.entries(o).flatMap(([k, v]) =>
        v && typeof v === 'object' ? keys(v, `${prefix}${k}.`) : [`${prefix}${k}`],
      );
    expect(keys(zhCN).sort()).toEqual(keys(enUS).sort());
  });
});
