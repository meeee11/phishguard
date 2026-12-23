import { apiDelById, apiIdBody, apiRequest, apiWithBody } from './client';
import type {
  CloneDrillKitRequest, CreateDrillKitRequest, DrillKit, DrillKitCounts, DrillKitExportDocument,
  DrillKitKind, DrillKitListResponse, DrillKitSource, EmailSnapshot, InstantiateDrillKitRequest,
  InstantiateDrillKitResponse, PagePreset, PagePresetsResponse, ScenarioConfigSnapshot,
  ScenarioPageSnapshot, ScenarioSnapshot, ScenarioTransitionSnapshot, UpdateDrillKitRequest,
} from './generated';

export type {
  CloneDrillKitRequest, CreateDrillKitRequest, DrillKit, DrillKitCounts, DrillKitExportDocument,
  DrillKitKind, DrillKitListResponse, DrillKitSource, EmailSnapshot, InstantiateDrillKitRequest,
  InstantiateDrillKitResponse, PagePreset, PagePresetsResponse, ScenarioConfigSnapshot,
  ScenarioPageSnapshot, ScenarioSnapshot, ScenarioTransitionSnapshot, UpdateDrillKitRequest,
};
export interface ListDrillKitsParams {
  source?: string; kind?: string; category?: string; channel?: string; difficulty?: string;
  has_email?: boolean; has_scenario?: boolean; q?: string; locale?: string;
}

export const listDrillKits = (params: ListDrillKitsParams = {}) => apiRequest<DrillKitListResponse>('kitsList', {
  query: { ...params, has_email: params.has_email ? '1' : undefined, has_scenario: params.has_scenario ? '1' : undefined },
});
export const listPagePresets = (locale?: string) =>
  apiRequest<PagePresetsResponse>('kitsPagePresets', { query: locale ? { locale } : undefined });
export const createDrillKit = apiWithBody<DrillKit, CreateDrillKitRequest>('kitsCreate');
export const updateDrillKit = apiIdBody<DrillKit, UpdateDrillKitRequest>('kitsUpdate');
export const deleteDrillKit = apiDelById('kitsDelete');
export const cloneDrillKit = (id: string, body: CloneDrillKitRequest = {}) =>
  apiRequest<DrillKit>('kitsClone', { params: { id }, body });
export const instantiateDrillKit = (id: string, body: InstantiateDrillKitRequest = {}) =>
  apiRequest<InstantiateDrillKitResponse>('kitsInstantiate', { params: { id }, body });
export const exportDrillKit = (id: string, locale?: string) =>
  apiRequest<DrillKitExportDocument>('kitsExport', { params: { id }, query: locale ? { locale } : undefined });
export const importDrillKit = apiWithBody<DrillKit, Record<string, unknown>>('kitsImport');
