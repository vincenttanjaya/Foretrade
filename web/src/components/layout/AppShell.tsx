import { Component, Fragment, Suspense, useEffect, useRef, useState, type ReactNode } from 'react'
import { createPortal } from 'react-dom'
import { Link, Outlet, useLocation } from 'react-router'
import { useAuth } from '../../lib/auth'
import { cx } from '../../lib/cx'
import { fmtUsd } from '../../lib/format'
import { usePortfolio } from '../../lib/portfolio'
import { useTheme } from '../../lib/theme'
import { Button } from '../ui/Button'
import { EmptyState } from '../ui/EmptyState'
import { IconAccount, IconAgent, IconAlert, IconLogout, IconMoon, IconMore, IconSun, IconX } from '../ui/icons'
import { LogoMark } from '../ui/Logo'
import { PriceChange } from '../ui/PriceChange'
import { Skeleton } from '../ui/Spinner'
import { OldPrices, PullToRefresh, useVisits } from './freshness'
import { NAV, navItem, TABS, type NavItem } from './nav'
import { NotificationsBell } from './NotificationsBell'

/** Rail (bottom tab bar under 768px) + top bar + scrolling content. Pages set their own max-width. nav.ts lists the pages. */
export function AppShell() {
  const { pathname } = useLocation()
  const main = useRef<HTMLElement>(null)
  const current = navItem(pathname)
  const { visit, refresh } = useVisits(pathname)

  useEffect(() => {
    main.current?.scrollTo(0, 0)
    document.title = current ? `${current.title} · Foretrade` : 'Foretrade'
    return () => {
      document.title = 'Foretrade'
    }
  }, [pathname, current])

  return (
    <div className="flex h-dvh bg-bg pr-[env(safe-area-inset-right)] pl-[env(safe-area-inset-left)] text-text print:block print:h-auto">
      <a
        href="#main"
        className="sr-only z-50 rounded-md bg-ink px-3 py-2 text-sm text-ink-fg focus:not-sr-only focus:fixed focus:top-3 focus:left-3"
      >
        Skip to content
      </a>

      <aside className="hidden w-[76px] shrink-0 flex-col items-center overflow-y-auto border-r border-border bg-surface md:flex print:hidden">
        <Link to="/today" aria-label="Foretrade home" className="flex h-16 shrink-0 flex-col items-center justify-center gap-1 rounded-lg">
          <LogoMark size={32} />
          <span className="hidden font-mono text-[8.5px] font-medium tracking-[0.16em] text-muted lg:block">FORETRADE</span>
        </Link>
        <div className="mb-1.5 h-px w-8 shrink-0 bg-border" />
        <nav aria-label="Primary" className="flex shrink-0 flex-col pb-3">
          {NAV.map(({ group, items }, i) => (
            <div key={group} role="group" aria-label={group} className={cx('flex flex-col items-center', i > 0 && 'mt-2')}>
              {i > 0 && (
                <span aria-hidden="true" className="mb-0.5 font-mono text-[9px] font-medium tracking-[0.1em] text-muted uppercase">
                  {group}
                </span>
              )}
              {items.map((item) => (
                <RailLink key={item.to} item={item} active={item === current} />
              ))}
            </div>
          ))}
        </nav>
      </aside>

      <div className="flex min-w-0 flex-1 flex-col">
        <TopBar item={current} />
        {/* `relative` contains absolutely-positioned sr-only text, so it can't widen the page on mobile. */}
        <div className="relative flex min-h-0 flex-1 flex-col">
          <OldPrices onRefresh={refresh} />
          <PullToRefresh page={main} pathname={pathname} onRefresh={refresh} />
          <main id="main" ref={main} tabIndex={-1} className="relative min-h-0 flex-1 overflow-y-auto overscroll-y-contain focus:outline-none print:overflow-visible">
            <PageErrorBoundary pathname={pathname}>
              <Suspense fallback={<PageSkeleton />}>
                <Fragment key={visit}>
                  <Outlet />
                </Fragment>
              </Suspense>
            </PageErrorBoundary>
          </main>
        </div>
        <nav
          aria-label="Primary"
          className="grid grid-cols-5 border-t border-border bg-surface pb-[env(safe-area-inset-bottom)] md:hidden print:hidden"
        >
          {TABS.map((item) => {
            const active = item === current
            return (
              <Link key={item.to} to={item.to} aria-current={active ? 'page' : undefined} className={tab(active)}>
                {active && <TabMark />}
                <item.icon size={21} />
                <span className="max-w-full truncate">{item.label}</span>
              </Link>
            )
          })}
          <MoreSheet current={current} />
        </nav>
      </div>
    </div>
  )
}

