import { NavLink } from 'react-router'
import { cx } from '../../lib/cx'

const TABS = [
  { to: '/ideas', label: 'Find ideas' },
  { to: '/ideas/reasons', label: 'My reasons' },
]

/** The two halves of Ideas: what the rules find, and why the user holds or wants something. */
export function IdeasTabs() {
  return (
    <nav aria-label="Ideas" className="mb-6 inline-flex rounded-lg border border-border bg-surface-2 p-0.5">
      {TABS.map((t) => (
        <NavLink
          key={t.to}
          to={t.to}
          end
          className={({ isActive }) =>
            cx('inline-flex min-h-11 items-center rounded-md px-4 text-[13.5px] font-medium transition-colors duration-150',
              isActive ? 'bg-surface text-text shadow-[0_1px_2px_rgb(0_0_0/0.08)]' : 'text-muted hover:text-text')
          }
        >
          {t.label}
        </NavLink>
      ))}
    </nav>
  )
}
