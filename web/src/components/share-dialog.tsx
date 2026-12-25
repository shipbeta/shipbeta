import { useMutation, useQuery } from "@tanstack/react-query"
import { Link as RouterLink } from "@tanstack/react-router"
import { useId, useState, type FormEvent, type ReactNode } from "react"
import { CopyButton } from "@/components/copy-button"
import { FormError } from "@/components/form"
import { Select } from "@/components/select"
import { Button } from "@/components/ui/button"
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog"
import { Input } from "@/components/ui/input"
import { Label } from "@/components/ui/label"
import { Switch } from "@/components/ui/switch"
import { client, groupsQuery, queryClient, send, sessionQuery, type Build, type Link, type LinkRules } from "@/lib/api"
import { buildLabel } from "@/lib/format"

const DAY = 86_400_000

/** The value a date input needs, in the person's own time zone. */
const toDateInput = (d: Date) => new Date(d.getTime() - d.getTimezoneOffset() * 60_000).toISOString().slice(0, 10)

/** A link works through the end of the chosen day. */
const endOfDay = (date: string) => new Date(`${date}T23:59:59`)

function Rule({ label, on, onChange, children }: { label: string; on: boolean; onChange: (on: boolean) => void; children: ReactNode }) {
  const id = useId()
  return (
    <div className="py-3">
      <div className="flex items-center justify-between gap-4">
        <Label htmlFor={id}>{label}</Label>
        <Switch id={id} checked={on} onCheckedChange={onChange} />
      </div>
      {on && <div className="mt-2.5">{children}</div>}
    </div>
  )
}

type Props = { appId: string; onClose: () => void } & ({ build: Build; isLatest: boolean; link?: undefined } | { link: Link; build?: undefined; isLatest?: undefined })

/** Creates a link for a build, or changes an existing link's rules. */
export function ShareDialog({ appId, build, isLatest, link, onClose }: Props) {
  const [created, setCreated] = useState<Link>()
  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogContent className="gap-5 p-6 sm:max-w-md">
        {created ? (
          <Created link={created} onClose={onClose} />
        ) : (
          <RulesForm appId={appId} build={build} isLatest={isLatest} link={link} onDone={(l) => (link ? onClose() : setCreated(l))} onClose={onClose} />
        )}
      </DialogContent>
    </Dialog>
  )
}

