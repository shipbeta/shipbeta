import { useMutation, useQuery } from "@tanstack/react-query"
import { EllipsisIcon, XIcon } from "lucide-react"
import { useId, useState, type FormEvent } from "react"
import { toast } from "sonner"
import { Confirm } from "@/components/confirm"
import { Field, FormError, formValues } from "@/components/form"
import { Button } from "@/components/ui/button"
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog"
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from "@/components/ui/dropdown-menu"
import { Label } from "@/components/ui/label"
import { Textarea } from "@/components/ui/textarea"
import { client, groupsQuery, queryClient, send, sessionQuery, type Group, type Tester } from "@/lib/api"
import { ago, plural, splitAddresses } from "@/lib/format"

type Open = { kind: "create" } | { kind: "add" | "rename" | "delete"; group: Group } | { kind: "remove"; group: Group; tester: Tester }

const refresh = () => queryClient.invalidateQueries({ queryKey: ["groups"] })

export function TestersPage() {
  const { data: session } = useQuery(sessionQuery)
  const groups = useQuery(groupsQuery)
  const [open, setOpen] = useState<Open>()
  const close = () => setOpen(undefined)
  if (groups.isPending) return null
  // If only a refresh failed, keep showing what we have: an open dialog may hold unsaved text.
  if (!groups.data) return <p role="alert">{groups.error?.message}</p>

  return (
    <div className="max-w-3xl">
      <div className="mb-2 flex items-center justify-between gap-4">
        <h1 className="version text-2xl">Testers</h1>
        <Button onClick={() => setOpen({ kind: "create" })}>Create group</Button>
      </div>
      <p className="mb-6 max-w-prose text-pretty text-muted-foreground">Put testers in a group, then share a build with that group. Only they can open the link, and they can get an email for every new build.</p>
      {session && !session.canEmail && (
        <p className="mb-6 rounded-lg border border-flag-yellow bg-card p-3.5 text-sm">
          This server can't send email yet, so you can't share with groups. Whoever runs it needs to set <code className="font-medium">SHIPBETA_SMTP_HOST</code> and the other mail settings.
        </p>
      )}
      {groups.data.length === 0 && <p className="rounded-lg border-2 border-dashed border-input/50 px-6 py-10 text-muted-foreground">No groups yet. Start with one for the people who test every build, such as "QA".</p>}
      <div className="grid gap-9">
        {groups.data.map((g) => (
          <GroupSection key={g.id} group={g} onOpen={setOpen} />
        ))}
      </div>

      {open?.kind === "create" && <NameDialog onClose={close} />}
      {open?.kind === "rename" && <NameDialog group={open.group} onClose={close} />}
      {open?.kind === "add" && <AddDialog group={open.group} onClose={close} />}
      {open?.kind === "remove" && (
        <Confirm
          title={`Remove ${open.tester.name || open.tester.email} from ${open.group.name}?`}
          action="Remove"
          onClose={close}
          onConfirm={async () => {
            await send(client.DELETE("/api/v1/groups/{id}/testers/{testerId}", { params: { path: { id: open.group.id, testerId: open.tester.id } } }))
            await refresh()
          }}
        >
          They can't open this group's links anymore, and get no more emails about them. Apps they installed stay on their phone.
        </Confirm>
      )}
      {open?.kind === "delete" && (
        <Confirm
          title={`Delete ${open.group.name}?`}
          action="Delete group"
          onClose={close}
          onConfirm={async () => {
            await send(client.DELETE("/api/v1/groups/{id}", { params: { path: { id: open.group.id } } }))
            await refresh()
            void queryClient.invalidateQueries({ queryKey: ["apps"] })
          }}
        >
          Links shared with this group stop working and are deleted. This can't be undone.
        </Confirm>
      )}
    </div>
  )
}

