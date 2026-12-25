import { useMutation, useQuery } from "@tanstack/react-query"
import { useNavigate } from "@tanstack/react-router"
import { useState, type FormEvent, type ReactNode } from "react"
import { Logo } from "@/components/brand"
import { Field, FormError, formValues } from "@/components/form"
import { Button } from "@/components/ui/button"
import { client, queryClient, send, type Session } from "@/lib/api"
import { roleCan } from "@/lib/format"

function Welcome({ title, intro, children }: { title: string; intro: string; children: ReactNode }) {
  return (
    <div className="grid min-h-svh lg:grid-cols-[minmax(0,1fr)_minmax(0,1.1fr)]">
      <main className="mx-auto grid w-full max-w-md content-center gap-8 px-5 py-12">
        <div>
          <p className="version mb-8 flex items-center gap-2.5 text-2xl">
            <Logo className="size-9" /> ShipBeta
          </p>
          <h1 className="headline text-5xl text-balance">{title}</h1>
          <p className="mt-3 text-pretty text-muted-foreground">{intro}</p>
        </div>
        {children}
      </main>
      <div className="hidden place-items-center overflow-hidden bg-brand lg:grid">
        <img src="/depot.svg" alt="" className="w-[118%] max-w-none" />
      </div>
    </div>
  )
}

const signedIn = (session: Session) => {
  // Nothing from a previous account may remain. The session itself is replaced rather
  // than removed, because the page on screen is watching it.
  queryClient.removeQueries({ predicate: (q) => q.queryKey[0] !== "session" })
  queryClient.setQueryData(["session"], session)
}

function ForgotPassword({ onBack }: { onBack: () => void }) {
  const request = useMutation({
    mutationFn: (v: Record<string, string>) => send(client.POST("/api/v1/password-reset", { body: { email: v.email! } })),
  })
  const submit = (e: FormEvent<HTMLFormElement>) => {
    e.preventDefault()
    request.mutate(formValues(e.currentTarget))
  }
  const back = (
    <Button type="button" variant="link" className="justify-self-start px-0" onClick={onBack}>
      Back to sign in
    </Button>
  )
  if (request.isSuccess)
    return (
      <Welcome title="Check your email" intro="If there's an account with that address, a link to choose a new password is on its way. It works for an hour.">
        {back}
      </Welcome>
    )
  return (
    <Welcome title="Forgot your password?" intro="Enter your email and we'll send you a link to choose a new one.">
      <form onSubmit={submit} className="grid gap-4">
        <Field label="Email" name="email" type="email" autoComplete="username" required autoFocus />
        <FormError error={request.error} />
        <Button type="submit" className="h-10" disabled={request.isPending}>
          Send link
        </Button>
        {back}
      </form>
    </Welcome>
  )
}

/** Opened from the email. The secret is after "#", so it never reaches the server's logs. */
export function ResetPassword({ token }: { token: string }) {
  const navigate = useNavigate()
  const reset = useMutation({
    mutationFn: (v: Record<string, string>) => send(client.PUT("/api/v1/password-reset", { body: { token, password: v.password! } })),
    onSuccess: () => queryClient.invalidateQueries({ queryKey: ["session"] }), // signed out everywhere, so here too
  })
  const submit = (e: FormEvent<HTMLFormElement>) => {
    e.preventDefault()
    reset.mutate(formValues(e.currentTarget))
  }
  if (reset.isSuccess)
    return (
      <Welcome title="Password changed" intro="You're signed out everywhere. Sign in with your new password.">
        <Button className="h-10 justify-self-start" onClick={() => navigate({ to: "/", replace: true })}>
          Sign in
        </Button>
      </Welcome>
    )
  return (
    <Welcome title="Choose a new password" intro="You'll be signed out on every device.">
      <form onSubmit={submit} className="grid gap-4">
        <Field label="New password" name="password" type="password" autoComplete="new-password" minLength={10} maxLength={200} required autoFocus hint="At least 10 characters." />
        <FormError error={reset.error} />
        <Button type="submit" className="h-10" disabled={reset.isPending}>
          Change password
        </Button>
      </form>
    </Welcome>
  )
}

