import { useMutation, useQuery } from "@tanstack/react-query"
import type { FormEvent } from "react"
import { toast } from "sonner"
import { Field, FormError, formValues } from "@/components/form"
import { Button } from "@/components/ui/button"
import { client, send, sessionQuery } from "@/lib/api"

export function AccountPage() {
  const { data: session } = useQuery(sessionQuery)
  const change = useMutation({
    mutationFn: (v: Record<string, string>) => send(client.PUT("/api/v1/me/password", { body: { current: v.current!, new: v.new! } })),
  })
  const submit = (e: FormEvent<HTMLFormElement>) => {
    e.preventDefault()
    const form = e.currentTarget
    change.mutate(formValues(form), {
      onSuccess: () => {
        form.reset()
        toast.success("Password changed")
      },
    })
  }
  return (
    <div className="max-w-md">
      <h1 className="headline text-4xl">Account</h1>
      <p className="mt-1 text-muted-foreground">
        {session?.user?.name}, {session?.user?.email}
      </p>
      <form onSubmit={submit} className="mt-8 grid gap-4">
        <h2 className="font-semibold">Change password</h2>
        <input type="hidden" autoComplete="username" value={session?.user?.email ?? ""} readOnly />
        <Field label="Current password" name="current" type="password" autoComplete="current-password" required />
        <Field label="New password" name="new" type="password" autoComplete="new-password" minLength={10} maxLength={200} required hint="At least 10 characters. You stay signed in here and are signed out everywhere else." />
        <FormError error={change.error} />
        <Button type="submit" className="justify-self-start" disabled={change.isPending}>
          Change password
        </Button>
      </form>
    </div>
  )
}
