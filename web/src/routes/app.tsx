import { useInfiniteQuery, useMutation, useQuery } from "@tanstack/react-query"
import { getRouteApi, Link as RouterLink, useNavigate } from "@tanstack/react-router"
import { EllipsisIcon, QrCodeIcon } from "lucide-react"
import { useId, useState, type FormEvent } from "react"
import { AppIcon } from "@/components/app-icon"
import { Confirm } from "@/components/confirm"
import { CopyButton } from "@/components/copy-button"
import { StatusParcel } from "@/components/brand"
import { FormError } from "@/components/form"
import { LinkShare, ShareDialog } from "@/components/share-dialog"
import { Button } from "@/components/ui/button"
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog"
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuSeparator, DropdownMenuTrigger } from "@/components/ui/dropdown-menu"
import { Label } from "@/components/ui/label"
import { Textarea } from "@/components/ui/textarea"
import { UploadButton } from "@/components/uploads"
import { appQuery, canEdit, client, groupsQuery, isAdmin, linksQuery, queryClient, send, sessionQuery, type App, type Build, type Link } from "@/lib/api"
import { ago, buildLabel, fileSize, fullDate, linkRules, linkStatus, plural, signingLabel } from "@/lib/format"

const route = getRouteApi("/apps/$appId")

type Open = { kind: "share" | "notes" | "delete"; build: Build } | { kind: "delete-app" }

export function AppPage() {
  const { appId } = route.useParams()
  const { share } = route.useSearch()
  const navigate = useNavigate()
  const { data: session } = useQuery(sessionQuery)
  const app = useQuery(appQuery(appId))
  const builds = useInfiniteQuery({
    queryKey: ["apps", appId, "builds"],
    queryFn: ({ pageParam }) => send(client.GET("/api/v1/apps/{id}/builds", { params: { path: { id: appId }, query: { before: pageParam } } })),
    initialPageParam: undefined as string | undefined,
    getNextPageParam: (page) => page.nextBefore,
  })
  const [open, setOpen] = useState<Open>()
  if (app.isPending || builds.isPending) return null
  // If only a refresh failed, keep showing what we have: an open dialog may hold a secret or unsaved text.
  if (!app.data || !builds.data)
    return (
      <div className="grid justify-items-start gap-4">
        <h1 className="headline text-4xl">This app didn't load</h1>
        <p role="alert" className="text-muted-foreground">
          {(app.error ?? builds.error)?.message}
        </p>
        <Button asChild variant="outline">
          <RouterLink to="/">Back to apps</RouterLink>
        </Button>
      </div>
    )

  const all = builds.data.pages.flatMap((p) => p.builds ?? [])
  const latest = app.data.latestBuild
  const editable = canEdit(session)
  // The upload dock links here with ?share=<build>, to go straight to sharing.
  const sharing = open?.kind === "share" ? open.build : editable ? all.find((b) => b.id === share) : undefined
  const close = () => {
    setOpen(undefined)
    if (share) void navigate({ to: "/apps/$appId", params: { appId }, search: {}, replace: true })
  }

  return (
    <>
      <header className="mb-9 flex flex-wrap items-center gap-x-5 gap-y-4">
        <AppIcon build={latest} name={app.data.name} className="size-18" />
        <div className="min-w-0 flex-1 basis-56">
          <h1 className="headline text-5xl text-balance">{app.data.name}</h1>
          <p className="text-muted-foreground [overflow-wrap:anywhere]">
            {app.data.platform === "ios" ? "iPhone and iPad" : "Android"}, {app.data.bundleId}
          </p>
        </div>
        <div className="flex gap-2">
          {editable && latest && <Button onClick={() => setOpen({ kind: "share", build: latest })}>Share latest</Button>}
          {editable && <UploadButton variant="outline">Upload</UploadButton>}
          {isAdmin(session) && (
            <DropdownMenu>
              <DropdownMenuTrigger asChild>
                <Button variant="outline" size="icon" aria-label="More app actions">
                  <EllipsisIcon />
                </Button>
              </DropdownMenuTrigger>
              <DropdownMenuContent align="end" className="min-w-40">
                <DropdownMenuItem variant="destructive" onSelect={() => setOpen({ kind: "delete-app" })}>
                  Delete app
                </DropdownMenuItem>
              </DropdownMenuContent>
            </DropdownMenu>
          )}
        </div>
      </header>

      <div className="grid items-start gap-x-10 gap-y-10 lg:grid-cols-[minmax(0,1fr)_20rem]">
        <section>
          <h2 className="version mb-3 text-xl">Builds</h2>
          {all.length === 0 ? (
            <p className="text-muted-foreground">No builds left. Upload one to share this app again.</p>
          ) : (
            <ul className="divide-y frame">
              {all.map((b) => (
                <BuildRow key={b.id} build={b} editable={editable} onOpen={(kind) => setOpen({ kind, build: b })} />
              ))}
            </ul>
          )}
          {builds.hasNextPage && (
            <Button variant="outline" className="mt-4" disabled={builds.isFetchingNextPage} onClick={() => builds.fetchNextPage()}>
              Show older builds
            </Button>
          )}
        </section>
        <Links app={app.data} builds={all} editable={editable} />
      </div>

      {sharing && <ShareDialog appId={appId} build={sharing} isLatest={sharing.id === latest?.id} onClose={close} />}
      {open?.kind === "notes" && <NotesDialog build={open.build} onClose={close} />}
      {open?.kind === "delete" && (
        <Confirm
          title={`Delete version ${buildLabel(open.build)}?`}
          action="Delete build"
          onClose={close}
          onConfirm={async () => {
            await send(client.DELETE("/api/v1/builds/{id}", { params: { path: { id: open.build.id } } }))
            await queryClient.invalidateQueries({ queryKey: ["apps"] })
          }}
        >
          Links made only for this build stop working. This can't be undone.
        </Confirm>
      )}
      {open?.kind === "delete-app" && (
        <Confirm
          title={`Delete ${app.data.name}?`}
          action="Delete app"
          onClose={close}
          onConfirm={async () => {
            await send(client.DELETE("/api/v1/apps/{id}", { params: { path: { id: appId } } }))
            await navigate({ to: "/" })
            queryClient.removeQueries({ queryKey: ["apps", appId] })
            void queryClient.invalidateQueries({ queryKey: ["apps"] })
          }}
        >
          This deletes {plural(app.data.buildCount, "build")} and turns off every link to this app. Testers keep the copy on their phones. This can't be undone.
        </Confirm>
      )}
    </>
  )
}

