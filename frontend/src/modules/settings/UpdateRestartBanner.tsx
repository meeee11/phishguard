import { useEffect, useState } from 'react';
import { RefreshCw } from 'lucide-react';
import {
  getSystemUpdateStatus,
  type SystemUpdateApplyResult,
} from '@/api/system';
import { Alert, Button } from '@/design-system';
import { useT } from '@/i18n';

const RESTART_POLL_INTERVAL_MS = 1500;
const RESTART_TIMEOUT_SEC = 60;

export function UpdateRestartBanner({
  result,
  prevStartedAt,
}: {
  result: SystemUpdateApplyResult;
  prevStartedAt: string;
}) {
  const { t } = useT();
  const [elapsedSec, setElapsedSec] = useState(0);
  const [phase, setPhase] = useState<'waiting' | 'online' | 'timeout'>('waiting');
  const toVersion = result.to_version;

  useEffect(() => {
    if (phase !== 'waiting') return;
    let cancelled = false;
    const startedMs = Date.now();
    const tickTimer = window.setInterval(() => {
      if (cancelled) return;
      const elapsed = Math.floor((Date.now() - startedMs) / 1000);
      setElapsedSec(elapsed);
      if (elapsed >= RESTART_TIMEOUT_SEC) setPhase('timeout');
    }, 1000);

    const pollTimer = window.setInterval(() => {
      void getSystemUpdateStatus()
        .then(next => {
          if (cancelled) return;
          const restarted = prevStartedAt
            ? next.started_at !== prevStartedAt
            : next.current.version === toVersion;
          if (restarted) setPhase('online');
        })
        .catch(() => { /* Server is still restarting; keep polling. */ });
    }, RESTART_POLL_INTERVAL_MS);

    return () => {
      cancelled = true;
      window.clearInterval(tickTimer);
      window.clearInterval(pollTimer);
    };
  }, [phase, prevStartedAt, toVersion]);

  useEffect(() => {
    if (phase !== 'online') return;
    const reloadTimer = window.setTimeout(() => { window.location.reload(); }, 1500);
    return () => window.clearTimeout(reloadTimer);
  }, [phase]);

  return (
    <Alert
      tone={phase === 'online' ? 'success' : phase === 'timeout' ? 'warning' : 'info'}
      title={
        phase === 'online'
          ? t('settings.update.restartedOk', { version: toVersion })
          : phase === 'timeout'
            ? t('settings.update.restartTimeout')
            : t('settings.update.restartingTitle')
      }
      action={(
        <Button size="xs" variant="secondary" onClick={() => window.location.reload()}>
          <RefreshCw className="size-3.5" />{t('settings.update.manualReload')}
        </Button>
      )}
    >
      {phase === 'waiting' && (
        result.backup_file
          ? t('settings.update.restartingDesc', { backup: result.backup_file, version: toVersion, seconds: elapsedSec })
          : t('settings.update.restartingNoBackup', { version: toVersion, seconds: elapsedSec })
      )}
    </Alert>
  );
}
