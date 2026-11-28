// Styled native <select> matching the HeroUI Input look. Used where the
// HeroUI Select's initial-value display is not needed or impractical.
import type { SelectHTMLAttributes } from "react";

export default function SelectNative({
  className,
  children,
  ...props
}: SelectHTMLAttributes<HTMLSelectElement>) {
  return (
    <select
      {...props}
      className={`h-10 w-full rounded-lg border border-border bg-surface px-3 text-sm text-foreground outline-none transition focus:border-[var(--accent)] ${className ?? ""}`}
    >
      {children}
    </select>
  );
}
