import { useMutation, useQuery } from "@tanstack/react-query"
import { useId, useState, type FormEvent } from "react"
import { Confirm } from "@/components/confirm"
import { CopyButton } from "@/components/copy-button"
import { Field, FormError, formValues } from "@/components/form"
import { Select } from "@/components/select"
import { Button } from "@/components/ui/button"
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog"
import { Input } from "@/components/ui/input"
import { Label } from "@/components/ui/label"
import { client, isAdmin, queryClient, send, sessionQuery, tokensQuery, type Token } from "@/lib/api"
import { ago } from "@/lib/format"

const DAY = 86_400_000

export function TokensPage() {
  const { data: session } = useQuery(sessionQuery)
  const admin = isAdmin(session)
  const tokens = useQuery({ ...tokensQuery, enabled: admin })
  const [creating, setCreating] = useState(false)
  const [deleting, setDeleting] = useState<Token>()
  if (!admin) return <p>Only admins and owners can manage API tokens.</p>
  if (tokens.isPending) return null
  // If only a refresh failed, keep showing what we have: an open dialog may hold a secret or unsaved text.
  if (!tokens.data) return <p role="alert">{tokens.error?.message}</p>

  return (
    <div className="max-w-3xl">
      <div className="mb-2 flex items-center justify-between gap-4">
        <h1 className="headline text-4xl">API tokens</h1>
        <Button onClick={() => setCreating(true)}>Create token</Button>
      </div>
      <p className="mb-6 max-w-prose text-pretty text-muted-foreground">
        Let a script or build server use ShipBeta without anyone's password. See the{" "}
        <a href="/api/docs" target="_blank" rel="noreferrer" className="font-medium underline decoration-primary decoration-2 underline-offset-4">
          API reference
        </a>
        .
      </p>
      {tokens.data.length === 0 ? (
        <p className="rounded-lg border-2 border-dashed border-input/50 px-6 py-10 text-muted-foreground">No tokens yet. Create one for each place that uploads builds, so you can delete it on its own.</p>
      ) : (
        <ul className="divide-y frame">
          {tokens.data.map((t) => {
            const expired = t.expiresAt && new Date(t.expiresAt).getTime() < Date.now()
            return (
              <li key={t.id} className="flex items-center gap-4 p-4">
                <div className="min-w-0 flex-1 text-sm">
                  <p className="truncate text-base font-semibold">{t.name}</p>
                  <p className="text-muted-foreground">
                    {t.role === "developer" ? "Can upload and share" : "Can only read"}
                    {t.createdBy && `, created by ${t.createdBy}`}
                  </p>
                  <p className={expired ? "text-destructive" : "text-muted-foreground"}>
                    {t.lastUsedAt ? `Last used ${ago(t.lastUsedAt)}` : "Never used"}
                    {t.expiresAt && `, ${expired ? "expired" : "expires"} ${ago(t.expiresAt)}`}
                  </p>
                </div>
                <Button variant="outline" aria-label={`Delete token ${t.name}`} onClick={() => setDeleting(t)}>
                  Delete
                </Button>
              </li>
            )
          })}
        </ul>
      )}
      {creating && <CreateDialog onClose={() => setCreating(false)} />}
      {deleting && (
        <Confirm
          title={`Delete ${deleting.name}?`}
          action="Delete token"
          onClose={() => setDeleting(undefined)}
          onConfirm={async () => {
            await send(client.DELETE("/api/v1/tokens/{id}", { params: { path: { id: deleting.id } } }))
            await queryClient.invalidateQueries({ queryKey: ["tokens"] })
          }}
        >
          Anything that uses this token stops working right away. This can't be undone.
        </Confirm>
      )}
    </div>
  )
}

function CreateDialog({ onClose }: { onClose: () => void }) {
  const id = useId()
  const create = useMutation({
    mutationFn: (v: Record<string, string>) =>
      send(
        client.POST("/api/v1/tokens", {
          body: {
            name: v.name!,
            role: v.role as Token["role"],
            expiresAt: v.days ? new Date(Date.now() + Number(v.days) * DAY).toISOString() : undefined,
          },
        }),
      ),
    onSuccess: () => void queryClient.invalidateQueries({ queryKey: ["tokens"] }),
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
              <DialogTitle className="text-xl font-semibold">Token created</DialogTitle>
              <DialogDescription>Copy it now and keep it somewhere safe, such as your build server's secrets. It won't be shown again.</DialogDescription>
            </DialogHeader>
            <div className="flex min-w-0 gap-2">
              <Input readOnly aria-label="Token" value={create.data.secret} onFocus={(e) => e.target.select()} className="min-w-0" />
              <CopyButton text={create.data.secret ?? ""} label="Copy token" />
            </div>
            <DialogFooter className="-mx-6 -mb-6 px-6">
              <Button variant="outline" onClick={onClose}>
                Done
              </Button>
            </DialogFooter>
          </>
        ) : (
          <form onSubmit={submit} className="grid gap-5">
            <DialogHeader>
              <DialogTitle className="text-xl font-semibold">Create token</DialogTitle>
              <DialogDescription>Tokens can't manage your team or other tokens.</DialogDescription>
            </DialogHeader>
            <Field label="Name" name="name" required maxLength={100} autoComplete="off" placeholder="GitHub Actions" hint="Where you'll use it." />
            <div className="grid gap-1.5">
              <Label htmlFor={`${id}-role`}>What it can do</Label>
              <Select id={`${id}-role`} name="role" defaultValue="developer">
                <option value="developer">Upload builds and share links</option>
                <option value="viewer">Only read</option>
              </Select>
            </div>
            <div className="grid gap-1.5">
              <Label htmlFor={`${id}-days`}>Expires</Label>
              <Select id={`${id}-days`} name="days" defaultValue="365">
                <option value="30">In 30 days</option>
                <option value="90">In 90 days</option>
                <option value="365">In a year</option>
                <option value="">Never</option>
              </Select>
            </div>
            <FormError error={create.error} />
            <DialogFooter className="-mx-6 -mb-6 px-6">
              <Button type="button" variant="outline" onClick={onClose}>
                Cancel
              </Button>
              <Button type="submit" disabled={create.isPending}>
                Create token
              </Button>
            </DialogFooter>
          </form>
        )}
      </DialogContent>
    </Dialog>
  )
}
