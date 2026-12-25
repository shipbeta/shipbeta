import { useMutation, useQuery } from "@tanstack/react-query"
import { useId, useState, type FormEvent } from "react"
import { toast } from "sonner"
import { Confirm } from "@/components/confirm"
import { CopyButton } from "@/components/copy-button"
import { Field, FormError, formValues } from "@/components/form"
import { Select } from "@/components/select"
import { Button } from "@/components/ui/button"
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog"
import { Input } from "@/components/ui/input"
import { Label } from "@/components/ui/label"
import { Textarea } from "@/components/ui/textarea"
import { client, invitesQuery, isAdmin, membersQuery, queryClient, send, sessionQuery, type Invite, type Member } from "@/lib/api"
import { ago, plural, roleCan, roleName } from "@/lib/format"

type Open = { kind: "invite" } | { kind: "remove" | "leave"; member: Member } | { kind: "withdraw"; invite: Invite } | { kind: "demote"; member: Member; role: Member["role"] }

export function TeamPage() {
  const { data: session } = useQuery(sessionQuery)
  const admin = isAdmin(session)
  const members = useQuery(membersQuery)
  const invites = useQuery({ ...invitesQuery, enabled: admin })
  const [open, setOpen] = useState<Open>()
  const close = () => setOpen(undefined)
  if (members.isPending) return null
  // If only a refresh failed, keep showing what we have: an open dialog may hold a secret or unsaved text.
  if (!members.data) return <p role="alert">{members.error?.message}</p>

  return (
    <div className="max-w-3xl">
      <div className="mb-5 flex items-center justify-between gap-4">
        <h1 className="version text-2xl">Team</h1>
        {admin && <Button onClick={() => setOpen({ kind: "invite" })}>Invite someone</Button>}
      </div>
      <ul className="divide-y rounded-lg border bg-card">
        {members.data.map((m) => (
          <MemberRow
            key={m.id}
            member={m}
            self={m.id === session?.user?.id}
            // Only owners can change other owners.
            editable={admin && (m.role !== "owner" || session?.role === "owner")}
            canMakeOwner={session?.role === "owner"}
            onDemote={(role) => setOpen({ kind: "demote", member: m, role })}
            onRemove={() => setOpen({ kind: m.id === session?.user?.id ? "leave" : "remove", member: m })}
          />
        ))}
      </ul>

      {admin && (invites.data?.length ?? 0) > 0 && (
        <section className="mt-10">
          <h2 className="mb-3 font-semibold">Open invites</h2>
          <ul className="divide-y rounded-lg border bg-card">
            {invites.data?.map((i) => (
              <li key={i.id} className="flex items-center gap-4 p-4">
                <div className="min-w-0 flex-1 text-sm">
                  <p className="truncate font-medium">{i.label}</p>
                  <p className="text-muted-foreground">
                    {roleName[i.role]}, expires {ago(i.expiresAt)}
                  </p>
                </div>
                <Button variant="outline" aria-label={`Withdraw invite for ${i.label}`} onClick={() => setOpen({ kind: "withdraw", invite: i })}>
                  Withdraw
                </Button>
              </li>
            ))}
          </ul>
        </section>
      )}

      {admin && <OrganizationSettings key={`${session?.organization}\n${session?.installNote}`} name={session?.organization ?? ""} note={session?.installNote ?? ""} />}

      {open?.kind === "invite" && <InviteDialog onClose={close} />}
      {open?.kind === "withdraw" && (
        <Confirm
          title={`Withdraw the invite for ${open.invite.label}?`}
          action="Withdraw invite"
          onClose={close}
          onConfirm={async () => {
            await send(client.DELETE("/api/v1/invites/{id}", { params: { path: { id: open.invite.id } } }))
            await queryClient.invalidateQueries({ queryKey: ["invites"] })
          }}
        >
          The link stops working. You can create a new one at any time.
        </Confirm>
      )}
      {open?.kind === "remove" && (
        <Confirm
          title={`Remove ${open.member.name}?`}
          action="Remove"
          onClose={close}
          onConfirm={async () => {
            await send(client.DELETE("/api/v1/members/{id}", { params: { path: { id: open.member.id } } }))
            await queryClient.invalidateQueries({ queryKey: ["members"] })
          }}
        >
          They lose access right away. Their builds and links stay.
          {open.member.tokenCount > 0 &&
            ` They also created ${plural(open.member.tokenCount, "API token")}, which will keep working. Delete them on the API tokens page if ${open.member.name} may still have them.`}
        </Confirm>
      )}
      {open?.kind === "demote" && (
        <Confirm
          title={`Make ${open.member.name} a ${roleName[open.role].toLowerCase()}?`}
          action="Change role"
          onClose={close}
          onConfirm={async () => {
            await send(client.PUT("/api/v1/members/{id}", { params: { path: { id: open.member.id } }, body: { role: open.role } }))
            await queryClient.invalidateQueries({ queryKey: ["members"] })
          }}
        >
          They created {plural(open.member.tokenCount, "API token")}, which will keep working with the rights they have now. Delete them on the API tokens page if {open.member.name} shouldn't have them anymore.
        </Confirm>
      )}
      {open?.kind === "leave" && (
        <Confirm
          title={`Leave ${session?.organization}?`}
          action="Leave"
          onClose={close}
          onConfirm={async () => {
            await send(client.DELETE("/api/v1/me/membership"))
            window.location.assign("/")
          }}
        >
          You lose access right away. You need a new invite to come back.
        </Confirm>
      )}
    </div>
  )
}

