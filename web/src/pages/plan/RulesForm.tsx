// The twelve rules: off, remind me, or stop me, with the number each takes. Nothing is on until the user turns it on.
import { useId, useMemo, useState, type FormEvent } from 'react'
import { Link } from 'react-router'
import { useToast } from '../../components/toast'
import { Button } from '../../components/ui/Button'
import { Card, CardHeader } from '../../components/ui/Card'
import { Input, Label, Select } from '../../components/ui/Input'
import { cx } from '../../lib/cx'
import { errorMessage } from '../../lib/errors'
import { isLossLimit, plan, RULE_KEYS, ruleError, RULES, ruleValue, sameRule, waits, wished, type Rule, type RuleKey, type RuleMode, type RuleSettings } from '../../lib/plan'
import { clock } from './RiskBlock'

type Draft = { mode: RuleMode | 'off'; value: string; losses: string; unit: 'pct' | 'usd' }
type Drafts = Record<RuleKey, Draft>
type Row = {
  rule: RuleKey
  next: Rule | undefined // as typed; undefined = off
  now: Rule | undefined // in force
  waiting: RuleSettings['pending'][number] | undefined
  changed: boolean // against what the user last saved
  wrong: string
  tomorrow: boolean // the change waits
}

const browserZone = () => Intl.DateTimeFormat().resolvedOptions().timeZone || 'UTC'
const zones = () => {
  const all = typeof Intl.supportedValuesOf === 'function' ? Intl.supportedValuesOf('timeZone') : []
  return all.includes('UTC') ? all : ['UTC', ...all]
}
const wishedZone = (s: RuleSettings) => s.nextTimeZone?.timeZone ?? s.timeZone

function draftsOf(s: RuleSettings): Drafts {
  return Object.fromEntries(
    RULE_KEYS.map((key) => {
      const r = wished(s, key)
      const from = r ?? s.suggested.find((x) => x.key === key)
      return [key, { mode: r?.mode ?? 'off', value: String(from?.value ?? ''), losses: String(from?.losses || 3), unit: from?.unit ?? 'pct' }]
    }),
  ) as Drafts
}

/** The rule as typed; undefined = off. An empty field is NaN, which ruleError refuses. */
function ruleOf(key: RuleKey, d: Draft): Rule | undefined {
  if (d.mode === 'off') return undefined
  const value = key === 'stopRequired' ? 0 : d.value.trim() === '' ? NaN : Number(d.value)
  return { key, mode: d.mode, value, unit: d.unit, losses: key === 'coolDown' ? Number(d.losses) : 0 }
}

const modes: { value: Draft['mode']; label: string }[] = [
  { value: 'off', label: 'Off' },
  { value: 'remind', label: 'Remind me' },
  { value: 'stop', label: 'Stop me' },
]

