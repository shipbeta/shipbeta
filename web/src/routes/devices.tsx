import { useMutation, useQuery } from "@tanstack/react-query"
import { EllipsisIcon } from "lucide-react"
import { useState } from "react"
import { toast } from "sonner"
import { Confirm } from "@/components/confirm"
import { CopyButton } from "@/components/copy-button"
import { Button } from "@/components/ui/button"
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from "@/components/ui/dropdown-menu"
import { Input } from "@/components/ui/input"
import { client, deviceLinkQuery, devicesQuery, queryClient, send, sessionQuery, type Device } from "@/lib/api"
import { ago, plural } from "@/lib/format"

export function DevicesPage() {
  const { data: session } = useQuery(sessionQuery)
  const devices = useQuery(devicesQuery)
  const [deleting, setDeleting] = useState<Device>()
  const save = useMutation({
    mutationFn: (onlyNew: boolean) => send(client.POST("/api/v1/device-export", { body: { onlyNew } })),
    onSuccess: (file) => {
      const url = URL.createObjectURL(new Blob([file.content], { type: "text/plain" }))
      const a = document.createElement("a")
      a.href = url
      a.download = "devices.txt"
      a.click()
      setTimeout(() => URL.revokeObjectURL(url), 10_000)
      void queryClient.invalidateQueries({ queryKey: ["devices"] })
      toast.success(`Exported ${plural(file.count, "device")}`)
    },
    onError: (e) => toast.error(e.message),
  })
  if (devices.isPending) return null
  // If only a refresh failed, keep showing what we have.
  if (!devices.data) return <p role="alert">{devices.error?.message}</p>
  const fresh = devices.data.filter((d) => !d.exportedAt).length

  return (
    <div className="max-w-3xl">
      <h1 className="version text-2xl">Devices</h1>
      <p className="mt-2 mb-6 max-w-prose text-pretty text-muted-foreground">
        Apple only lets Ad Hoc and Development builds run on iPhones and iPads you've added to your developer account. Testers register theirs here, so nobody has to look up device IDs.
      </p>
      {session && !session.supportsIos && (
        <p className="mb-6 rounded-lg border border-flag-yellow bg-card p-3.5 text-sm">
          iPhones can't register yet, because this server's address isn't HTTPS. Set <code className="font-medium">SHIPBETA_PUBLIC_URL</code> to an https:// address.
        </p>
      )}
      <RegistrationLink />

      <section className="mt-10">
        <div className="mb-3 flex flex-wrap items-center justify-between gap-x-4 gap-y-2">
          <h2 className="font-semibold">
            Registered <span className="font-normal text-muted-foreground">{plural(devices.data.length, "device")}</span>
          </h2>
          {devices.data.length > 0 && (
            <div className="flex gap-2">
              {fresh > 0 && (
                <Button disabled={save.isPending} onClick={() => save.mutate(true)}>
                  Export {fresh} new
                </Button>
              )}
              <Button variant="outline" disabled={save.isPending} onClick={() => save.mutate(false)}>
                Export all
              </Button>
            </div>
          )}
        </div>
        {devices.data.length === 0 ? (
          <p className="text-muted-foreground">Nobody has registered a device yet. Testers can also register from the install page of an iPhone build.</p>
        ) : (
          <>
            <ul className="divide-y rounded-lg border bg-card">
              {devices.data.map((d) => (
                <li key={d.id} className="flex items-center gap-3 py-3 pr-2 pl-4 text-sm">
                  <div className="min-w-0 flex-1">
                    <p className="truncate font-medium">
                      {d.name}
                      {!d.exportedAt && <span className="ml-2 rounded-sm bg-flag-yellow px-1.5 py-0.5 text-xs font-semibold text-[#10203a]">New</span>}
                    </p>
                    <p className="text-muted-foreground">
                      {[d.model, d.testerEmail, `registered ${ago(d.createdAt)}`].filter(Boolean).join(", ")}
                    </p>
                    <p className="text-muted-foreground tabular-nums [overflow-wrap:anywhere]">{d.udid}</p>
                  </div>
                  <CopyButton text={d.udid} iconOnly variant="ghost" size="icon" label={`Copy the device ID of ${d.name}`} />
                  <DropdownMenu>
                    <DropdownMenuTrigger asChild>
                      <Button variant="ghost" size="icon" aria-label={`More actions for ${d.name}`}>
                        <EllipsisIcon />
                      </Button>
                    </DropdownMenuTrigger>
                    <DropdownMenuContent align="end">
                      <DropdownMenuItem variant="destructive" onSelect={() => setDeleting(d)}>
                        Delete device
                      </DropdownMenuItem>
                    </DropdownMenuContent>
                  </DropdownMenu>
                </li>
              ))}
            </ul>
            <h3 className="mt-8 mb-2 font-semibold">Add them to your builds</h3>
            <ol className="list-decimal space-y-1 pl-5 text-sm">
              <li>Export the new devices.</li>
              <li>
                Open{" "}
                <a href="https://developer.apple.com/account/resources/devices/add" target="_blank" rel="noreferrer" className="text-primary underline underline-offset-4">
                  Register a New Device
                </a>{" "}
                on Apple's site, choose "Register Multiple Devices" and upload the file.
              </li>
              <li>Update your provisioning profile. With automatic signing, Xcode does this when you export the app.</li>
              <li>Upload the new build. Each tester's install page then says it's ready for their iPhone.</li>
            </ol>
          </>
        )}
      </section>

      {deleting && (
        <Confirm
          title={`Delete ${deleting.name}?`}
          action="Delete device"
          onClose={() => setDeleting(undefined)}
          onConfirm={async () => {
            await send(client.DELETE("/api/v1/devices/{id}", { params: { path: { id: deleting.id } } }))
            await queryClient.invalidateQueries({ queryKey: ["devices"] })
          }}
        >
          This only removes it from ShipBeta. It stays in your Apple developer account, and builds that include it still install.
        </Confirm>
      )}
    </div>
  )
}

