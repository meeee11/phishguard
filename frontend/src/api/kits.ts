import { apiDelById, apiIdBody, apiRequest, apiWithBody } from './client';
import type { CanvasNodePos, EmailTemplate, Scenario } from './generated';

export type DrillKitKind = 'bundle' | 'email' | 'scenario';
export type DrillKitSource = 'builtin' | 'custom';

export interface EmailSnapshot {
  name?: string; type?: string; subject: string; html_body: string; text_body: string; notes?: string; link_labels?: string;
}
export interface ScenarioTransitionSnapshot {
  trigger_type: string; trigger_config: string; conditions_json: string; priority: number; action_type: string; action_config: string;
}
export interface ScenarioPageSnapshot {
  path: string; title: string; page_type: string; html_content: string; config_json: string;
  track_behaviors?: string; require_token: number; sort_order: number; transitions: ScenarioTransitionSnapshot[];
}
export interface ScenarioConfigSnapshot {
  reentry_policy?: string; decision_hosts?: string[]; canvas_layout?: Record<string, CanvasNodePos>;
}
export interface ScenarioSnapshot {
  format_version?: string; name?: string; description?: string; layout_html?: string; theme_css?: string;
  entry_page_path?: string; access_policy?: string; completion_path?: string;
  config?: ScenarioConfigSnapshot; pages: ScenarioPageSnapshot[];
}
export interface DrillKit {
  id: string; source: DrillKitSource; kind: DrillKitKind; name: string; description: string;
  category: string; channel: string; difficulty: string; accent_color: string;
  tags: string[]; highlights: string[]; has_email: boolean; has_scenario: boolean; page_count: number;
  email?: EmailSnapshot; scenario?: ScenarioSnapshot; created_by?: string; created_at: number; updated_at: number;
}
export interface DrillKitCounts { total: number; builtin: number; custom: number; bundle: number; email: number; scenario: number }
export interface DrillKitListResponse { items: DrillKit[]; total: number; counts: DrillKitCounts }
export interface PagePreset {
  id: string; name: string; description: string; category: string; page_type: string; default_path: string; config_json: string; html_content: string;
}
export interface CreateDrillKitRequest {
  name: string; description?: string; category?: string; channel?: string; difficulty?: string; accent_color?: string;
  tags?: string[]; highlights?: string[]; email?: EmailSnapshot; scenario?: ScenarioSnapshot;
  from_email_template_id?: string; from_scenario_id?: string; from_campaign_id?: string;
}
export interface UpdateDrillKitRequest extends Omit<Partial<CreateDrillKitRequest>, 'from_campaign_id'> {
  clear_email?: boolean; clear_scenario?: boolean;
}
export interface InstantiateDrillKitRequest {
  create_email?: boolean; create_scenario?: boolean; name_prefix?: string; email_name?: string;
  scenario_name?: string; accent_color?: string; locale?: string;
}
export interface InstantiateDrillKitResponse { email_template?: EmailTemplate; scenario?: Scenario }
export interface ListDrillKitsParams {
  source?: string; kind?: string; category?: string; channel?: string; difficulty?: string;
  has_email?: boolean; has_scenario?: boolean; q?: string; locale?: string;
}

export const listDrillKits = (params: ListDrillKitsParams = {}) => apiRequest<DrillKitListResponse>('kitsList', {
  query: { ...params, has_email: params.has_email ? '1' : undefined, has_scenario: params.has_scenario ? '1' : undefined },
});
export const listPagePresets = (locale?: string) =>
  apiRequest<{ presets: PagePreset[] }>('kitsPagePresets', { query: locale ? { locale } : undefined });
export const createDrillKit = apiWithBody<DrillKit, CreateDrillKitRequest>('kitsCreate');
export const updateDrillKit = apiIdBody<DrillKit, UpdateDrillKitRequest>('kitsUpdate');
export const deleteDrillKit = apiDelById('kitsDelete');
export const cloneDrillKit = (id: string, body: { name?: string; locale?: string } = {}) =>
  apiRequest<DrillKit>('kitsClone', { params: { id }, body });
export const instantiateDrillKit = (id: string, body: InstantiateDrillKitRequest = {}) =>
  apiRequest<InstantiateDrillKitResponse>('kitsInstantiate', { params: { id }, body });
export const exportDrillKit = (id: string, locale?: string) =>
  apiRequest<Record<string, unknown>>('kitsExport', { params: { id }, query: locale ? { locale } : undefined });
export const importDrillKit = apiWithBody<DrillKit, Record<string, unknown>>('kitsImport');
