import type { Build, Invite, Link, Member } from "./api"

export function fileSize(bytes: number): string {
  if (bytes < 1_000_000) return `${Math.max(1, Math.round(bytes / 1000))} KB`
  if (bytes < 1_000_000_000) return `${(bytes / 1_000_000).toFixed(1)} MB`
  return `${(bytes / 1_000_000_000).toFixed(2)} GB`
}

const dateFormat = new Intl.DateTimeFormat(undefined, { day: "numeric", month: "short", year: "numeric" })
const relative = new Intl.RelativeTimeFormat(undefined, { numeric: "auto" })

export const fullDate = (iso: string) => new Date(iso).toLocaleString(undefined, { dateStyle: "medium", timeStyle: "short" })

/** "5 minutes ago" for recent times, then a plain date. */
export function ago(iso: string, now = Date.now()): string {
  const seconds = (new Date(iso).getTime() - now) / 1000
  const abs = Math.abs(seconds)
  if (abs < 45) return "just now"
  if (abs < 3600) return relative.format(Math.round(seconds / 60), "minute")
  if (abs < 86_400) return relative.format(Math.round(seconds / 3600), "hour")
  if (abs < 7 * 86_400) return relative.format(Math.round(seconds / 86_400), "day")
  return dateFormat.format(new Date(iso))
}

export const plural = (n: number, one: string, many = `${one}s`) => `${n.toLocaleString()} ${n === 1 ? one : many}`

export const buildLabel = (b: Build) => (b.version === b.buildNumber ? b.version : `${b.version} (${b.buildNumber})`)

/** Why an iPhone would refuse this build, if we already know it will. */
export function installProblem(b: Build, now = Date.now()): string | undefined {
  if (b.signing === "app_store") return "Signed for the App Store, so it can't be installed from a link. Export it as Ad Hoc or Release Testing."
  if (b.signing === "none") return "Not signed, so iPhones won't install it."
  if (b.profileExpiresAt && new Date(b.profileExpiresAt).getTime() < now) return "Its provisioning profile has expired. Export the app again."
  return undefined
}

export const signingLabel: Record<string, string> = {
  ad_hoc: "Ad Hoc",
  development: "Development",
  enterprise: "Enterprise",
}

export const linkStatus: Record<Link["status"], string> = {
  active: "Active",
  expired: "Expired",
  limit_reached: "Limit reached",
  off: "Turned off",
}

/** The rules of a link in words. */
export function linkRules(l: Link): string[] {
  const rules: string[] = []
  if (l.hasPassword) rules.push("Password")
  if (l.expiresAt) rules.push(`${l.status === "expired" ? "Expired" : "Expires"} ${dateFormat.format(new Date(l.expiresAt))}`)
  rules.push(l.installLimit ? `${l.installCount.toLocaleString()} of ${plural(l.installLimit, "install")}` : plural(l.installCount, "install"))
  return rules
}

export const roleName: Record<Member["role"], string> = { owner: "Owner", admin: "Admin", developer: "Developer", viewer: "Viewer" }

/** Completes "You can ...". */
export const roleCan: Record<Invite["role"], string> = {
  admin: "do everything a developer can, and manage people, API tokens and apps.",
  developer: "upload builds and create links.",
  viewer: "see apps and builds, and download them.",
}
