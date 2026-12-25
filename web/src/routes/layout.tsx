import { useQuery } from "@tanstack/react-query"
import { Link, Outlet, useLocation } from "@tanstack/react-router"
import { ChevronDownIcon } from "lucide-react"
import { toast } from "sonner"
import { Logo } from "@/components/brand"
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
        <h1 className="headline text-4xl">ShipBeta didn't load</h1>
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
      <header className="bg-brand text-white">
        <div className="mx-auto flex h-14 max-w-5xl items-center justify-between gap-4 px-5">
          <Link to="/" className="flex min-w-0 items-center gap-2.5 rounded-sm outline-none focus-visible:ring-3 focus-visible:ring-white/70">
            <Logo className="shrink-0" />
            <span className="version truncate text-xl">{organization}</span>
          </Link>
          <DropdownMenu>
            <DropdownMenuTrigger asChild>
              <Button variant="ghost" className="min-w-0 hover:bg-white/15 hover:text-white focus-visible:ring-white/70 aria-expanded:bg-white/15 aria-expanded:text-white dark:hover:bg-white/15">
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
        <nav aria-label="Main" className="mx-auto flex max-w-5xl gap-6 overflow-x-auto px-5">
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
                  className="border-b-4 border-transparent py-2.5 font-semibold text-white/75 outline-none hover:text-white focus-visible:bg-white/15 aria-[current=page]:border-primary aria-[current=page]:text-white"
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
