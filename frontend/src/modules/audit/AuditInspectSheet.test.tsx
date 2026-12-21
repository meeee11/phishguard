import { screen } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import type { AuditLog } from '@/api/generated';
import { renderWithProviders } from '@/test/renderWithProviders';
import { formatAuditMetadataSummary } from './auditLabels';
import { AuditInspectSheet } from './AuditInspectSheet';

describe('Audit privacy redaction (P1-12)', () => {
  it('redacts sensitive changes[].before/after in both diff table and JSON metadata when maskSensitive is true', () => {
    const log: AuditLog = {
      id: 'log-1',
      actor_user_id: 'u-1',
      actor_username: 'admin-alice',
      action: 'smtp_account_updated',
      resource_type: 'smtp_account',
      resource_id: 'smtp-1',
      ip: '10.20.30.40',
      user_agent: 'Mozilla/5.0',
      created_at: 1700000000000,
      metadata_json: JSON.stringify({
        name: 'Primary Relay',
        email: 'ops-secret@corp.example',
        changes: [
          { field: 'password', before: 'old-plain-pw', after: 'new-plain-pw' },
          { field: 'host', before: 'a.example', after: 'b.example' },
        ],
      }),
    };

    renderWithProviders(<AuditInspectSheet log={log} maskSensitive onClose={() => {}} />);

    expect(screen.queryByText(/old-plain-pw/)).not.toBeInTheDocument();
    expect(screen.queryByText(/new-plain-pw/)).not.toBeInTheDocument();
    expect(screen.getByText('a.example')).toBeInTheDocument();
    expect(screen.getByText('b.example')).toBeInTheDocument();

    const summary = formatAuditMetadataSummary(log.metadata_json, 'zh-CN', 100, true);
    expect(summary).not.toContain('ops-secret@corp.example');
    expect(summary).toContain('o***@corp.example');
  });
});
