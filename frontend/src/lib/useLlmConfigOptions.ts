import { useMemo } from 'react';
import { useQuery } from '@tanstack/react-query';
import { queryKeys } from '@/api/queryKeys';
import { listLlmConfigs } from '@/api/system';
import { fetchAllPages } from '@/lib/fetchAllPages';

export function useLlmConfigOptions(enabled = true) {
  const query = useQuery({
    queryKey: queryKeys.llmConfigs.picker,
    queryFn: () => fetchAllPages((page, pageSize) => listLlmConfigs(page, pageSize)),
    staleTime: 60_000,
    enabled,
  });

  const options = useMemo(
    () => (query.data ?? []).map(cfg => ({ value: cfg.id, label: `${cfg.name} (${cfg.model})` })),
    [query.data],
  );

  return { options, configs: query.data ?? [], query };
}