function RegistrationLink() {
  const link = useQuery(deviceLinkQuery)
  const [confirm, setConfirm] = useState<"replace" | "off">()
  const store = (data: { url?: string }) => queryClient.setQueryData(deviceLinkQuery.queryKey, data)
  const create = useMutation({
    mutationFn: () => send(client.POST("/api/v1/device-link")),
    onSuccess: store,
    onError: (e) => toast.error(e.message),
  })
  if (!link.data) return link.error ? <p role="alert">{link.error.message}</p> : null
  const url = link.data.url
  return (
    <section className="rounded-lg border bg-card p-5">
      <h2 className="font-semibold">Registration link</h2>
      <p className="mt-1 mb-4 max-w-prose text-sm text-muted-foreground">Send this to anyone who should test on an iPhone or iPad. They open it in Safari and follow the steps.</p>
      {url ? (
        <div className="flex flex-wrap items-center gap-5">
          <img src={`${new URL(url).pathname}/qr.png`} alt="QR code for the registration page" className="size-28 rounded-lg border bg-white p-1.5" />
          <div className="grid min-w-0 flex-1 basis-64 gap-3">
            <div className="flex min-w-0 gap-2">
              <Input readOnly aria-label="Registration link" value={url} onFocus={(e) => e.target.select()} className="min-w-0" />
              <CopyButton text={url} />
            </div>
            <div className="flex gap-2">
              <Button variant="outline" size="sm" onClick={() => setConfirm("replace")}>
                Replace link
              </Button>
              <Button variant="outline" size="sm" onClick={() => setConfirm("off")}>
                Turn off
              </Button>
            </div>
          </div>
        </div>
      ) : (
        <Button disabled={create.isPending} onClick={() => create.mutate()}>
          Create link
        </Button>
      )}
      {confirm && (
        <Confirm
          title={confirm === "replace" ? "Replace the registration link?" : "Turn off the registration link?"}
          action={confirm === "replace" ? "Replace link" : "Turn off"}
          onClose={() => setConfirm(undefined)}
          onConfirm={async () => {
            if (confirm === "replace") store(await send(client.POST("/api/v1/device-link")))
            else {
              await send(client.DELETE("/api/v1/device-link"))
              store({})
            }
          }}
        >
          The current link stops working. Devices that are already registered stay.
        </Confirm>
      )}
    </section>
  )
}
