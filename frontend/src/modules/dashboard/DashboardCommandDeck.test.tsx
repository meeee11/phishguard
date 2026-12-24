import { screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { Route, Routes, useLocation } from 'react-router-dom';
import { describe, expect, it, vi } from 'vitest';
import type { DashboardSummary } from '@/api/generated';
import { renderWithProviders } from '@/test/renderWithProviders';
import { DashboardCommandDeck } from './DashboardCommandDeck';

const emptyFunnel = {
  target_total: 0, pending: 0, sent: 0, failed: 0, opened: 0, clicked: 0, qr_scanned: 0,
  interacted: 0, downloaded: 0, submitted: 0, delivery_rate: 0, open_rate: 0, click_rate: 0,
  download_rate: 0, submit_rate: 0,
};

const baseSummary = (over: Partial<DashboardSummary> = {}): DashboardSummary => ({
  campaign_total: 4, archived_total: 0, target_total: 120,
  unique_targets_covered: 80, org_people_total: 120, smtp_account_total: 1, smtp_pool_total: 0,
  beacon_host_total: 0, campaign_beacon_hits: 0, pending_jobs: 0, running_jobs: 0,
  workspace_funnel: emptyFunnel,
  site_total: 2, running_site_total: 1,
  status_counts: { draft: 1, scheduled: 0, running: 0, paused: 0, completed: 3, cancelled: 0 },
  recent_campaigns: [], recent_funnels: {}, recent_sites: [],
  live_campaigns: [], top_risk_org_units: [], recent_campaign_trend: [],
  ...over,
});

describe('DashboardCommandDeck', () => {
  it('pins live campaign pulse strip with latest hits and pause trigger when drills are running', async () => {
    const user = userEvent.setup();
    const onPause = vi.fn();
    const summary = baseSummary({
      status_counts: { draft: 0, scheduled: 0, running: 1, paused: 0, completed: 3, cancelled: 0 },
      live_campaigns: [{
        campaign: {
          id: 'cmp-live', code: 'PG-2026-001', name: 'Q4 VPN Drill', org_name: 'HQ', org_unit_id: '', status: 'running',
          smtp_account_id: 's1', smtp_pool_id: '', email_template_id: 't1', site_service_id: 'site1',
          build_recipe_id: '',
          notes: '', track_pixel: 1, redact_passwords: 0, send_batch_size: 20, send_interval_seconds: 60,
          send_per_email_interval_seconds: 0, send_per_email_interval_max_seconds: 0, batch_schedule: '',
          scheduled_at: 0, schedule_version: 1,
          created_at: 1700000000000, updated_at: 1700000000000, archived_at: 0, archive_size: 0, target_count: 50,
        },
        funnel: { ...emptyFunnel, target_total: 50, sent: 40, opened: 22, clicked: 12, submitted: 5, interacted: 8 },
        recent_hits: [{
          id: 'ev-1', campaign_id: 'cmp-live', event_type: 'form_submitted',
          target_email: 'alice@corp.local', target_name: 'Alice', department: 'Finance', created_at: Date.now() - 60_000,
        }],
      }],
    });

    renderWithProviders(
      <DashboardCommandDeck summary={summary} maskIdentity={false} readinessReady actionPending={false} onPause={onPause} onResume={vi.fn()} />,
    );

    expect(screen.getByText('实时演练脉冲')).toBeInTheDocument();
    expect(screen.getByText('Q4 VPN Drill')).toBeInTheDocument();
    expect(screen.getByText('Alice')).toBeInTheDocument();
    expect(screen.getByText('提交凭据')).toBeInTheDocument();

    await user.click(screen.getByRole('button', { name: '暂停演练' }));
    expect(onPause).toHaveBeenCalledWith('cmp-live');
  });

  it('renders prep command deck with top 3 high-risk departments and compromise trend when idle', () => {
    const summary = baseSummary({
      top_risk_org_units: [
        { org_unit_id: 'org-1', path: 'HQ / Finance', company: 'HQ', department: 'Finance', campaigns: 3, sent: 40, clicked: 18, submitted: 10, click_rate: 45, submit_rate: 25 },
        { org_unit_id: 'org-2', path: 'HQ / Sales', company: 'HQ', department: 'Sales', campaigns: 2, sent: 30, clicked: 9, submitted: 3, click_rate: 30, submit_rate: 10 },
      ],
      recent_campaign_trend: [
        { campaign_id: 'c1', name: 'Q2 Drill', status: 'completed', created_at: 1700000000000, sent: 50, clicked: 20, submitted: 10, click_rate: 40, submit_rate: 20 },
        { campaign_id: 'c2', name: 'Q3 Drill', status: 'completed', created_at: 1705000000000, sent: 50, clicked: 12, submitted: 5, click_rate: 24, submit_rate: 10 },
      ],
    });

    renderWithProviders(
      <DashboardCommandDeck summary={summary} maskIdentity={false} readinessReady actionPending={false} onPause={vi.fn()} onResume={vi.fn()} />,
    );

    expect(screen.getByText('演练筹备指挥台')).toBeInTheDocument();
    expect(screen.getByText('近期高危部门 Top 3')).toBeInTheDocument();
    expect(screen.getByText('Finance')).toBeInTheDocument();
    expect(screen.getByText('25.0%')).toBeInTheDocument();
    expect(screen.getByText('历史中招率走势')).toBeInTheDocument();
    expect(screen.getByText('Q3 Drill')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: '导入素材包' })).toBeInTheDocument();
  });

  it('drills live rate tiles and hit rows to matching campaign tab and stage', async () => {
    const user = userEvent.setup();
    function LocationProbe() {
      const loc = useLocation();
      return <div data-testid="loc">{`${loc.pathname}${loc.search}`}</div>;
    }
    const summary = baseSummary({
      status_counts: { draft: 0, scheduled: 0, running: 1, paused: 0, completed: 0, cancelled: 0 },
      live_campaigns: [{
        campaign: {
          id: 'cmp-live', code: 'PG-2026-001', name: 'Q4 VPN Drill', org_name: 'HQ', org_unit_id: '', status: 'running',
          smtp_account_id: 's1', smtp_pool_id: '', email_template_id: 't1', site_service_id: 'site1',
          build_recipe_id: '',
          notes: '', track_pixel: 1, redact_passwords: 0, send_batch_size: 20, send_interval_seconds: 60,
          send_per_email_interval_seconds: 0, send_per_email_interval_max_seconds: 0, batch_schedule: '',
          scheduled_at: 0, schedule_version: 1,
          created_at: 1700000000000, updated_at: 1700000000000, archived_at: 0, archive_size: 0, target_count: 50,
        },
        funnel: { ...emptyFunnel, target_total: 50, sent: 40, opened: 22, clicked: 12, submitted: 5, interacted: 8 },
        recent_hits: [{
          id: 'ev-1', campaign_id: 'cmp-live', event_type: 'form_submitted',
          target_email: 'alice@corp.local', target_name: 'Alice', department: 'Finance', created_at: Date.now() - 60_000,
        }],
      }],
    });

    renderWithProviders(
      <Routes>
        <Route path="/" element={<DashboardCommandDeck summary={summary} maskIdentity={false} readinessReady actionPending={false} onPause={vi.fn()} onResume={vi.fn()} />} />
        <Route path="/campaigns/:id" element={<LocationProbe />} />
      </Routes>,
      { initialEntries: ['/'] },
    );

    await user.click(screen.getByRole('button', { name: /交互率/ }));
    expect(await screen.findByTestId('loc')).toHaveTextContent('/campaigns/cmp-live?tab=records&stage=interacted');
  });
});
