import { cn } from "@/lib/utils"

/** The "Bravo" signal flag: B for beta. */
export function Logo({ className }: { className?: string }) {
  return (
    <svg viewBox="0 0 24 24" aria-hidden="true" className={cn("size-6 text-flag-red", className)}>
      <path fill="currentColor" d="M2 4h20l-6.5 8L22 20H2z" />
    </svg>
  )
}

/**
 * Signal flags for a build's state. Each is always shown next to words:
 * Blue Peter ("about to sail"), Quebec ("awaiting clearance"), Foxtrot ("disabled").
 */
export function StatusFlag({ status, className }: { status: "ready" | "processing" | "failed"; className?: string }) {
  return (
    <svg viewBox="0 0 16 16" aria-hidden="true" className={cn("size-4 shrink-0 rounded-[2px]", className)}>
      {status === "ready" && (
        <>
          <path className="fill-flag-blue" d="M0 0h16v16H0z" />
          <path fill="#fff" d="M5 5h6v6H5z" />
        </>
      )}
      {status === "processing" && <path className="fill-flag-yellow" d="M0 0h16v16H0z" />}
      {status === "failed" && (
        <>
          <path fill="#fff" d="M0 0h16v16H0z" />
          <path className="fill-flag-red" d="M8 0l8 8-8 8-8-8z" />
        </>
      )}
    </svg>
  )
}