export function SignIn({ canEmail }: { canEmail: boolean }) {
  const [forgot, setForgot] = useState(false)
  const signIn = useMutation({
    mutationFn: (v: Record<string, string>) => send(client.POST("/api/v1/session", { body: { email: v.email!, password: v.password! } })),
    onSuccess: signedIn,
  })
  const submit = (e: FormEvent<HTMLFormElement>) => {
    e.preventDefault()
    signIn.mutate(formValues(e.currentTarget))
  }
  if (forgot) return <ForgotPassword onBack={() => setForgot(false)} />
  return (
    <Welcome title="Sign in" intro="Upload builds and share them with your testers.">
      <form onSubmit={submit} className="grid gap-4">
        <Field label="Email" name="email" type="email" autoComplete="username" required autoFocus />
        <Field label="Password" name="password" type="password" autoComplete="current-password" required />
        <FormError error={signIn.error} />
        <Button type="submit" className="h-10" disabled={signIn.isPending}>
          Sign in
        </Button>
        {canEmail && (
          <Button type="button" variant="link" className="justify-self-start px-0" onClick={() => setForgot(true)}>
            Forgot your password?
          </Button>
        )}
      </form>
    </Welcome>
  )
}

export function Setup() {
  const setup = useMutation({
    mutationFn: (v: Record<string, string>) =>
      send(client.POST("/api/v1/setup", { body: { code: v.code!, organization: v.organization!, name: v.name!, email: v.email!, password: v.password! } })),
    onSuccess: signedIn,
  })
  const submit = (e: FormEvent<HTMLFormElement>) => {
    e.preventDefault()
    setup.mutate(formValues(e.currentTarget))
  }
  return (
    <Welcome title="Set up ShipBeta" intro="Create the owner account for this server. You only do this once.">
      <form onSubmit={submit} className="grid gap-4">
        <Field
          label="Setup code"
          name="code"
          type="password"
          autoComplete="off"
          required
          autoFocus
          hint={
            <>
              The setup script printed it at the end. It's also <code className="font-medium break-all text-foreground">SHIPBETA_ADMIN_TOKEN</code> in the <code className="font-medium text-foreground">.env</code> file on your server.
            </>
          }
        />
        <Field label="Team or company name" name="organization" autoComplete="organization" maxLength={100} required />
        <Field label="Your name" name="name" autoComplete="name" maxLength={100} required />
        <Field label="Email" name="email" type="email" autoComplete="username" required />
        <Field label="Password" name="password" type="password" autoComplete="new-password" minLength={10} maxLength={200} required hint="At least 10 characters." />
        <FormError error={setup.error} />
        <Button type="submit" className="h-10" disabled={setup.isPending}>
          Create account
        </Button>
      </form>
    </Welcome>
  )
}

/** Opens an invite link. The secret is after "#", so it never reaches the server's logs. */
export function Join({ token, signedInAs }: { token: string; signedInAs?: string }) {
  const navigate = useNavigate()
  const invite = useQuery({
    queryKey: ["join", token],
    queryFn: () => send(client.POST("/api/v1/join/look", { body: { token } })),
    retry: false,
    staleTime: Infinity,
  })
  const join = useMutation({
    mutationFn: (v: Record<string, string>) => send(client.POST("/api/v1/join", { body: { token, name: v.name!, email: v.email!, password: v.password! } })),
    onSuccess: async (session) => {
      await navigate({ to: "/", replace: true })
      signedIn(session)
    },
  })
  const submit = (e: FormEvent<HTMLFormElement>) => {
    e.preventDefault()
    join.mutate(formValues(e.currentTarget))
  }
  if (signedInAs)
    return (
      <Welcome title="You're already signed in" intro={`You're signed in as ${signedInAs}. To use this invite with another account, sign out first, then open the link again.`}>
        <Button className="h-10 justify-self-start" onClick={() => navigate({ to: "/" })}>
          Go to your apps
        </Button>
      </Welcome>
    )
  if (invite.isPending) return null
  if (invite.error)
    return (
      <Welcome title="This invite doesn't work" intro={invite.error.message}>
        <Button className="h-10 justify-self-start" variant="outline" onClick={() => navigate({ to: "/" })}>
          Sign in instead
        </Button>
      </Welcome>
    )
  return (
    <Welcome title={`Join ${invite.data.organization}`} intro={`You're invited as ${invite.data.role === "admin" ? "an admin" : `a ${invite.data.role}`}, so you can ${roleCan[invite.data.role]}`}>
      <form onSubmit={submit} className="grid gap-4">
        <Field label="Your name" name="name" autoComplete="name" maxLength={100} required autoFocus />
        <Field label="Email" name="email" type="email" autoComplete="username" required hint="You'll sign in with this." />
        <Field label="Password" name="password" type="password" autoComplete="new-password" minLength={10} maxLength={200} required hint="At least 10 characters. If you already have an account here, use its password." />
        <FormError error={join.error} />
        <Button type="submit" className="h-10" disabled={join.isPending}>
          Join
        </Button>
      </form>
    </Welcome>
  )
}
