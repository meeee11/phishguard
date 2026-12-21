import brandIcon from '@/assets/phishguard-icon.svg';
import { cn } from '@/lib/cn';

export function BrandMark({ className }: { className?: string }) {
  return (
    <img src={brandIcon} alt="" aria-hidden="true" className={cn('h-7 w-7 shrink-0', className)} />
  );
}