function RailLink({ item, active }: { item: NavItem; active: boolean }) {
  return (
    <Link to={item.to} aria-current={active ? 'page' : undefined} className="group relative flex w-[72px] flex-col items-center gap-0.5 rounded-xl py-1">
      {active && <span className="absolute top-1/2 -left-0.5 h-6 w-[3px] -translate-y-1/2 rounded-r-full bg-accent" />}
      <span
        className={cx(
          'grid h-6 w-10 place-items-center rounded-lg transition-colors duration-150',
          active ? 'bg-accent-soft text-accent-ink' : 'text-muted group-hover:bg-surface-2 group-hover:text-text',
        )}
      >
        <item.icon size={18} />
      </span>
      <span className={cx('text-[11px] leading-tight transition-colors', active ? 'font-semibold text-text' : 'text-muted group-hover:text-text')}>
        {item.label}
      </span>
    </Link>
  )
}

const tab = (active: boolean) =>
  cx(
    'relative flex min-h-14 min-w-0 flex-col items-center justify-center gap-0.5 text-[11px] leading-tight transition-colors',
    active ? 'font-semibold text-accent-ink' : 'text-muted',
  )
const TabMark = () => <span className="absolute top-0 h-[2px] w-9 rounded-b-full bg-accent" />

/**
 * The bar's last tab: a sheet with every page, grouped as in the rail, so nothing is more than two taps away. A native
 * modal dialog: focus stays inside, Escape closes it, and focus returns to the tab. Its links mount only while it is open.
 */
function MoreSheet({ current }: { current?: NavItem }) {
  const dialog = useRef<HTMLDialogElement>(null)
  const [open, setOpen] = useState(false)
  const active = !!current && !TABS.includes(current) // the page in view is one of the sheet's own
  const close = () => dialog.current?.close()
  return (
    <>
      <button
        type="button"
        aria-haspopup="dialog"
        aria-expanded={open}
        aria-label={active ? `More, now on ${current.label}` : 'More'}
        onClick={() => {
          setOpen(true)
          dialog.current?.showModal()
        }}
        className={tab(active)}
      >
        {active && <TabMark />}
        <IconMore size={21} />
        <span>More</span>
      </button>
      {/* On the body: inside the bar it would vanish, and still hold the page, when a turned phone is wide enough for the rail. */}
      {createPortal(
        <dialog
          ref={dialog}
          aria-labelledby="more-title"
          onClose={() => setOpen(false)}
          onClick={(e) => e.target === e.currentTarget && close()} // the backdrop
          className="mx-auto mt-auto mb-0 max-h-[88dvh] w-full max-w-lg animate-fade-up overflow-y-auto overscroll-contain rounded-t-2xl border border-b-0 border-border bg-surface text-text backdrop:bg-[rgb(15_27_45/0.45)]"
        >
          {open && (
            <div className="px-4 pt-2 pb-[calc(1rem+env(safe-area-inset-bottom))]">
              <div className="flex items-center justify-between">
                <h2 id="more-title" className="font-display text-[19px] font-medium">
                  All pages
                </h2>
                <button type="button" onClick={close} aria-label="Close" className="-mr-2 grid size-11 place-items-center rounded-full text-muted">
                  <IconX size={18} />
                </button>
              </div>
              <nav aria-label="All pages">
                {NAV.map(({ group, items }, i) => (
                  <div key={group} role="group" aria-label={group}>
                    {i > 0 && (
                      <div aria-hidden="true" className="label mt-3 mb-1.5">
                        {group}
                      </div>
                    )}
                    <div className="grid grid-cols-3 gap-2">
                      {items.map((item) => (
                        <Link
                          key={item.to}
                          to={item.to}
                          onClick={close}
                          aria-current={item === current ? 'page' : undefined}
                          className={cx(
                            'flex min-h-[60px] min-w-0 flex-col items-center justify-center gap-1.5 rounded-xl border px-1 text-[12.5px] leading-tight',
                            item === current ? 'border-accent/45 bg-accent-soft font-semibold text-accent-ink' : 'border-border text-text',
                          )}
                        >
                          <item.icon size={19} />
                          <span className="max-w-full truncate">{item.label}</span>
                        </Link>
                      ))}
                    </div>
                  </div>
                ))}
              </nav>
            </div>
          )}
        </dialog>,
        document.body,
      )}
    </>
  )
}

