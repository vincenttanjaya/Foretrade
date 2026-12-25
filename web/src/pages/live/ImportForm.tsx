import { useId, useRef, useState } from 'react'
import { Button } from '../../components/ui/Button'
import { Label, Select } from '../../components/ui/Input'
import { useToast } from '../../components/toast'
import { errorMessage } from '../../lib/errors'
import { fmtDate, fmtPrice, fmtQty } from '../../lib/format'
import { live, type LiveAccount, type LiveImportPreview } from '../../lib/live'
import { Problem } from './Dialog'
import { zoneName } from './words'

const MAX_BYTES = 3.5 * 1024 * 1024 // the server takes 4 MiB, with the JSON around it
const HERE = -new Date().getTimezoneOffset()

/** Import a file of fills: choose it, look at what would be stored, then store it. */
export function ImportForm({ accounts, onDone }: { accounts: LiveAccount[]; onDone: () => void }) {
  const id = useId()
  const { toast } = useToast()
  const own = accounts.filter((a) => a.venue === 'import')
  const [file, setFile] = useState<{ name: string; csv: string } | null>(null)
  const [account, setAccount] = useState(own[0]?.id ?? '')
  const [offset, setOffset] = useState(0)
  const [preview, setPreview] = useState<LiveImportPreview | null>(null)
  const [busy, setBusy] = useState<'read' | 'import' | null>(null)
  const [error, setError] = useState('')
  const asked = useRef(0) // an answer to an earlier choice is dropped

  async function look(csv: string, accountId: string, utcOffset: number) {
    const n = ++asked.current
    setBusy('read')
    setError('')
    try {
      const next = await live.preview({ csv, accountId, utcOffset })
      if (n === asked.current) setPreview(next)
    } catch (err) {
      if (n !== asked.current) return
      setPreview(null)
      setError(errorMessage(err))
    } finally {
      if (n === asked.current) setBusy(null)
    }
  }
  async function choose(picked: File | undefined) {
    if (!picked) return
    setPreview(null)
    setFile(null)
    if (picked.size > MAX_BYTES) return setError('The file is larger than 3.5 MB. Split it by date and import the parts.')
    try {
      const csv = await picked.text()
      setFile({ name: picked.name, csv })
      await look(csv, account, offset)
    } catch {
      setError('The file could not be opened.')
    }
  }
  async function store() {
    if (!file) return
    setBusy('import')
    setError('')
    try {
      const done = await live.import({ csv: file.csv, accountId: account || undefined, utcOffset: offset })
      toast(done.known ? `${done.added} trades added, ${done.known} were there already.` : `${done.added} trades added.`)
      onDone()
    } catch (err) {
      setError(errorMessage(err))
      setBusy(null)
    }
  }

  return (
    <div>
      <p className="text-[13px] leading-relaxed text-muted">
        A CSV file of your executed trades. Foretrade works out the positions still open and your results. Importing the same file twice adds nothing twice.
      </p>
      <Label htmlFor={`${id}-file`} className="mt-4">
        Trade history file
      </Label>
      <input
        id={`${id}-file`} type="file" accept=".csv,.txt,text/csv,text/plain" onChange={(e) => choose(e.target.files?.[0])}
        className="block w-full rounded-lg border border-border bg-surface text-sm text-muted file:mr-3 file:h-12 file:border-0 file:border-r file:border-border file:bg-surface-2 file:px-4 file:font-medium file:text-text"
      />
      {own.length > 1 && (
        <>
          <Label htmlFor={`${id}-account`} className="mt-4">
            Add to
          </Label>
          <Select
            id={`${id}-account`} className="h-12" value={account}
            onChange={(e) => {
              setAccount(e.target.value)
              if (file) look(file.csv, e.target.value, offset)
            }}
          >
            {own.map((a) => (
              <option key={a.id} value={a.id}>
                {a.label}
              </option>
            ))}
          </Select>
        </>
      )}
      <Problem text={error} />
      {busy === 'read' && !preview && (
        <p role="status" className="mt-4 text-sm text-muted">
          Reading the file…
        </p>
      )}
      {preview && (
        <section aria-label="What the file holds" className="mt-5 border-t border-border pt-4 text-sm leading-relaxed">
          <p className="font-medium">
            {preview.fills.toLocaleString('en-US')} trades from {fmtDate(preview.first, { time: true })} to {fmtDate(preview.last, { time: true })}
            {preview.known > 0 && `, ${preview.known.toLocaleString('en-US')} of them stored already`}.
          </p>
          <p className="mt-1 text-muted">
            {preview.symbols.slice(0, 6).map((s) => `${s.symbol || s.venueSymbol} ${s.fills}`).join(' · ')}
            {preview.symbols.length > 6 && ` · and ${preview.symbols.length - 6} more symbols`}
          </p>
          <div className="mt-4">
            {preview.timeZone ? (
              <p className="text-muted">Times are in {preview.timeZone}, as the file says.</p>
            ) : (
              <>
                <Label htmlFor={`${id}-zone`}>The file's times are in</Label>
                <Select
                  id={`${id}-zone`} className="h-12" value={offset}
                  onChange={(e) => {
                    setOffset(Number(e.target.value))
                    look(file!.csv, account, Number(e.target.value))
                  }}
                >
                  <option value={0}>UTC</option>
                  {HERE !== 0 && <option value={HERE}>My time zone ({zoneName(HERE)})</option>}
                </Select>
              </>
            )}
          </div>
          <h3 className="mt-4 font-medium">Still open after these trades</h3>
          {preview.open.length ? (
            <ul className="mt-1 space-y-1 text-muted">
              {preview.open.map((p) => (
                <li key={p.venueSymbol + p.side}>
                  {p.symbol} {p.side}, {fmtQty(p.qty)} at {fmtPrice(p.entry)}
                  {p.partial && ' (the file starts after it was opened: check it)'}
                </li>
              ))}
            </ul>
          ) : (
            <p className="mt-1 text-muted">Nothing.</p>
          )}
          <p className="mt-1 text-[13px] text-muted">If this does not match your exchange, the file does not go back far enough.</p>
          {preview.errorCount > 0 && (
            <div className="mt-4 rounded-lg bg-down/8 px-3 py-2.5">
              <p className="font-medium text-down">
                {preview.errorCount} of {preview.rows} rows can't be read and would be left out
              </p>
              <ul className="mt-1 space-y-0.5 text-[13px]">
                {preview.errors.slice(0, 5).map((e) => (
                  <li key={e.row}>
                    Row {e.row}: {e.message}
                  </li>
                ))}
              </ul>
            </div>
          )}
          <Button size="lg" className="mt-5 w-full" loading={!!busy} disabled={!preview.fills} onClick={store}>
            Import {preview.fills.toLocaleString('en-US')} trades
          </Button>
        </section>
      )}
      <details className="mt-5 text-[13px] leading-relaxed text-muted">
        <summary className="flex min-h-11 cursor-pointer items-center font-medium text-text">Which files work</summary>
        <p>The first row names the columns. Needed, in any order:</p>
        <p className="mt-1 overflow-x-auto rounded-md bg-surface-2 px-2.5 py-2 font-mono text-xs text-text">time,symbol,side,qty,price</p>
        <p className="mt-2">
          Optional: <span className="font-mono text-xs">fee, fee_asset, realized_pnl, position_side, id, order_id</span>. Times look like 2026-12-24 09:30:00; the side is buy or sell.
        </p>
        <p className="mt-2">
          The trade history that Binance futures exports should work as it is (Time, Symbol, Side, Price, Quantity, Fee, Realized Profit), but its layout is taken from descriptions and was not checked against a real
          export: look at the preview. If you get an Excel file, save it as CSV first.
        </p>
        <p className="mt-2">On PopDEX, follow your wallet address instead. It needs no file.</p>
      </details>
    </div>
  )
}
