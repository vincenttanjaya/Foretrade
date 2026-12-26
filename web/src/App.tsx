import { Fragment, lazy, Suspense, useRef, type ComponentType, type ReactNode } from 'react'
import { Link, Navigate, Route, Routes, useLocation } from 'react-router'
import { AppShell } from './components/layout/AppShell'
import { Button, buttonClass } from './components/ui/Button'
import { EmptyState } from './components/ui/EmptyState'
import { FullPageLoader } from './components/ui/Spinner'
import { AssetsProvider } from './lib/assets'
import { InstrumentsProvider } from './lib/instruments'
import { useAuth } from './lib/auth'
import { PortfolioProvider } from './lib/portfolio'
import { usePush } from './lib/usePush'
import { LoginPage } from './pages/LoginPage'

// Route pages load on demand (AppShell wraps the outlet in Suspense), so charts and markdown stay out of the
// first chunk. The login page stays eager: it is the first screen for signed-out visitors.
const page = <K extends string>(load: () => Promise<Record<K, ComponentType>>, name: K) =>
  lazy(() => load().then((m) => ({ default: m[name] })))

const loadToday = () => import('./pages/today/TodayPage')
const loadAgent = () => import('./pages/agent/AgentPage')
const loadTrade = () => import('./pages/trade/TradePage')
const TodayPage = page(loadToday, 'TodayPage')
const AgentPage = page(loadAgent, 'AgentPage')
const TradePage = page(loadTrade, 'TradePage')
const NewsPage = page(() => import('./pages/news/NewsPage'), 'NewsPage')
const SignalsPage = page(() => import('./pages/signals/SignalsPage'), 'SignalsPage')
const ScreenerPage = page(() => import('./pages/screener/ScreenerPage'), 'ScreenerPage')
const AccountPage = page(() => import('./pages/account/AccountPage'), 'AccountPage')
const RulesPage = page(() => import('./pages/plan/RulesPage'), 'RulesPage')
const ForecastsPage = page(() => import('./pages/forecasts/ForecastsPage'), 'ForecastsPage')
const NewForecastPage = page(() => import('./pages/forecasts/NewForecastPage'), 'NewForecastPage')
const ForecastDetailPage = page(() => import('./pages/forecasts/ForecastDetailPage'), 'ForecastDetailPage')
const StrategiesPage = page(() => import('./pages/strategies/StrategiesPage'), 'StrategiesPage')
const StrategyDetailPage = page(() => import('./pages/strategies/StrategyDetailPage'), 'StrategyDetailPage')
const ArenaRunPage = page(() => import('./pages/arena/ArenaRunPage'), 'ArenaRunPage')
const PortfoliosPage = page(() => import('./pages/portfolios/PortfoliosPage'), 'PortfoliosPage')
const PortfolioDetailPage = page(() => import('./pages/portfolios/PortfolioDetailPage'), 'PortfolioDetailPage')
const JournalPage = page(() => import('./pages/journal/JournalPage'), 'JournalPage')
const JournalTradePage = page(() => import('./pages/journal/JournalTradePage'), 'JournalTradePage')
// It sits outside the pages' error boundary, so a chunk that can't be fetched means no question, not a broken app.
const JournalPrompt = page(() => import('./pages/journal/JournalPrompt').catch(() => ({ JournalPrompt: () => null })), 'JournalPrompt')
const PracticePage = page(() => import('./pages/practice/PracticePage'), 'PracticePage')
const HoldPage = page(() => import('./pages/hold/HoldPage'), 'HoldPage')
const RiskPage = page(() => import('./pages/risk/RiskPage'), 'RiskPage')
const IdeasPage = page(() => import('./pages/ideas/IdeasPage'), 'IdeasPage')
const IdeaPage = page(() => import('./pages/ideas/IdeaPage'), 'IdeaPage')
const BoardPage = page(() => import('./pages/board/BoardPage'), 'BoardPage')
const ReasonsPage = page(() => import('./pages/ideas/reasons/ReasonsPage'), 'ReasonsPage')
const ReasonPage = page(() => import('./pages/ideas/reasons/ReasonPage'), 'ReasonPage')
const LivePage = page(() => import('./pages/live/LivePage'), 'LivePage')
const CalendarPage = page(() => import('./pages/calendar/CalendarPage'), 'CalendarPage')
const AutomationsPage = page(() => import('./pages/automations/AutomationsPage'), 'AutomationsPage')