/** In-shell placeholder while a route's code chunk loads. */
function PageSkeleton() {
  return (
    <div role="status" aria-label="Loading page" className="mx-auto max-w-6xl px-4 pt-5 pb-8 md:px-8 md:py-10">
      <Skeleton className="h-3 w-28" />
      <Skeleton className="mt-4 h-10 w-80 max-w-full" />
      <Skeleton className="mt-3 h-4 w-[28rem] max-w-full" />
      <Skeleton className="mt-10 h-72 w-full rounded-[14px]" />
    </div>
  )
}

/**
 * Keeps the shell up when a page throws while rendering or its code chunk fails to load. Not keyed by
 * pathname (that would remount pages on /chat/:id or /trade/:symbol changes); a navigation clears it instead.
 */
class PageErrorBoundary extends Component<{ pathname: string; children: ReactNode }, { failed: boolean }> {
  state = { failed: false }
  static getDerivedStateFromError() {
    return { failed: true }
  }
  componentDidUpdate(prev: { pathname: string }) {
    if (this.state.failed && prev.pathname !== this.props.pathname) this.setState({ failed: false })
  }
  render() {
    if (!this.state.failed) return this.props.children
    return (
      <div className="mx-auto max-w-xl px-4 py-20">
        <EmptyState
          icon={<IconAlert size={20} />}
          title="This page failed to load."
          description="The app may have been updated since you opened it. Reloading usually fixes it."
          action={<Button onClick={() => location.reload()}>Reload</Button>}
        />
      </div>
    )
  }
}

