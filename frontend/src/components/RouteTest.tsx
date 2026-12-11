import { useState } from 'react'
import { Search } from 'lucide-react'
import { getApiError, testRoute, type RouteMatch } from '../api/client'

export default function RouteTest() {
  const [host, setHost] = useState('')
  const [match, setMatch] = useState<RouteMatch | null>(null)
  const [matchLoading, setMatchLoading] = useState(false)
  const [matchError, setMatchError] = useState('')

  return (
    <form className="card route-test" onSubmit={async event => {
      event.preventDefault()
      if (matchLoading || !host.trim()) return
      setMatchLoading(true)
      setMatch(null)
      setMatchError('')
      try { setMatch(await testRoute(host.trim())) }
      catch (error) { setMatchError(getApiError(error)) }
      finally { setMatchLoading(false) }
    }}>
      <h2><label htmlFor="route-host"><Search size={17} aria-hidden="true" />Test domain routing</label></h2>
      <p className="help">Checks saved rules, including unpublished changes. VPN connectivity is checked separately.</p>
      <div className="flex gap-2">
        <input id="route-host" className="input flex-1" placeholder="example.com" value={host}
          disabled={matchLoading} autoCapitalize="none" spellCheck={false} onChange={event => {
            setHost(event.target.value)
            setMatch(null)
            setMatchError('')
          }} required />
        <button className="btn-primary" disabled={matchLoading || !host.trim()}>{matchLoading ? 'Testing…' : 'Test'}</button>
      </div>
      {matchError && <p role="alert" className="text-sm text-red-400">{matchError}</p>}
      {match && <div role="status" className="match">
        <strong>{match.host}</strong>
        {match.matched ? <>
          <p>Exit · {match.exit?.name ?? '—'} ({match.exit?.status ?? 'unknown'})</p>
          <p>Rule · {match.rule?.type} {match.rule?.pattern} · Priority {match.rule?.priority}</p>
        </> : <p>No matching route</p>}
      </div>}
    </form>
  )
}