function BuildRow({ build, editable, onOpen }: { build: Build; editable: boolean; onOpen: (kind: "share" | "notes" | "delete") => void }) {
  const problem = build.installProblem
  const facts = [fileSize(build.sizeBytes), signingLabel[build.signing ?? ""], plural(build.installCount, "install")].filter(Boolean)
  const missing = build.devices ? build.devices.registered - build.devices.included : 0
  return (
    <li className="p-4">
      <div className="flex items-start gap-4">
        <div className="min-w-0 flex-1">
          <h3 className="flex flex-wrap items-baseline gap-x-2">
            <span className="version text-2xl [overflow-wrap:anywhere]">{build.version}</span>
            {build.buildNumber !== build.version && <span className="text-muted-foreground tabular-nums">build {build.buildNumber}</span>}
          </h3>
          <p className="text-sm text-muted-foreground">
            <span title={fullDate(build.createdAt)}>{ago(build.createdAt)}</span>, {facts.join(", ")}
          </p>
        </div>
        <div className="flex shrink-0 gap-1.5">
          {editable && (
            <Button variant="outline" onClick={() => onOpen("share")} aria-label={`Share version ${buildLabel(build)}`}>
              Share
            </Button>
          )}
          <DropdownMenu>
            <DropdownMenuTrigger asChild>
              <Button variant="ghost" size="icon" aria-label={`More actions for version ${buildLabel(build)}`}>
                <EllipsisIcon />
              </Button>
            </DropdownMenuTrigger>
            <DropdownMenuContent align="end" className="min-w-44">
              <DropdownMenuItem asChild>
                <a href={`/api/v1/builds/${build.id}/download`}>Download file</a>
              </DropdownMenuItem>
              {editable && (
                <>
                  <DropdownMenuItem onSelect={() => onOpen("notes")}>Edit notes</DropdownMenuItem>
                  <DropdownMenuSeparator />
                  <DropdownMenuItem variant="destructive" onSelect={() => onOpen("delete")}>
                    Delete build
                  </DropdownMenuItem>
                </>
              )}
            </DropdownMenuContent>
          </DropdownMenu>
        </div>
      </div>
      {problem && (
        <p className="mt-3 flex items-start gap-2 text-sm">
          <StatusParcel status="failed" className="mt-0.5" />
          {problem}
        </p>
      )}
      {!problem && missing > 0 && (
        <p className="mt-3 text-sm">
          {plural(missing, "registered device")} can't install this build.{" "}
          <RouterLink to="/devices" className="font-medium underline decoration-primary decoration-2 underline-offset-4">
            See devices
          </RouterLink>
        </p>
      )}
      {build.notes && <p className="mt-3 max-w-prose text-sm whitespace-pre-wrap [overflow-wrap:anywhere]">{build.notes}</p>}
    </li>
  )
}

function NotesDialog({ build, onClose }: { build: Build; onClose: () => void }) {
  const [notes, setNotes] = useState(build.notes ?? "")
  const id = useId()
  const save = useMutation({
    mutationFn: () => send(client.PATCH("/api/v1/builds/{id}", { params: { path: { id: build.id } }, body: { notes } })),
    onSuccess: async () => {
      await queryClient.invalidateQueries({ queryKey: ["apps", build.appId] })
      onClose()
    },
  })
  const submit = (e: FormEvent) => {
    e.preventDefault()
    save.mutate()
  }
  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogContent className="p-6 sm:max-w-md">
        <form onSubmit={submit} className="grid gap-4">
          <DialogHeader>
            <DialogTitle className="text-xl font-semibold">Notes for {buildLabel(build)}</DialogTitle>
            <DialogDescription>Testers see these on the install page.</DialogDescription>
          </DialogHeader>
          <div className="grid gap-1.5">
            <Label htmlFor={id}>What changed</Label>
            <Textarea id={id} rows={6} maxLength={10_000} value={notes} onChange={(e) => setNotes(e.target.value)} />
          </div>
          <FormError error={save.error} />
          <DialogFooter className="-mx-6 -mb-6 px-6">
            <Button type="button" variant="outline" onClick={onClose}>
              Cancel
            </Button>
            <Button type="submit" disabled={save.isPending}>
              Save notes
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  )
}