function MemberRow({ member, self, editable, canMakeOwner, onDemote, onRemove }: { member: Member; self: boolean; editable: boolean; canMakeOwner: boolean; onDemote: (role: Member["role"]) => void; onRemove: () => void }) {
  const change = useMutation({
    mutationFn: (role: Member["role"]) => send(client.PUT("/api/v1/members/{id}", { params: { path: { id: member.id } }, body: { role } })),
    onSuccess: (_, role) => {
      toast.success(`${self ? "You're" : `${member.name} is`} now ${role === "viewer" || role === "developer" ? "a" : "an"} ${roleName[role].toLowerCase()}`)
      if (self) void queryClient.invalidateQueries({ queryKey: ["session"] })
    },
    onError: (e) => toast.error(e.message),
    onSettled: () => queryClient.invalidateQueries({ queryKey: ["members"] }),
  })
  return (
    <li className="flex flex-wrap items-center gap-x-4 gap-y-3 p-4">
      <div className="min-w-0 flex-1 basis-52">
        <p className="truncate font-semibold">
          {member.name}
          {self && <span className="font-normal text-muted-foreground"> (you)</span>}
        </p>
        <p className="truncate text-sm text-muted-foreground">{member.email}</p>
      </div>
      {editable ? (
        <Select aria-label={`Role of ${member.name}`} className="w-36" value={member.role} disabled={change.isPending} onChange={(e) => {
            const role = e.target.value as Member["role"]
            // Their API tokens outlive the role, so say so first.
            if (!self && member.tokenCount > 0 && (role === "developer" || role === "viewer") && (member.role === "owner" || member.role === "admin")) onDemote(role)
            else change.mutate(role)
          }}>
          {(canMakeOwner || member.role === "owner") && <option value="owner">Owner</option>}
          <option value="admin">Admin</option>
          <option value="developer">Developer</option>
          <option value="viewer">Viewer</option>
        </Select>
      ) : (
        <span className="text-sm text-muted-foreground">{roleName[member.role]}</span>
      )}
      {(editable || self) && (
        <Button variant="outline" className="w-20" aria-label={self ? "Leave the team" : `Remove ${member.name}`} onClick={onRemove}>
          {self ? "Leave" : "Remove"}
        </Button>
      )}
    </li>
  )
}