// The pages people open the app on start downloading at once, not after the session check answers. A failure
// surfaces when the page renders.
const opensOn = window.location.pathname.split('/')[1]
if (opensOn === 'today') loadToday().catch(() => {})
else if (opensOn === 'trade') loadTrade().catch(() => {})
else if (opensOn === '' || opensOn === 'chat') loadAgent().catch(() => {})

export function App() {
  usePush()
  return (
    <Routes>
      <Route path="/login" element={<LoginPage />} />
      <Route
        element={
          <RequireAuth>
            <PortfolioProvider>
              <InstrumentsProvider>
                <AssetsProvider>
                  <AppShell />
                  <Suspense fallback={null}><JournalPrompt /></Suspense>
                </AssetsProvider>
              </InstrumentsProvider>
            </PortfolioProvider>
          </RequireAuth>
        }
      >
        <Route index element={<AgentPage />} />
        <Route path="chat/:chatId" element={<AgentPage />} />
        <Route path="today" element={<TodayPage />} />
        <Route path="trade" element={<Navigate to="/trade/BTC" replace />} />
        <Route path="trade/:symbol" element={<TradePage />} />
        <Route path="news" element={<NewsPage />} />
        <Route path="signals" element={<SignalsPage />} />
        <Route path="screener" element={<ScreenerPage />} />
        <Route path="account" element={<AccountPage />} />
        <Route path="account/rules" element={<RulesPage />} />
        <Route path="forecasts" element={<ForecastsPage />} />
        <Route path="forecasts/new" element={<NewForecastPage />} />
        <Route path="forecasts/:id" element={<ForecastDetailPage />} />
        <Route path="strategies" element={<StrategiesPage />} />
        <Route path="strategies/arena/:id" element={<ArenaRunPage />} />
        <Route path="strategies/:id" element={<StrategyDetailPage />} />
        <Route path="portfolios" element={<PortfoliosPage />} />
        <Route path="portfolios/:id" element={<PortfolioDetailPage />} />
        <Route path="journal" element={<JournalPage />} />
        <Route path="journal/trades/:id" element={<JournalTradePage />} />
        <Route path="hold" element={<HoldPage />} />
        <Route path="risk" element={<RiskPage />} />
        <Route path="practice/:id?" element={<PracticePage />} />
        <Route path="ideas" element={<IdeasPage />} />
        <Route path="ideas/reasons" element={<ReasonsPage />} />
        <Route path="ideas/reasons/:id" element={<ReasonPage />} />
        <Route path="ideas/:symbol" element={<IdeaPage />} />
        <Route path="board" element={<BoardPage />} />
        <Route path="live" element={<LivePage />} />
        <Route path="calendar" element={<CalendarPage />} />
        <Route path="automations" element={<AutomationsPage />} />
        <Route path="*" element={<NotFound />} />
      </Route>
    </Routes>
  )
}

/**
 * Signed-out visitors go to /login and come back to where they were after signing in. The site's bare address, opened
 * signed out, is nowhere in particular: that sign-in starts the day on Today. A session that ends on "/" does come back
 * to the agent, where a half-written message waits (lib/unsent.ts).
 */
function RequireAuth({ children }: { children: ReactNode }) {
  const { user, loading, unreachable, recheck } = useAuth()
  const wasIn = useRef(false)
  if (user) wasIn.current = true
  const location = useLocation()
  if (loading) return <FullPageLoader />
  if (!user && unreachable)
    return (
      <main className="mx-auto max-w-xl px-4 py-20">
        <EmptyState
          title="Can't reach Foretrade."
          description="Your session couldn't be checked. Check your connection, then try again."
          action={<Button onClick={recheck}>Retry</Button>}
        />
      </main>
    )
  if (!user) {
    const here = location.pathname + location.search
    return <Navigate to="/login" replace state={{ from: here === '/' && !wasIn.current ? '/today' : here }} />
  }
  // A session that switches user (another tab signed in as someone else) starts the shell over: the
  // portfolio's applied revision and every page's state belong to the previous account.
  return <Fragment key={user.id}>{children}</Fragment>
}

function NotFound() {
  return (
    <div className="mx-auto max-w-xl px-4 py-20">
      <h1 className="sr-only">Page not found</h1>
      <EmptyState
        title="This page doesn't exist."
        description="The link may be old, or the item was deleted."
        action={
          <Link to="/" className={buttonClass('secondary')}>
            Back to the agent
          </Link>
        }
      />
    </div>
  )
}