function TopBar({ item }: { item?: NavItem }) {
  const { credits } = useAuth()
  const left = credits ? Math.max(0, credits.limit - credits.used) : null
  const low = credits != null && left != null && left < credits.limit * 0.1

  return (
    <header className="flex h-14 shrink-0 items-center gap-3 border-b border-border bg-bg/85 px-4 backdrop-blur-md md:px-6 print:hidden">
      {/* A partner is one tap away: on a phone the agent stands here, on every page. */}
      <Link
        to="/"
        aria-label="Ask the agent"
        aria-current={item?.to === '/' ? 'page' : undefined}
        className={cx('grid size-9 place-items-center rounded-full bg-accent-soft text-accent-ink md:hidden', finger)}
      >
        <IconAgent size={20} />
      </Link>
      <div className="hidden min-w-0 items-center gap-2.5 sm:flex">
        <span className="label hidden lg:inline">Foretrade</span>
        {item && (
          <>
            <span aria-hidden="true" className="hidden text-border lg:inline">
              /
            </span>
            <span className="truncate text-[15px] font-medium text-text">{item.title}</span>
          </>
        )}
      </div>

      <div className="ml-auto flex items-center gap-2 sm:gap-2.5">
        {item?.money === 'real' && (
          <span
            className="inline-flex h-6 items-center rounded-md border border-border bg-surface px-2 font-mono text-[10px] font-semibold tracking-[0.14em] text-text"
            title="Your real trades. Foretrade can read them and can never trade them."
          >
            REAL<span className="hidden whitespace-pre sm:inline"> · READ ONLY</span>
          </span>
        )}
        {item?.money === 'practice' && (
          <span
            className="inline-flex h-6 items-center rounded-md border border-dashed border-muted/60 bg-surface-2 px-2 font-mono text-[10px] font-semibold tracking-[0.14em] text-text"
            title="Past prices and practice money. It touches neither your paper account nor a real one."
          >
            PRACTICE<span className="hidden whitespace-pre sm:inline"> · PAST PRICES</span>
          </span>
        )}
        {!item?.money && <PaperMoney />}

        <div className="group relative hidden sm:block">
          <span
            tabIndex={0}
            aria-describedby="credits-tip"
            className="inline-flex h-8 items-center gap-1.5 rounded-full border border-border bg-surface px-3 font-mono text-[12.5px] text-text tabular-nums"
          >
            <span aria-hidden="true" className={cx('size-1.5 rounded-full', low ? 'bg-down' : 'bg-accent')} />
            {left ?? '—'} <span className="text-muted">cr</span>
          </span>
          <span
            id="credits-tip"
            role="tooltip"
            className="pointer-events-none absolute top-full right-0 z-30 mt-2 w-max rounded-md bg-ink px-2.5 py-1.5 text-xs text-ink-fg opacity-0 shadow-lg transition-opacity duration-150 group-focus-within:opacity-100 group-hover:opacity-100"
          >
            Daily AI credits, resets 00:00 UTC
          </span>
        </div>

        <NotificationsBell />
        <ThemeToggle className="hidden sm:grid" />
        <UserMenu creditsLeft={left} />
      </div>
    </header>
  )
}

/** The badge and the balance of the paper account. */
function PaperMoney() {
  const { portfolio } = usePortfolio()
  return (
    <>
      <span
        className="inline-flex h-6 items-center gap-1.5 rounded-md border border-accent/35 bg-accent-soft px-2 font-mono text-[10px] font-semibold tracking-[0.14em] text-accent-ink"
        title="Simulated fills only. Nothing executes on a real venue."
      >
        <span aria-hidden="true" className="size-1.5 rounded-full bg-accent" />
        PAPER<span className="hidden sm:inline"> TRADING</span>
      </span>

      <Link
        to="/account"
        className={cx('inline-flex h-8 items-center gap-2 rounded-full border border-border bg-surface px-3 font-mono text-[12.5px] tabular-nums transition-colors hover:border-muted/45 hover:bg-surface-2', finger)}
      >
        <span className="sr-only">Paper equity</span>
        {portfolio ? (
          <>
            <span className="font-medium text-text">{fmtUsd(portfolio.equity)}</span>
            <span className="hidden sm:inline">
              <PriceChange value={portfolio.totalPnlPct} className="text-[11.5px]" />
            </span>
          </>
        ) : (
          <Skeleton className="h-3 w-20" />
        )}
      </Link>
    </>
  )
}

/** Widens a small round control of the top bar to a finger's size, without moving its neighbours. */
const finger = 'relative after:absolute after:-inset-x-1 after:-inset-y-1.5'

export function ThemeToggle({ className }: { className?: string }) {
  const { theme, toggle } = useTheme()
  const next = theme === 'dark' ? 'light' : 'dark'
  return (
    <button
      type="button"
      onClick={toggle}
      aria-label={`Switch to ${next} theme`}
      title={`Switch to ${next} theme`}
      className={cx(
        'size-8 place-items-center rounded-full text-muted transition-colors hover:bg-surface-2 hover:text-text',
        className ?? 'grid',
      )}
    >
      {theme === 'dark' ? <IconSun size={17} /> : <IconMoon size={17} />}
    </button>
  )
}

