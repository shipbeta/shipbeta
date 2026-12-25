import type { Build } from "@/lib/api"
import { cn } from "@/lib/utils"

export function AppIcon({ build, name, className }: { build?: Build; name: string; className?: string }) {
  const shape = cn("size-12 shrink-0 rounded-[22%]", className)
  if (build?.hasIcon) return <img src={`/api/v1/builds/${build.id}/icon.png`} alt="" className={shape} />
  return (
    <span aria-hidden="true" className={cn(shape, "grid place-items-center bg-secondary text-lg font-semibold text-muted-foreground")}>
      {name.charAt(0).toUpperCase()}
    </span>
  )
}
