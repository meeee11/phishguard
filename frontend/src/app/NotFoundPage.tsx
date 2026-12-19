import { useNavigate } from 'react-router-dom';
import { ArrowLeft, Compass } from 'lucide-react';
import { Button, Card, EmptyState, PageContainer } from '@/design-system';
import { useT } from '@/i18n';

export function NotFoundPage() {
  const { t } = useT();
  const navigate = useNavigate();
  return (
    <PageContainer variant="narrow" className="flex min-h-[65vh] items-center justify-center">
      <Card className="w-full max-w-lg">
        <EmptyState
          headingAs="h1"
          icon={<Compass className="h-5 w-5" />}
          title={t('notFound.title')}
          description={t('notFound.desc')}
          action={
            <>
              <Button variant="secondary" size="sm" onClick={() => void navigate(-1)}>
                <ArrowLeft className="h-3.5 w-3.5" />{t('notFound.goBack')}
              </Button>
              <Button variant="primary" size="sm" onClick={() => void navigate('/dashboard')}>{t('notFound.goHome')}</Button>
            </>
          }
        />
      </Card>
    </PageContainer>
  );
}