export function RulesForm({ settings, onSaved }: { settings: RuleSettings; onSaved: (s: RuleSettings) => void }) {
  const id = useId()
  const { toast } = useToast()
  const [drafts, setDrafts] = useState(() => draftsOf(settings))
  const [zone, setZone] = useState(() => wishedZone(settings) || browserZone())
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState('')
  const all = useMemo(zones, [])
  const set = (key: RuleKey, patch: Partial<Draft>) => {
    setError('')
    setDrafts((d) => ({ ...d, [key]: { ...d[key], ...patch } }))
  }

  const rows = RULE_KEYS.map((key): Row => {
    const next = ruleOf(key, drafts[key])
    const now = settings.rules.find((r) => r.key === key)
    const waiting = settings.pending.find((p) => p.key === key)
    const changed = !sameRule(next, wished(settings, key))
    return { rule: key, next, now, waiting, changed, wrong: next ? ruleError(next) : '', tomorrow: changed && !sameRule(next, now) && waits(now, next) }
  })
  const changed = rows.filter((r) => r.changed)
  const later = changed.filter((r) => r.tomorrow).length
  const zoneMoved = settings.timeZone !== '' && zone !== wishedZone(settings)
  const wrong = rows.some((r) => r.wrong)
  const dirty = changed.length > 0 || zoneMoved

  async function save(e: FormEvent) {
    e.preventDefault()
    if (saving || wrong || !dirty) return
    setSaving(true)
    setError('')
    try {
      const saved = await plan.saveRules(zone, rows.flatMap((r) => (r.next ? [r.next] : [])))
      setDrafts(draftsOf(saved))
      setZone(wishedZone(saved))
      onSaved(saved)
      toast(saved.pending.length > 0 ? 'Saved. What you loosened counts from tomorrow.' : 'Saved. Your rules count from now.')
    } catch (err) {
      setError(errorMessage(err, 'Your rules could not be saved. Please try again.'))
    } finally {
      setSaving(false)
    }
  }

  return (
    <form onSubmit={save} noValidate>
      <Card>
        <CardHeader label="Your limits" title="What you hold yourself to" />
        <p className="px-5 pb-4 text-[13px] leading-relaxed text-muted">
          You set them with a clear head; they speak up when it counts. <strong className="font-medium text-text">Remind me</strong> asks before you go on.{' '}
          <strong className="font-medium text-text">Stop me</strong> refuses the order. Reducing and closing always work. A loss limit you reach holds until your next day, or the next Monday, even if you win the money back. Tightening counts at once; loosening a “stop me” rule or a loss limit
          counts from tomorrow. Autopilots and copy plans only answer to the daily limit, and only as “stop me”. Stakes on predictions aren’t checked yet, but they count in the day’s result.
        </p>
        <div className="border-t border-border px-5 py-4">
          <Label htmlFor={`${id}-zone`}>Your day starts at 00:00 in</Label>
          <Select id={`${id}-zone`} value={zone} onChange={(e) => setZone(e.target.value)} className="h-11 max-w-sm">
            {(all.includes(zone) ? all : [zone, ...all]).map((z) => (
              <option key={z} value={z}>
                {z.replaceAll('_', ' ')}
              </option>
            ))}
          </Select>
          {settings.nextTimeZone && (
            <p className="mt-1.5 text-[12.5px] text-muted">
              {settings.timeZone.replaceAll('_', ' ')} until {clock(settings.nextTimeZone.at)}: a limit is on, so the day can’t move today.
            </p>
          )}
        </div>
        <ul className="divide-y divide-border border-t border-border">
          {rows.map((row) => (
            <RuleRow key={row.rule} row={row} draft={drafts[row.rule]} onChange={(patch) => set(row.rule, patch)} />
          ))}
        </ul>
        {(dirty || error) && (
          <div className="sticky bottom-0 z-10 flex flex-wrap items-center justify-between gap-3 rounded-b-[14px] border-t border-border bg-surface px-5 py-3">
            <p role="status" className={cx('text-[13px]', error || wrong ? 'text-down' : 'text-muted')}>
              {error || (wrong ? 'One of the numbers needs another look.' : saveText(changed.length - later, later, zoneMoved))}
            </p>
            <div className="ml-auto flex gap-2">
              <Button
                variant="ghost"
                size="lg"
                onClick={() => {
                  setDrafts(draftsOf(settings))
                  setZone(wishedZone(settings) || browserZone())
                  setError('')
                }}
              >
                Undo
              </Button>
              <Button type="submit" size="lg" loading={saving} disabled={wrong || !dirty}>
                Save rules
              </Button>
            </div>
          </div>
        )}
      </Card>
    </form>
  )
}

/** "2 changes count now, 1 from tomorrow." */
export function saveText(now: number, later: number, zone: boolean) {
  const n = (x: number) => `${x} ${x === 1 ? 'change' : 'changes'}`
  if (now + later === 0) return zone ? 'A new time zone for your day.' : ''
  if (later === 0) return `${n(now)} ${now === 1 ? 'counts' : 'count'} as soon as you save.`
  if (now === 0) return `${n(later)} ${later === 1 ? 'counts' : 'count'} from tomorrow.`
  return `${n(now)} ${now === 1 ? 'counts' : 'count'} now, ${later} from tomorrow.`
}