function Links({ app, builds, editable }: { app: App; builds: Build[]; editable: boolean }) {
  const { data: links = [], error } = useQuery(linksQuery(app.id))
  const { data: groups = [] } = useQuery({ ...groupsQuery, enabled: editable })
  const [open, setOpen] = useState<{ kind: "qr" | "edit" | "off"; link: Link }>()
  const [showInactive, setShowInactive] = useState(false)
  const active = links.filter((l) => l.status === "active")
  const inactive = links.filter((l) => l.status !== "active")
  const close = () => setOpen(undefined)

  const target = (l: Link) => {
    if (!l.buildId) return "Newest version"
    const b = builds.find((x) => x.id === l.buildId)
    return b ? `Version ${buildLabel(b)}` : "One older version"
  }
  const row = (l: Link) => (
    <li key={l.id} className="flex items-start gap-1.5 py-3">
      <div className="min-w-0 flex-1 text-sm">
        <p className="truncate font-medium">{l.name || target(l)}</p>
        {l.name && <p className="text-muted-foreground">{target(l)}</p>}
        {l.groupId && <p className="text-muted-foreground">Only for {groups.find((g) => g.id === l.groupId)?.name ?? "a tester group"}</p>}
        <p className="text-muted-foreground">{[...(l.status === "active" ? [] : [linkStatus[l.status]]), ...linkRules(l)].join(", ")}</p>
      </div>
      {l.status === "active" && (
        <>
          <CopyButton text={l.url} iconOnly variant="ghost" size="icon" label={`Copy link: ${l.name || target(l)}`} />
          <Button variant="ghost" size="icon" aria-label={`Show QR code: ${l.name || target(l)}`} onClick={() => setOpen({ kind: "qr", link: l })}>
            <QrCodeIcon />
          </Button>
        </>
      )}
      {editable && l.status !== "off" && (
        <DropdownMenu>
          <DropdownMenuTrigger asChild>
            <Button variant="ghost" size="icon" aria-label={`More actions for link: ${l.name || target(l)}`}>
              <EllipsisIcon />
            </Button>
          </DropdownMenuTrigger>
          <DropdownMenuContent align="end" className="min-w-36">
            <DropdownMenuItem onSelect={() => setOpen({ kind: "edit", link: l })}>Edit</DropdownMenuItem>
            <DropdownMenuItem variant="destructive" onSelect={() => setOpen({ kind: "off", link: l })}>
              Turn off
            </DropdownMenuItem>
          </DropdownMenuContent>
        </DropdownMenu>
      )}
    </li>
  )

  return (
    <section>
      <h2 className="version mb-1 text-xl">Links</h2>
      {error && <p role="alert">{error.message}</p>}
      {!error && active.length === 0 && <p className="mt-2 text-sm text-muted-foreground">{editable ? "No active links. Share a build to create one." : "No active links."}</p>}
      <ul className="divide-y">{active.map(row)}</ul>
      {inactive.length > 0 && (
        <>
          <Button variant="link" className="mt-2 px-0" aria-expanded={showInactive} onClick={() => setShowInactive(!showInactive)}>
            {showInactive ? "Hide" : "Show"} {plural(inactive.length, "inactive link")}
          </Button>
          {showInactive && <ul className="divide-y">{inactive.map(row)}</ul>}
        </>
      )}
      {open?.kind === "edit" && <ShareDialog appId={app.id} link={open.link} onClose={close} />}
      {open?.kind === "qr" && (
        <Dialog open onOpenChange={(o) => !o && close()}>
          <DialogContent className="gap-5 p-6 sm:max-w-md">
            <DialogHeader>
              <DialogTitle className="text-xl font-semibold">{open.link.name || target(open.link)}</DialogTitle>
              <DialogDescription>Scan the code with a phone's camera to open the install page.</DialogDescription>
            </DialogHeader>
            <LinkShare link={open.link} />
          </DialogContent>
        </Dialog>
      )}
      {open?.kind === "off" && (
        <Confirm
          title="Turn off this link?"
          action="Turn off link"
          onClose={close}
          onConfirm={async () => {
            await send(client.DELETE("/api/v1/links/{id}", { params: { path: { id: open.link.id } } }))
            await queryClient.invalidateQueries({ queryKey: ["apps", app.id, "links"] })
          }}
        >
          People who have it can no longer install the app. You can't turn it back on, but you can create a new link.
        </Confirm>
      )}
    </section>
  )
}
