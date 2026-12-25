import { useQuery } from "@tanstack/react-query"
import { Link } from "@tanstack/react-router"
import { XIcon } from "lucide-react"
import { useEffect, useRef } from "react"
import { toast } from "sonner"
import { AppIcon } from "@/components/app-icon"
import { StatusParcel } from "@/components/brand"
import { Button } from "@/components/ui/button"
import { UploadButton } from "@/components/uploads"
import { appsQuery, canEdit, client, queryClient, send, sessionQuery, unfinishedQuery, type App, type Build } from "@/lib/api"
import { ago, fullDate, plural } from "@/lib/format"

export function AppsPage() {
  const { data: session } = useQuery(sessionQuery)
  const apps = useQuery(appsQuery)
  const editable = canEdit(session)
  if (apps.isPending) return null
  // If only a refresh failed, keep showing what we have: an open dialog may hold a secret or unsaved text.
  if (!apps.data) return <p role="alert">{apps.error?.message}</p>
  const needsHttps = session && !session.supportsIos && apps.data.some((a) => a.platform === "ios")

  return (
    <>
      {needsHttps && (
        <p className="mb-6 rounded-lg border border-notice bg-card p-3.5 text-sm">
          iPhones can't install your apps yet, because this server's address isn't HTTPS. Set <code className="font-medium">SHIPBETA_PUBLIC_URL</code> to an https:// address.
        </p>
      )}
      {apps.data.length === 0 ? (
        <Empty editable={editable} />
      ) : (
        <>
          <div className="mb-5 flex items-center justify-between gap-4">
            <h1 className="headline text-4xl">Apps</h1>
            {editable && <UploadButton />}
          </div>
          <ul className="divide-y frame">
            {apps.data.map((app) => (
              <AppRow key={app.id} app={app} />
            ))}
          </ul>
        </>
      )}
      <Unfinished editable={editable} />
    </>
  )
}

function Empty({ editable }: { editable: boolean }) {
  return (
    <div className="grid items-center gap-x-10 gap-y-6 border-3 border-dashed border-input/60 px-6 py-10 sm:px-12 sm:py-14 md:grid-cols-[minmax(0,1fr)_20rem]">
      <div className="grid justify-items-start gap-5">
        <h1 className="headline max-w-xl text-5xl text-balance sm:text-6xl">{editable ? "Drop an IPA or APK anywhere on this page" : "No apps yet"}</h1>
        <p className="max-w-prose text-pretty text-muted-foreground">
          {editable
            ? "ShipBeta reads the name, version and icon, then gives you a link. Your testers open it on their phone and install."
            : "Apps appear here once someone on your team uploads a build."}
        </p>
        {editable && <UploadButton className="h-11 px-5 text-base">Choose a file</UploadButton>}
      </div>
      <img src="/box.svg" alt="" className="w-full max-w-80 justify-self-center max-md:order-first max-md:max-w-60" />
    </div>
  )
}

function AppRow({ app }: { app: App }) {
  const latest = app.latestBuild
  return (
    <li className="relative flex items-center gap-4 p-4 hover:bg-accent/50 has-[a:focus-visible]:bg-accent">
      <AppIcon build={latest} name={app.name} />
      <div className="min-w-0 flex-1">
        <h2 className="truncate text-lg font-bold">
          <Link to="/apps/$appId" params={{ appId: app.id }} search={{}} className="outline-none after:absolute after:inset-0">
            {app.name}
          </Link>
        </h2>
        <p className="truncate text-sm text-muted-foreground">
          {app.platform === "ios" ? "iPhone and iPad" : "Android"}
          <span className="hidden sm:inline">, {app.bundleId}</span>
        </p>
      </div>
      <p className="hidden w-28 text-right text-sm text-muted-foreground md:block">{plural(app.installCount, "install")}</p>
      <div className="w-28 shrink-0 text-right">
        {latest ? (
          <>
            <p className="version truncate text-2xl">{latest.version}</p>
            <p className="text-sm text-muted-foreground" title={fullDate(latest.createdAt)}>
              {ago(latest.createdAt)}
            </p>
          </>
        ) : (
          <p className="text-sm text-muted-foreground">No builds</p>
        )}
      </div>
    </li>
  )
}

/** Builds still being read, and ones that couldn't be. This also shows uploads made from scripts. */
function Unfinished({ editable }: { editable: boolean }) {
  const { data = [] } = useQuery(unfinishedQuery)
  const processing = data.filter((b) => b.status === "processing").length
  const before = useRef(0)
  useEffect(() => {
    if (processing < before.current) void queryClient.invalidateQueries({ queryKey: ["apps"] })
    before.current = processing
  }, [processing])
  if (data.length === 0) return null
  const remove = async (b: Build) => {
    try {
      await send(client.DELETE("/api/v1/builds/{id}", { params: { path: { id: b.id } } }))
    } catch (e) {
      toast.error((e as Error).message)
    }
    await queryClient.invalidateQueries({ queryKey: ["unfinished"] })
  }
  return (
    <section className="mt-10">
      <h2 className="version mb-3 text-xl">Not ready</h2>
      <ul className="divide-y frame">
        {data.map((b) => (
          <li key={b.id} className="flex items-start gap-3 p-4 text-sm">
            <StatusParcel status={b.status} className="mt-0.5" />
            <div className="min-w-0 flex-1">
              <p className="truncate font-medium">{b.fileName}</p>
              <p className="text-muted-foreground">{b.status === "failed" ? b.error : "Reading the app's details"}</p>
            </div>
            {editable && b.status === "failed" && (
              <Button variant="ghost" size="icon-sm" aria-label={`Remove ${b.fileName}`} onClick={() => remove(b)}>
                <XIcon />
              </Button>
            )}
          </li>
        ))}
      </ul>
    </section>
  )
}
