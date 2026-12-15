import { lazy, Suspense, useState } from 'react'
import { Link } from 'react-router-dom'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Search } from 'lucide-react'
import {
  createRule, createRulesBulk, getApiError, getExits, getRuleFolders, getRulesPage,
  testRoute, updateRule, type RouteMatch, type Rule,
} from '../api/client'
import type { RuleSubmission } from '../pages/Rules'
import { useToast } from './Toast'

const RuleFormModal = lazy(() => import('../pages/Rules').then(module => ({ default: module.RuleFormModal })))

export default function RouteTest({ editable = false }: { editable?: boolean }) {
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
    enabled: editable && !!id && !!pattern,
    queryFn: async ({ signal }) => {
      // Search also matches partial patterns and exit names. Only the ID identifies the rule.
      for (let page = 1; ; page++) {
        const { rules, total, limit } = await getRulesPage(page, pattern, undefined, signal)
        const found = rules.find(row => row.id === id)
        if (found) return found
        if (!rules.length || page * limit >= total) return null
      }
    },
    staleTime: 0,
  })
  const rule = manual.data
  const exits = useQuery({ queryKey: ['exits'], queryFn: getExits, enabled: editable })
  const folders = useQuery({ queryKey: ['rule-folders'], queryFn: getRuleFolders, enabled: editable && !!match })
  const save = useMutation({
    mutationFn: async (data: RuleSubmission) => {
      if (folders.error || exits.error) throw folders.error || exits.error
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
  const ready = !!folders.data && !!exits.data && !folders.error && !exits.error
  return <>
    <form className="card route-test" onSubmit={event => {
      event.preventDefault()
      if (!trace.isPending && host.trim()) trace.mutate(host.trim())
    }}>
      <h2><label htmlFor="route-host"><Search size={17} aria-hidden="true" />Test domain routing</label></h2>
      <p className="help">Checks saved rules, including unpublished changes. VPN connectivity is checked separately.</p>
      <div className="flex gap-2">
        <input id="route-host" className="input flex-1" placeholder="example.com" value={host}
          disabled={trace.isPending} autoCapitalize="none" spellCheck={false} onChange={event => {
            setHost(event.target.value)
            setMatch(null)
            trace.reset()
          }} required />
        <button className="btn-primary" disabled={trace.isPending || !host.trim()}>{trace.isPending ? 'Testing…' : 'Test'}</button>
      </div>
      {trace.error && <p role="alert" className="text-sm text-red-700">{getApiError(trace.error)}</p>}
      {match && <div role="status" className="match">
        <strong>{match.host}</strong>
        {match.matched ? <>
          <p>Exit · {match.exit?.name ?? '—'} ({match.exit?.status ?? 'unknown'})</p>
          <p>Rule · {match.rule?.type} {match.rule?.pattern} · Priority {match.rule?.priority}</p>
        </> : <p>No matching route</p>}
        {editable && <div className="match-actions">
          {!match.matched && <button type="button" disabled={!ready} onClick={() => { save.reset(); setEditor(null) }}>Create exact rule</button>}
          {rule && !manual.error && <button type="button" disabled={!ready || manual.isFetching}
            onClick={() => { save.reset(); setEditor(rule) }}>Edit matching rule</button>}
          {match.matched && manual.isSuccess && !manual.isFetching && rule === null && <Link to="/subscriptions">View subscriptions</Link>}
          {match.exit && <Link to={'/exits?q=' + encodeURIComponent(match.exit.name)}>Inspect exit</Link>}
          {(folders.error || exits.error || manual.error) && <p role="alert" className="text-red-700">
            {getApiError(folders.error || exits.error || manual.error)}
          </p>}
        </div>}
      </div>}
    </form>
    {match && editor !== undefined && <Suspense fallback={<p role="status">Loading rule editor…</p>}>
      <RuleFormModal rule={editor} initialPattern={match.host} defaultFolder={null}
        exits={exits.data ?? []} folders={folders.data ?? []} onClose={() => setEditor(undefined)}
        onSubmit={data => save.mutate(data)} loading={save.isPending}
        error={save.error ? getApiError(save.error) : ''} />
    </Suspense>}
  </>
}