function RuleRow({ row, draft, onChange }: { row: Row; draft: Draft; onChange: (patch: Partial<Draft>) => void }) {
  const id = useId()
  const { rule: key, now, waiting, changed, wrong, tomorrow } = row
  const spec = RULES[key]
  const on = draft.mode !== 'off'
  return (
    <li className="px-5 py-4">
      <div className="flex flex-col gap-3 md:flex-row md:items-start md:justify-between md:gap-6">
        <div className="min-w-0">
          <h4 id={`${id}-name`} className="text-[15px] font-medium text-text">
            {spec.name}
          </h4>
          <p className="mt-0.5 max-w-md text-[13px] leading-snug text-muted">{spec.about}</p>
        </div>
        <div className="shrink-0 md:w-[320px]">
          <div role="group" aria-labelledby={`${id}-name`} className="grid grid-cols-3 rounded-lg border border-border bg-surface-2 p-0.5">
            {modes.map((m) => (
              <button
                key={m.value}
                type="button"
                aria-pressed={draft.mode === m.value}
                onClick={() => onChange({ mode: m.value })}
                className={cx(
                  'min-h-11 rounded-md text-[13px] font-medium whitespace-nowrap transition-colors',
                  draft.mode !== m.value ? 'text-muted hover:text-text' : m.value === 'off' ? 'bg-surface text-text shadow-[0_1px_2px_rgb(0_0_0/0.08)]' : 'bg-accent-soft text-text ring-1 ring-accent/60',
                )}
              >
                {m.label}
              </button>
            ))}
          </div>
          {on && spec.unit && (
            <div className="mt-2.5 flex flex-wrap items-center gap-2 text-[13px] text-muted">
              {spec.unit === 'at most' && <span>at most</span>}
              <div className="w-24">
                <Input
                  type="number"
                  inputMode="decimal"
                  step="any"
                  value={draft.value}
                  onChange={(e) => onChange({ value: e.target.value })}
                  aria-label={`${spec.name}, ${draft.unit === 'usd' ? 'dollars' : spec.unit === '%' ? 'percent' : spec.unit === '×' ? 'times' : spec.unit}`}
                  aria-invalid={wrong ? true : undefined}
                  aria-describedby={wrong ? `${id}-wrong` : undefined}
                  className="h-11 font-mono tabular-nums"
                />
              </div>
              {isLossLimit(key) ? (
                <div className="w-40">
                  <Select aria-label={`${spec.name} unit`} value={draft.unit} onChange={(e) => onChange({ unit: e.target.value as Draft['unit'], value: '' })} className="h-11">
                    <option value="pct">% of equity</option>
                    <option value="usd">US dollars</option>
                  </Select>
                </div>
              ) : (
                spec.unit !== 'at most' && <span>{spec.unit === '%' ? '% of equity' : spec.unit}</span>
              )}
              {key === 'coolDown' && (
                <>
                  <span>after</span>
                  <div className="w-16">
                    <Input
                      type="number"
                      inputMode="numeric"
                      value={draft.losses}
                      onChange={(e) => onChange({ losses: e.target.value })}
                      aria-label="Losing trades in a row that start the cool-down"
                      className="h-11 font-mono tabular-nums"
                    />
                  </div>
                  <span>losses in a row</span>
                </>
              )}
            </div>
          )}
          {wrong && (
            <p id={`${id}-wrong`} className="mt-1.5 text-[12.5px] text-down">
              {wrong}
            </p>
          )}
          {tomorrow && !wrong && <p className="mt-1.5 text-[12.5px] text-muted">Looser than now, so it counts from tomorrow.</p>}
          {!changed && waiting && (
            <p className="mt-1.5 text-[12.5px] text-muted">
              Until {clock(waiting.at)} the old one stands{now && key !== 'stopRequired' ? `: ${ruleValue(now)}` : ''}
              {now ? `, ${now.mode === 'stop' ? 'stop me' : 'remind me'}` : ''}.
            </p>
          )}
        </div>
      </div>
      {key === 'earnings' && on && <p className="mt-2 text-[12.5px] text-muted">Dates come from the <Link to="/calendar" className="tap text-accent-ink underline underline-offset-2">calendar</Link>. Where it has only an estimate, a date you entered or none, the check tells you to look the date up yourself.</p>}
    </li>
  )
}
