import { cn } from "@/lib/utils"

export function Logo({ className }: { className?: string }) {
  return <img src="/logo.svg" alt="" className={cn("size-7", className)} />
}

const sides = {
  ready: ["#f0c589", "#d99f5b", "#a8713a"],
  processing: ["#f0c589", "#d99f5b", "#a8713a"],
  failed: ["#ffb3a6", "#e0604c", "#a83224"],
}

/** A parcel for a build's state. It's always shown next to words. */
export function StatusParcel({ status, className }: { status: "ready" | "processing" | "failed"; className?: string }) {
  const [top, left, right] = sides[status]
  return (
    <svg viewBox="0 0 24 24" aria-hidden="true" className={cn("size-6 shrink-0", className)}>
      <path fill={status === "processing" ? "#6b4420" : top} d="M12 3l9 4.5-9 4.5-9-4.5z" />
      <path fill={left} d="M3 7.5l9 4.5v10l-9-4.5z" />
      <path fill={right} d="M21 7.5L12 12v10l9-4.5z" />
      {status === "processing" && <path fill={top} d="M3 7.5L0 4.5 9 .2 12 3zM21 7.5l3-3L15 .2 12 3z" />}
      {status === "ready" && (
        <>
          <circle cx="17.5" cy="17.5" r="6" fill="#0b7a4b" stroke="var(--card)" strokeWidth="1.5" />
          <path d="M14.8 17.600l2 2 3.5-4" fill="none" stroke="#fff" strokeWidth="1.7" strokeLinecap="round" strokeLinejoin="round" />
        </>
      )}
      {status === "failed" && (
        <>
          <circle cx="17.5" cy="17.5" r="6" fill="#b3261e" stroke="var(--card)" strokeWidth="1.5" />
          <path d="M15.5 15.5l4 4M19.5 15.5l-4 4" stroke="#fff" strokeWidth="1.7" strokeLinecap="round" />
        </>
      )}
    </svg>
  )
}