function GroupSection({ group, onOpen }: { group: Group; onOpen: (o: Open) => void }) {
  const testers = group.testers ?? []
  return (
    <section aria-label={group.name}>
      <div className="mb-3 flex items-center gap-2">
        <h2 className="min-w-0 flex-1 truncate font-semibold">
          {group.name} <span className="font-normal text-muted-foreground">{plural(testers.length, "tester")}</span>
        </h2>
        <Button variant="outline" aria-label={`Add testers to ${group.name}`} onClick={() => onOpen({ kind: "add", group })}>
          Add testers
        </Button>
        <DropdownMenu>
          <DropdownMenuTrigger asChild>
            <Button variant="ghost" size="icon" aria-label={`More actions for ${group.name}`}>
              <EllipsisIcon />
            </Button>
          </DropdownMenuTrigger>
          <DropdownMenuContent align="end" className="min-w-40">
            <DropdownMenuItem onSelect={() => onOpen({ kind: "rename", group })}>Rename</DropdownMenuItem>
            <DropdownMenuItem variant="destructive" onSelect={() => onOpen({ kind: "delete", group })}>
              Delete group
            </DropdownMenuItem>
          </DropdownMenuContent>
        </DropdownMenu>
      </div>
      {testers.length > 0 && (
        <ul className="divide-y rounded-lg border bg-card">
          {testers.map((t) => (
            <li key={t.id} className="flex items-center gap-3 py-2.5 pr-2 pl-4 text-sm">
              <div className="min-w-0 flex-1">
                <p className="truncate font-medium">{t.name || t.email}</p>
                {t.name && <p className="truncate text-muted-foreground">{t.email}</p>}
                <p className="truncate text-muted-foreground">
                  {t.lastInstall ? `Installed ${t.lastInstall} ${ago(t.lastInstallAt!)}` : "No installs yet"}
                  {t.unsubscribed && ", emails turned off"}
                </p>
              </div>
              <Button variant="ghost" size="icon" aria-label={`Remove ${t.name || t.email}`} onClick={() => onOpen({ kind: "remove", group, tester: t })}>
                <XIcon />
              </Button>
            </li>
          ))}
        </ul>
      )}
    </section>
  )
}

function NameDialog({ group, onClose }: { group?: Group; onClose: () => void }) {
  const save = useMutation({
    mutationFn: async (name: string) => {
      if (group) await send(client.PUT("/api/v1/groups/{id}", { params: { path: { id: group.id } }, body: { name } }))
      else await send(client.POST("/api/v1/groups", { body: { name } }))
    },
    onSuccess: async () => {
      await refresh()
      onClose()
    },
  })
  const submit = (e: FormEvent<HTMLFormElement>) => {
    e.preventDefault()
    save.mutate(formValues(e.currentTarget).name!)
  }
  return (
    <Dialog open onOpenChange={(o) => !o && onClose()}>
      <DialogContent className="p-6 sm:max-w-md">
        <form onSubmit={submit} className="grid gap-5">
          <DialogHeader>
            <DialogTitle className="text-xl font-semibold">{group ? `Rename ${group.name}` : "Create group"}</DialogTitle>
            <DialogDescription>Testers never see this name.</DialogDescription>
          </DialogHeader>
          <Field label="Group name" name="name" defaultValue={group?.name} required maxLength={100} autoComplete="off" placeholder="QA" />
          <FormError error={save.error} />
          <DialogFooter className="-mx-6 -mb-6 px-6">
            <Button type="button" variant="outline" onClick={onClose}>
              Cancel
            </Button>
            <Button type="submit" disabled={save.isPending}>
              {group ? "Save name" : "Create group"}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  )
}

function AddDialog({ group, onClose }: { group: Group; onClose: () => void }) {
  const [text, setText] = useState("")
  const id = useId()
  const emails = splitAddresses(text)
  const add = useMutation({
    mutationFn: () => send(client.POST("/api/v1/groups/{id}/testers", { params: { path: { id: group.id } }, body: { emails } })),
    onSuccess: async (r) => {
      await refresh()
      toast.success(`Added ${plural(r.added, "tester")} to ${group.name}`)
      onClose()
    },
  })
  const submit = (e: FormEvent) => {
    e.preventDefault()
    add.mutate()
  }
  return (
    <Dialog open onOpenChange={(o) => !o && onClose()}>
      <DialogContent className="p-6 sm:max-w-md">
        <form onSubmit={submit} className="grid gap-5">
          <DialogHeader>
            <DialogTitle className="text-xl font-semibold">Add testers to {group.name}</DialogTitle>
            <DialogDescription>They don't get an email until you share a build with the group.</DialogDescription>
          </DialogHeader>
          <div className="grid gap-1.5">
            <Label htmlFor={id}>Email addresses</Label>
            <Textarea id={id} rows={6} required value={text} onChange={(e) => setText(e.target.value)} placeholder={"ben@example.com\nCleo Diaz <cleo@example.com>"} aria-describedby={`${id}-hint`} className="bg-card" />
            <p id={`${id}-hint`} className="text-sm text-muted-foreground">
              One per line, or separated by commas.
            </p>
          </div>
          <FormError error={add.error} />
          <DialogFooter className="-mx-6 -mb-6 px-6">
            <Button type="button" variant="outline" onClick={onClose}>
              Cancel
            </Button>
            <Button type="submit" disabled={add.isPending || emails.length === 0}>
              {emails.length > 1 ? `Add ${emails.length} testers` : "Add tester"}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  )
}
