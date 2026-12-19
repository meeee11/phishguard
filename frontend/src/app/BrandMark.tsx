import { cn } from '@/lib/cn';

export function BrandMark({ className }: { className?: string }) {
  return (
    <span className={cn('inline-flex h-7 w-7 shrink-0 items-center justify-center overflow-hidden rounded-md shadow-xs ring-1 ring-border-strong/70', className)} aria-hidden="true">
      <svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 64 64" className="h-full w-full" aria-hidden="true">
        <rect width="64" height="64" fill="var(--mark-bg)" />
        <path fill="var(--mark-tail)" d="M6 18 19.5 32 6 46 12 32Z" />
        <path fill="var(--mark-fin)" d="M18 32 34 16h7L25 32l16 16h-7Z" />
        <path fill="var(--mark-head)" fillRule="evenodd" d="M31.5 32 44.75 18.75 58 32 44.75 45.25Zm14-3.5a3.5 3.5 0 1 0 0 7 3.5 3.5 0 1 0 0-7Z" />
      </svg>
    </span>
  );
}
