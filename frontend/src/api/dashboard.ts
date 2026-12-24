import { apiCall, apiRequest } from './client';
import type { DashboardSummary, DashboardTimeSeries } from './generated';

export interface ReadinessStep { key: 'org' | 'people' | 'smtp' | 'template' | 'scenario' | 'site'; done: boolean; note?: string }
export interface DashboardReadiness { campaigns: number; steps: ReadinessStep[]; ready: boolean }
export type SearchResultType =
  | 'campaign' | 'site' | 'scenario' | 'listener' | 'template' | 'agent_profile'
  | 'smtp' | 'attachment' | 'pool' | 'person' | 'roster' | 'org_unit'
  | 'beacon_host' | 'delivery_profile' | 'build_recipe' | 'audit_log';
export interface SearchResult { type: SearchResultType; id: string; title: string; subtitle: string; status: string }

export const getDashboardSummary = apiCall<DashboardSummary>('dashboardSummary');
export const getDashboardReadiness = apiCall<DashboardReadiness>('dashboardReadiness');
export const getDashboardTimeseries = (days = 30): Promise<DashboardTimeSeries> =>
  apiRequest<DashboardTimeSeries>('dashboardTimeseries', { query: { days } });
export const searchGlobal = (q: string, limit = 10, signal?: AbortSignal): Promise<{ results: SearchResult[] }> =>
  apiRequest<{ results: SearchResult[] }>('globalSearch', { query: { q, limit }, signal });