function RulesForm({ appId, build, isLatest, link, onDone, onClose }: { appId: string; build?: Build; isLatest?: boolean; link?: Link; onDone: (l: Link) => void; onClose: () => void }) {
  const [latest, setLatest] = useState(isLatest ?? false)
  const { data: session } = useQuery(sessionQuery)
  const { data: groups = [] } = useQuery(groupsQuery)
  const [groupId, setGroupId] = useState(link?.groupId ?? "")
  const [notify, setNotify] = useState(link?.notify ?? true)
  const forGroup = groupId !== ""
  const newest = link ? !link.buildId : latest
  const [name, setName] = useState(link?.name ?? "")
  const [usePassword, setUsePassword] = useState(link?.hasPassword ?? false)
  const [password, setPassword] = useState("")
  const [expires, setExpires] = useState(!!link?.expiresAt)
  const [date, setDate] = useState(() => toDateInput(link?.expiresAt ? new Date(link.expiresAt) : new Date(Date.now() + 7 * DAY)))
  const [limited, setLimited] = useState(!!link?.installLimit)
  const [limit, setLimit] = useState(String(link?.installLimit ?? 25))
  const nameId = useId()
  const whoId = useId()

  const save = useMutation({
    mutationFn: () => {
      const sameDate = link?.expiresAt && toDateInput(new Date(link.expiresAt)) === date
      const rules: LinkRules = {
        name,
        expiresAt: expires ? (sameDate ? link.expiresAt : endOfDay(date).toISOString()) : undefined,
        installLimit: limited ? Number(limit) : undefined,
        // Leaving the password out keeps the current one.
        password: !usePassword || forGroup ? "" : password || undefined,
        notify: forGroup && notify,
      }
      return link
        ? send(client.PUT("/api/v1/links/{id}", { params: { path: { id: link.id } }, body: rules }))
        : send(client.POST("/api/v1/links", { body: { ...rules, buildId: build!.id, latest, groupId: groupId || undefined } }))
    },
    onSuccess: (l) => {
      void queryClient.invalidateQueries({ queryKey: ["apps", appId, "links"] })
      onDone(l)
    },
  })
  const submit = (e: FormEvent) => {
    e.preventDefault()
    save.mutate()
  }

  return (
    <form onSubmit={submit} className="grid gap-5">
      <DialogHeader>
        <DialogTitle className="text-xl font-semibold">{link ? "Edit link" : `Share ${build!.name}`}</DialogTitle>
        <DialogDescription>{link ? "Changes apply right away, even for people who already have the link." : "Choose what to share, and with whom."}</DialogDescription>
      </DialogHeader>
      {build && (
        <fieldset className="grid gap-2">
          <legend className="mb-2 text-sm font-medium">What the link installs</legend>
          {[
            { value: false, title: `Version ${buildLabel(build)}`, detail: "Always this build" },
            { value: true, title: "The newest version", detail: "Updates each time you upload a build" },
          ].map((o) => (
            <label
              key={o.title}
              className="flex cursor-pointer items-start gap-3 rounded-lg border bg-card p-3 text-sm has-checked:border-primary has-checked:ring-1 has-checked:ring-primary has-focus-visible:ring-3 has-focus-visible:ring-ring/50"
            >
              <input type="radio" name="target" className="mt-1 accent-primary outline-none" checked={latest === o.value} onChange={() => setLatest(o.value)} />
              <span>
                <span className="block font-medium">{o.title}</span>
                <span className="text-muted-foreground">{o.detail}</span>
              </span>
            </label>
          ))}
        </fieldset>
      )}
      <div className="grid gap-1.5">
        <Label htmlFor={whoId}>Who can open it</Label>
        <Select id={whoId} value={groupId} disabled={!!link || !session?.canEmail} onChange={(e) => setGroupId(e.target.value)}>
          <option value="">Anyone with the link</option>
          {groups.map((g) => (
            <option key={g.id} value={g.id}>
              Only testers in {g.name} ({g.testers?.length ?? 0})
            </option>
          ))}
        </Select>
        {!link && groups.length === 0 && (
          <p className="text-sm text-muted-foreground">
            To limit it to certain people, first{" "}
            <RouterLink to="/testers" className="font-medium underline decoration-primary decoration-2 underline-offset-4">
              create a tester group
            </RouterLink>
            .
          </p>
        )}
        {!link && groups.length > 0 && session && !session.canEmail && <p className="text-sm text-muted-foreground">Sharing with a group needs email, which isn't set up on this server.</p>}
        {forGroup && <p className="text-sm text-muted-foreground">They sign in with a link sent to their email.</p>}
      </div>
      <div className="divide-y border-y">
        {forGroup && (
          <Rule label={newest ? "Email them about every new build" : "Email them the link"} on={notify} onChange={setNotify}>
            {!link?.notify && <p className="text-sm text-muted-foreground">{newest ? "Starting with the current build, right away." : "Right away."}</p>}
          </Rule>
        )}
        {!forGroup && <Rule label="Ask for a password" on={usePassword} onChange={setUsePassword}>
          <Input
            aria-label="Password"
            type="text"
            autoComplete="off"
            minLength={8}
            maxLength={100}
            required={!link?.hasPassword}
            placeholder={link?.hasPassword ? "Leave empty to keep the current password" : "At least 8 characters"}
            value={password}
            onChange={(e) => setPassword(e.target.value)}
          />
        </Rule>}
        <Rule label="Stop working after a date" on={expires} onChange={setExpires}>
          <Input aria-label="Last day" type="date" required min={toDateInput(new Date())} value={date} onChange={(e) => setDate(e.target.value)} />
        </Rule>
        <Rule label="Limit the number of installs" on={limited} onChange={setLimited}>
          <Input aria-label="Install limit" type="number" required min={1} max={1_000_000} step={1} value={limit} onChange={(e) => setLimit(e.target.value)} />
          <p className="mt-1.5 text-sm text-muted-foreground">Counts each time someone starts an install.</p>
        </Rule>
      </div>
      <div className="grid gap-1.5">
        <Label htmlFor={nameId}>Label (optional)</Label>
        <Input id={nameId} maxLength={100} placeholder="QA team" value={name} onChange={(e) => setName(e.target.value)} />
        <p className="text-sm text-muted-foreground">Only your team sees this.</p>
      </div>
      <FormError error={save.error} />
      <DialogFooter className="-mx-6 -mb-6 px-6">
        <Button type="button" variant="outline" onClick={onClose}>
          Cancel
        </Button>
        <Button type="submit" disabled={save.isPending}>
          {link ? "Save changes" : "Create link"}
        </Button>
      </DialogFooter>
    </form>
  )
}

export const qrImage = (link: Link) => `${new URL(link.url).pathname}/qr.png`

function Created({ link, onClose }: { link: Link; onClose: () => void }) {
  return (
    <>
      <DialogHeader>
        <DialogTitle className="text-xl font-semibold">Link ready</DialogTitle>
        <DialogDescription>{link.notify ? "Your testers are getting an email now. You can also send them this link." : "Send it to your testers, or let them scan the code."}</DialogDescription>
      </DialogHeader>
      <LinkShare link={link} />
      <DialogFooter className="-mx-6 -mb-6 px-6">
        <Button type="button" variant="outline" onClick={onClose}>
          Done
        </Button>
      </DialogFooter>
    </>
  )
}

export function LinkShare({ link }: { link: Link }) {
  return (
    <div className="grid min-w-0 gap-4">
      <img src={qrImage(link)} alt="QR code for the install page" className="mx-auto size-48 rounded-lg border bg-white p-2" />
      <div className="flex min-w-0 gap-2">
        <Input readOnly aria-label="Link" value={link.url} onFocus={(e) => e.target.select()} className="min-w-0" />
        <CopyButton text={link.url} />
      </div>
    </div>
  )
}