function UserMenu({ creditsLeft }: { creditsLeft: number | null }) {
  const { user, credits, logout } = useAuth()
  const { theme, toggle } = useTheme()
  const menu = useRef<HTMLDivElement>(null)
  const close = () => menu.current?.hidePopover()
  const initials = (user?.name || user?.email || '?')
    .split(/[\s@.]+/)
    .slice(0, 2)
    .map((w) => w.charAt(0).toUpperCase())
    .join('')

  return (
    <>
      <button
        type="button"
        popoverTarget="user-menu"
        aria-label="Account menu"
        className={cx('grid size-8 place-items-center rounded-full bg-ink text-[11.5px] font-semibold tracking-wide text-ink-fg transition-transform hover:scale-105', finger)}
      >
        {initials}
      </button>
      {/* Native popover: light-dismiss and Escape come free; it always sits under the top-right corner. */}
      <div
        id="user-menu"
        ref={menu}
        popover="auto"
        className="card fixed inset-auto top-[60px] right-3 m-0 w-72 animate-fade-up p-1.5 text-text shadow-[0_16px_40px_-16px_rgb(15_27_45/0.35)]"
      >
        <div className="px-3 pt-2.5 pb-3">
          <div className="truncate text-sm font-semibold">{user?.name}</div>
          <div className="truncate text-[13px] text-muted">{user?.email}</div>
        </div>
        {credits && (
          <div className="mx-1.5 mb-1.5 rounded-lg bg-surface-2 px-3 py-2.5">
            <div className="flex items-baseline justify-between">
              <span className="label">AI credits · daily</span>
              <span className="font-mono text-xs tabular-nums">
                {creditsLeft} / {credits.limit}
              </span>
            </div>
            <div className="mt-2 h-1 overflow-hidden rounded-full bg-border">
              <div className="h-full rounded-full bg-accent" style={{ width: `${credits.limit > 0 ? ((creditsLeft ?? 0) / credits.limit) * 100 : 0}%` }} />
            </div>
            <div className="mt-1.5 text-[11.5px] text-muted">Resets 00:00 UTC</div>
          </div>
        )}
        <div className="h-px bg-border" />
        <div className="flex flex-col py-1">
          <Link to="/account" onClick={close} className={menuItem}>
            <IconAccount size={16} /> Paper account
          </Link>
          <button type="button" onClick={toggle} className={cx(menuItem, 'sm:hidden')}>
            {theme === 'dark' ? <IconSun size={16} /> : <IconMoon size={16} />}
            {theme === 'dark' ? 'Light theme' : 'Dark theme'}
          </button>
          <button
            type="button"
            onClick={() => {
              close()
              void logout()
            }}
            className={menuItem}
          >
            <IconLogout size={16} /> Log out
          </button>
        </div>
      </div>
    </>
  )
}

const menuItem =
  'flex h-9 pointer-coarse:h-11 w-full items-center gap-2.5 rounded-lg px-3 text-left text-[13.5px] text-text transition-colors hover:bg-surface-2'

/** Serif page headline with optional micro-label, subtitle and actions. */
export function PageHeader({
  title,
  subtitle,
  actions,
  label,
}: {
  title: ReactNode
  subtitle?: ReactNode
  actions?: ReactNode
  label?: ReactNode
}) {
  return (
    <header className="mb-5 flex flex-wrap items-end justify-between gap-x-6 gap-y-4 md:mb-8">
      <div className="max-w-3xl min-w-0">
        {label && <div className="label mb-1.5 md:mb-2.5">{label}</div>}
        <h1 className="font-display text-[32px] leading-[1.08] font-medium tracking-[-0.015em] text-balance text-text md:text-[40px]">
          {title}
        </h1>
        {subtitle && <p className="mt-2 text-sm leading-normal text-pretty text-muted md:mt-2.5 md:text-[15px] md:leading-relaxed">{subtitle}</p>}
      </div>
      {actions && <div className="flex flex-wrap items-center gap-2">{actions}</div>}
    </header>
  )
}
