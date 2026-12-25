import { useQuery } from "@tanstack/react-query"
import { Link, Outlet, useLocation } from "@tanstack/react-router"
import { ChevronDownIcon } from "lucide-react"
import { toast } from "sonner"
import { Logo } from "@/components/flags"
import { Button } from "@/components/ui/button"
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuLabel, DropdownMenuSeparator, DropdownMenuTrigger } from "@/components/ui/dropdown-menu"
import { UploadProvider } from "@/components/uploads"
import { canEdit, client, isAdmin, send, sessionQuery } from "@/lib/api"
import { Join, ResetPassword, Setup, SignIn } from "./welcome"

/** Shows the dashboard to signed-in people and the right form to everyone else. */
export function Layout() {
  const session = useQuery(sessionQuery)
  const { pathname, hash } = useLocation()
  if (session.isPending) return null
  if (session.error && !session.data)
    return (
      <main className="mx-auto grid min-h-svh max-w-md content-center gap-4 px-5">
        <h1 className="version text-2xl">ShipBeta didn't load</h1>
        <p className="text-muted-foreground">{session.error.message}</p>
        <Button className="justify-self-start" onClick={() => session.refetch()}>
          Try again
        </Button>
      </main>
    )
  if (pathname === "/join") return <Join key={hash} token={hash} signedInAs={session.data.user?.email} />
  if (pathname === "/reset") return <ResetPassword key={hash} token={hash} />
  if (session.data.setupNeeded) return <Setup />
  if (!session.data.user) return <SignIn canEmail={session.data.canEmail} />
  const { user, organization } = session.data

  const signOut = async () => {
    try {
      await send(client.DELETE("/api/v1/session"))
      window.location.assign("/") // reloading also clears everything from memory
    } catch (e) {
      toast.error((e as Error).message)
    }
  }

  return (
    <UploadProvider>
      <a href="#main" className="sr-only focus:not-sr-only focus:fixed focus:top-2 focus:left-2 focus:z-50 focus:rounded-md focus:bg-primary focus:px-3 focus:py-2 focus:text-primary-foreground">
        Skip to content
      </a>
      <header className="border-b bg-card">
        <div className="mx-auto flex h-14 max-w-5xl items-center justify-between gap-4 px-5">
          <Link to="/" className="flex min-w-0 items-center gap-2.5 rounded-md font-semibold outline-none focus-visible:ring-3 focus-visible:ring-ring/50">
            <Logo className="shrink-0" />
            <span className="truncate">{organization}</span>
          </Link>
          <DropdownMenu>
            <DropdownMenuTrigger asChild>
              <Button variant="ghost" className="min-w-0">
                <span className="truncate">{user.name}</span>
                <ChevronDownIcon />
              </Button>
            </DropdownMenuTrigger>
            <DropdownMenuContent align="end" className="min-w-52">
              <DropdownMenuLabel className="truncate font-normal text-muted-foreground">{user.email}</DropdownMenuLabel>
              <DropdownMenuSeparator />
              <DropdownMenuItem asChild>
                <Link to="/account">Account</Link>
              </DropdownMenuItem>
              {isAdmin(session.data) && (
                <DropdownMenuItem asChild>
                  <Link to="/tokens">API tokens</Link>
                </DropdownMenuItem>
              )}
              <DropdownMenuItem asChild>
                <a href="/api/docs" target="_blank" rel="noreferrer">
                  API reference
                </a>
              </DropdownMenuItem>
              <DropdownMenuItem asChild>
                <a href={session.data.sourceUrl} target="_blank" rel="noreferrer">
                  Source code
                </a>
              </DropdownMenuItem>
              <DropdownMenuLabel className="font-normal text-muted-foreground">ShipBeta {session.data.version}</DropdownMenuLabel>
              <DropdownMenuSeparator />
              <DropdownMenuItem onSelect={signOut}>Sign out</DropdownMenuItem>
            </DropdownMenuContent>
          </DropdownMenu>
        </div>
        <nav aria-label="Main" className="mx-auto flex max-w-5xl gap-5 overflow-x-auto px-5 text-sm">
          {[
            { to: "/", label: "Apps", show: true, exact: false },
            { to: "/testers", label: "Testers", show: canEdit(session.data), exact: true },
            { to: "/devices", label: "Devices", show: canEdit(session.data), exact: true },
            { to: "/team", label: "Team", show: true, exact: true },
          ]
            .filter((l) => l.show)
            .map((l) => {
              const here = l.exact ? pathname === l.to : pathname === "/" || pathname.startsWith("/apps/")
              return (
                <Link
                  key={l.to}
                  to={l.to}
                  aria-current={here ? "page" : undefined}
                  className="-mb-px border-b-2 border-transparent py-2.5 font-medium text-muted-foreground outline-none hover:text-foreground focus-visible:bg-accent aria-[current=page]:border-flag-red aria-[current=page]:text-foreground"
                >
                  {l.label}
                </Link>
              )
            })}
        </nav>
      </header>
      <main id="main" className="mx-auto max-w-5xl px-5 pt-8 pb-36">
        <Outlet />
      </main>
    </UploadProvider>
  )
}
