import { useQuery } from "@tanstack/react-query"
import { Link } from "@tanstack/react-router"
import { UploadIcon, XIcon } from "lucide-react"
import { createContext, use, useCallback, useEffect, useMemo, useRef, useState, type ComponentProps, type ReactNode } from "react"
import { StatusParcel } from "@/components/brand"
import { Button } from "@/components/ui/button"
import { canEdit, queryClient, sessionQuery, type Build } from "@/lib/api"
import { buildLabel, fileSize } from "@/lib/format"
import { isCancelled, uploadFile, waitForBuild } from "@/lib/upload"

type Upload = {
  key: number
  file: File
  phase: "uploading" | "processing" | "ready" | "failed"
  progress: number
  error?: string
  build?: Build
  cancel: () => void
}

const UploadContext = createContext<{ add: (files: Iterable<File>) => void } | null>(null)

let nextKey = 1

/** Runs uploads for the whole app, so they continue while you move between pages. */
export function UploadProvider({ children }: { children: ReactNode }) {
  const [uploads, setUploads] = useState<Upload[]>([])
  const { data: session } = useQuery(sessionQuery)
  const allowed = canEdit(session)

  const add = useCallback((files: Iterable<File>) => {
    for (const file of files) {
      const key = nextKey++
      const abort = new AbortController()
      const update = (change: Partial<Upload>) => setUploads((list) => list.map((u) => (u.key === key ? { ...u, ...change } : u)))
      setUploads((list) => [...list, { key, file, phase: "uploading", progress: 0, cancel: () => abort.abort() }])
      void (async () => {
        try {
          if (!/\.(ipa|apk)$/i.test(file.name)) throw new Error("Choose an IPA or APK file.")
          const started = await uploadFile(file, abort.signal, (progress) => update({ progress }))
          update({ phase: "processing", progress: 1 })
          const build = await waitForBuild(started.id, abort.signal)
          if (build.status === "failed") throw new Error(build.error)
          update({ phase: "ready", build })
        } catch (e) {
          if (isCancelled(e)) setUploads((list) => list.filter((u) => u.key !== key))
          else update({ phase: "failed", error: e instanceof Error ? e.message : "The upload failed." })
        }
        void queryClient.invalidateQueries({ queryKey: ["apps"] })
        void queryClient.invalidateQueries({ queryKey: ["unfinished"] })
      })()
    }
  }, [])

  const busy = uploads.some((u) => u.phase === "uploading")
  useEffect(() => {
    if (!busy) return
    const warn = (e: BeforeUnloadEvent) => e.preventDefault()
    window.addEventListener("beforeunload", warn)
    return () => window.removeEventListener("beforeunload", warn)
  }, [busy])

  const value = useMemo(() => ({ add }), [add])
  return (
    <UploadContext value={value}>
      {children}
      {allowed && <DropTarget onDrop={add} />}
      <UploadDock uploads={uploads} onDismiss={(key) => setUploads((list) => list.filter((u) => u.key !== key))} />
    </UploadContext>
  )
}

export function UploadButton({ children = "Upload build", ...props }: ComponentProps<typeof Button>) {
  const uploads = use(UploadContext)
  const input = useRef<HTMLInputElement>(null)
  return (
    <>
      <Button {...props} onClick={() => input.current?.click()}>
        <UploadIcon />
        {children}
      </Button>
      <input
        ref={input}
        type="file"
        accept=".ipa,.apk"
        multiple
        hidden
        aria-label="Choose IPA or APK files"
        onChange={(e) => {
          uploads?.add([...(e.target.files ?? [])])
          e.target.value = ""
        }}
      />
    </>
  )
}

