import { useState } from 'react'
import { Link } from 'react-router-dom'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { ArrowRight, Globe, Network, Waypoints } from 'lucide-react'
import {
  createRule, createRulesBulk, getApiError, getExits, getRuleFolders, getRulesPage,
  testRoute, updateRule, type RouteMatch, type Rule,
} from '../api/client'
import { RuleFormModal, type RuleSubmission } from '../pages/Rules'
import { useToast } from './Toast'

export default function RouteTest({ desk = false }: { desk?: boolean }) {
  const [host, setHost] = useState('')
  const [match, setMatch] = useState<RouteMatch | null>(null)
  const [editor, setEditor] = useState<Rule | null | undefined>()
  const toast = useToast()
  const qc = useQueryClient()
  const trace = useMutation({
    mutationFn: testRoute,
    onMutate: () => setMatch(null),
    onSuccess: data => setMatch(data),
  })
  const id = match?.rule?.id
  const pattern = match?.rule?.pattern || ''
  const manual = useQuery({
    queryKey: ['rules', 'lookup', id, pattern],
    enabled: desk && !!id && !!pattern,
    queryFn: ({ signal }) => getRulesPage(1, pattern, undefined, signal),
    staleTime: 0,
  })
  const rule = manual.data?.rules.find(row => row.id === id)
  const exits = useQuery({ queryKey: ['exits'], queryFn: getExits, enabled: desk })
  const folders = useQuery({ queryKey: ['rule-folders'], queryFn: getRuleFolders, enabled: editor !== undefined })
  const save = useMutation({
    mutationFn: async (data: RuleSubmission) => {
      if ('rules' in data) await createRulesBulk(data.rules)
      else if (editor) await updateRule(editor.id, data)
      else await createRule(data)
    },
    onSuccess: () => {
      setEditor(undefined)
      toast.success('Saved. Checking the domain again.')
      for (const key of ['rules', 'stats', 'publish-status']) void qc.invalidateQueries({ queryKey: [key] })
      trace.mutate(host.trim())
    },
  })
  const current = exits.data?.find(exit => exit.id === match?.exit?.id)
  return <section className={desk ? 'trace desk-trace' : 'trace card'}>
    {desk && <svg className="atlas" viewBox="0 0 520 260" fill="none" aria-hidden="true">
      {Array.from({ length: 28 }, (_, i) => <path key={i} stroke="#8ec9ae" strokeOpacity=".36"
        d={`M${i*9} 290 C${110+i*10} ${140+i*4},${320-i*4} ${270-i*10},${235+i*9} -40`} />)}
      {Array.from({ length: 18 }, (_, i) => <ellipse key={i} cx="493" cy="210" rx={92+i*9} ry={57+i*8}
        transform="rotate(-33 493 210)" stroke="#bcefa9" strokeOpacity=".25" />)}
      <path d="M56 275 L214 117 H340 L426 31 H540" stroke="#ddfe88" strokeWidth="2" />
      {[[214,117],[340,117],[426,31]].map(([cx,cy]) => <circle key={cx} cx={cx} cy={cy} r="6" strokeWidth="3" stroke="#ddfe88" fill="#123f35" />)}
    </svg>}
    <div className="trace-intro">
      {desk ? <h1>Where does this domain go?</h1> : <h2>Test a saved route</h2>}
      <p>Includes unpublished rules. This does not test VPN connectivity.</p>
    </div>
    <form onSubmit={event => {
      event.preventDefault()
      if (!trace.isPending && host.trim()) trace.mutate(host.trim())
    }}>
      <Globe size={21} aria-hidden="true" />
      <input id="route-host" aria-label="Domain" placeholder="example.com" value={host} autoCapitalize="none"
        spellCheck={false} disabled={trace.isPending} onChange={event => {
          setHost(event.target.value)
          setMatch(null)
          trace.reset()
        }} />
      <button className="btn-primary" disabled={trace.isPending || !host.trim()}>
        {trace.isPending ? 'Checking…' : 'Trace route'} <ArrowRight size={16} />
      </button>
    </form>
    {trace.error && <p role="alert">{getApiError(trace.error)}</p>}
    {match && <div className="match" role="status">
      <div className="hops">
        <span><Globe size={17} />Domain<strong>{match.host}</strong></span>
        <span><Waypoints size={17} />{match.rule ? match.rule.type + ' · priority ' + match.rule.priority : 'Rule'}
          <strong>{match.rule?.pattern || 'No match'}</strong></span>
        <span><Network size={17} />{current?.status || match.exit?.status || 'Destination'}
          <strong>{match.exit?.name || 'No VPN exit'}</strong></span>
      </div>
      {desk && <div className="trace-actions">
        {!match.matched && <button className="btn-secondary" onClick={() => { save.reset(); setEditor(null) }}>Create exact rule</button>}
        {rule && !manual.isFetching && !manual.error && <button className="btn-secondary" onClick={() => { save.reset(); setEditor(rule) }}>Edit matching rule</button>}
        {match.matched && !rule && !manual.isFetching && <Link to="/subscriptions">Review subscription sources</Link>}
        {match.exit && <Link to={'/exits?q=' + encodeURIComponent(match.exit.name)}>Inspect exit</Link>}
        <Link to="/publish">Review &amp; publish →</Link>
      </div>}
      {manual.error && <p role="alert">{getApiError(manual.error)}</p>}
    </div>}
    {editor !== undefined && <RuleFormModal rule={editor} initialPattern={host.trim()} defaultFolder={null}
      exits={exits.data ?? []} folders={folders.data ?? []} onClose={() => setEditor(undefined)}
      onSubmit={data => save.mutate(data)} loading={save.isPending || folders.isPending || exits.isPending}
      error={save.error || folders.error || exits.error ? getApiError(save.error || folders.error || exits.error) : ''} />}
  </section>
}