function InviteDialog({ onClose }: { onClose: () => void }) {
  const [role, setRole] = useState<Invite["role"]>("developer")
  const id = useId()
  const { data: session } = useQuery(sessionQuery)
  const create = useMutation({
    mutationFn: ({ label, email }: Record<string, string>) => send(client.POST("/api/v1/invites", { body: { label: label!, role, email: email || undefined } })),
    onSuccess: () => void queryClient.invalidateQueries({ queryKey: ["invites"] }),
  })
  const submit = (e: FormEvent<HTMLFormElement>) => {
    e.preventDefault()
    create.mutate(formValues(e.currentTarget))
  }
  return (
    <Dialog open onOpenChange={(o) => !o && onClose()}>
      <DialogContent className="gap-5 p-6 sm:max-w-md">
        {create.data ? (
          <>
            <DialogHeader>
              <DialogTitle className="text-xl font-semibold">Invite ready</DialogTitle>
              <DialogDescription>
                {create.data.emailed
                  ? `${create.data.label} is getting an email with this link. It works once, for 7 days.`
                  : `Send this link to ${create.data.label}. It works once, for 7 days, and won't be shown again.`}
              </DialogDescription>
            </DialogHeader>
            <div className="flex min-w-0 gap-2">
              <Input readOnly aria-label="Invite link" value={create.data.url} onFocus={(e) => e.target.select()} className="min-w-0" />
              <CopyButton text={create.data.url ?? ""} />
            </div>
            {create.variables?.email && !create.data.emailed && (
              <p role="alert" className="text-sm font-medium text-destructive">
                The email couldn't be sent, so send the link yourself.
              </p>
            )}
            <DialogFooter className="-mx-6 -mb-6 px-6">
              <Button variant="outline" onClick={onClose}>
                Done
              </Button>
            </DialogFooter>
          </>
        ) : (
          <form onSubmit={submit} className="grid gap-5">
            <DialogHeader>
              <DialogTitle className="text-xl font-semibold">Invite someone</DialogTitle>
              <DialogDescription>You get a link to send them. They choose their own password.</DialogDescription>
            </DialogHeader>
            <Field label="Who is it for?" name="label" required maxLength={100} autoComplete="off" placeholder="Ben" hint="Their name, so you can tell invites apart." />
            {session?.canEmail && <Field label="Email (optional)" name="email" type="email" maxLength={254} autoComplete="off" hint="We send them the link. Leave this out to send it yourself." />}
            <div className="grid gap-1.5">
              <Label htmlFor={id}>Role</Label>
              <Select id={id} aria-describedby={`${id}-help`} value={role} onChange={(e) => setRole(e.target.value as Invite["role"])}>
                <option value="admin">Admin</option>
                <option value="developer">Developer</option>
                <option value="viewer">Viewer</option>
              </Select>
              <p id={`${id}-help`} className="text-sm text-muted-foreground">
                They can {roleCan[role]}
              </p>
            </div>
            <FormError error={create.error} />
            <DialogFooter className="-mx-6 -mb-6 px-6">
              <Button type="button" variant="outline" onClick={onClose}>
                Cancel
              </Button>
              <Button type="submit" disabled={create.isPending}>
                Create invite
              </Button>
            </DialogFooter>
          </form>
        )}
      </DialogContent>
    </Dialog>
  )
}

function OrganizationSettings({ name, note }: { name: string; note: string }) {
  const id = useId()
  const save = useMutation({
    mutationFn: (v: Record<string, string>) => send(client.PUT("/api/v1/organization", { body: { name: v.name!, installNote: v.note!.trim() } })),
    onSuccess: async () => {
      await queryClient.invalidateQueries({ queryKey: ["session"] })
      toast.success("Settings saved")
    },
  })
  const submit = (e: FormEvent<HTMLFormElement>) => {
    e.preventDefault()
    save.mutate(formValues(e.currentTarget))
  }
  return (
    <form onSubmit={submit} className="mt-10 grid max-w-md gap-4">
      <h2 className="font-semibold">Settings</h2>
      <Field label="Team or company name" name="name" defaultValue={name} required maxLength={100} />
      <div className="grid gap-1.5">
        <Label htmlFor={id}>Note for testers (optional)</Label>
        <Textarea id={id} name="note" rows={4} maxLength={2000} defaultValue={note} aria-describedby={`${id}-hint`} className="bg-card" placeholder="Questions? Write to qa@example.com." />
        <p id={`${id}-hint`} className="text-sm text-muted-foreground">
          Shown on every install page, for iPhone and Android.
        </p>
      </div>
      <FormError error={save.error} />
      <Button type="submit" variant="outline" className="justify-self-start" disabled={save.isPending}>
        Save settings
      </Button>
    </form>
  )
}