/** The whole window accepts files. */
function DropTarget({ onDrop }: { onDrop: (files: Iterable<File>) => void }) {
  const [over, setOver] = useState(false)
  useEffect(() => {
    let depth = 0 // dragenter and dragleave also fire for every child element
    const hasFiles = (e: DragEvent) => e.dataTransfer?.types.includes("Files") ?? false
    const enter = (e: DragEvent) => {
      if (hasFiles(e)) setOver(++depth > 0)
    }
    const leave = (e: DragEvent) => {
      if (hasFiles(e)) setOver(--depth > 0)
    }
    const move = (e: DragEvent) => {
      if (hasFiles(e)) e.preventDefault()
    }
    const drop = (e: DragEvent) => {
      if (!hasFiles(e)) return
      e.preventDefault()
      depth = 0
      setOver(false)
      onDrop([...(e.dataTransfer?.files ?? [])])
    }
    window.addEventListener("dragenter", enter)
    window.addEventListener("dragleave", leave)
    window.addEventListener("dragover", move)
    window.addEventListener("drop", drop)
    return () => {
      window.removeEventListener("dragenter", enter)
      window.removeEventListener("dragleave", leave)
      window.removeEventListener("dragover", move)
      window.removeEventListener("drop", drop)
    }
  }, [onDrop])
  if (!over) return null
  return (
    <div role="status" className="pointer-events-none fixed inset-0 z-50 grid place-content-center justify-items-center gap-6 bg-primary p-6 text-primary-foreground">
      <img src="/box.svg" alt="" className="w-72 sm:w-96" />
      <p className="headline text-center text-6xl text-balance sm:text-8xl">Drop to upload</p>
    </div>
  )
}

const phaseParcel = { uploading: "processing", processing: "processing", ready: "ready", failed: "failed" } as const

function UploadDock({ uploads, onDismiss }: { uploads: Upload[]; onDismiss: (key: number) => void }) {
  if (uploads.length === 0) return null
  return (
    <section
      aria-label="Uploads"
      className="fixed inset-x-3 bottom-3 z-40 max-h-[50vh] divide-y overflow-y-auto rounded-lg border bg-popover text-popover-foreground shadow-lg sm:inset-x-auto sm:right-5 sm:bottom-5 sm:w-96"
    >
      {uploads.map((u) => {
        const percent = Math.floor(u.progress * 100)
        const title = u.build ? `${u.build.name} ${buildLabel(u.build)}` : u.file.name
        return (
          <div key={u.key} className="flex items-start gap-3 p-3.5">
            <StatusParcel status={phaseParcel[u.phase]} className="mt-0.5" />
            <div className="min-w-0 flex-1 text-sm">
              <p className="truncate font-medium">{title}</p>
              <p role="status" className={u.phase === "failed" ? "text-destructive" : "text-muted-foreground"}>
                {u.phase === "uploading" && `Uploading ${percent}% of ${fileSize(u.file.size)}`}
                {u.phase === "processing" && "Reading the app's details"}
                {u.phase === "ready" && "Ready to share"}
                {u.phase === "failed" && u.error}
              </p>
              {u.phase === "uploading" && (
                <div
                  role="progressbar"
                  aria-label={`Uploading ${u.file.name}`}
                  aria-valuenow={percent}
                  className="mt-2 h-1.5 overflow-hidden rounded-full bg-muted"
                >
                  <div className="h-full bg-primary transition-[width]" style={{ width: `${percent}%` }} />
                </div>
              )}
            </div>
            {u.phase === "ready" && u.build?.appId && (
              <Button asChild size="sm" onClick={() => onDismiss(u.key)}>
                <Link to="/apps/$appId" params={{ appId: u.build.appId }} search={{ share: u.build.id }}>
                  Share
                </Link>
              </Button>
            )}
            <Button
              variant="ghost"
              size="icon-sm"
              aria-label={u.phase === "uploading" ? `Cancel upload of ${title}` : `Dismiss ${title}`}
              onClick={() => (u.phase === "uploading" ? u.cancel() : onDismiss(u.key))}
            >
              <XIcon />
            </Button>
          </div>
        )
      })}
    </section>
  )
}
