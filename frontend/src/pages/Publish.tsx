import RouteTest from '../components/RouteTest'
import { useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import {
  previewConfig, validateConfig, applyConfig, rollbackConfig,
  getPublishHistory, getRevisions, getPublishStatus, getApiError,
} from '../api/client'
import { type PublishHistory } from '../api/client'
import {
  Eye, CheckCircle, Upload, RotateCcw, XCircle, Clock,
  History,
} from 'lucide-react'
import { useToast } from '../components/Toast'
import { useConfirm } from '../components/ConfirmModal'

export default function Publish() {
  const qc = useQueryClient()
  const toast = useToast()
  const { confirm, modal: confirmModal } = useConfirm()
  const { data: history = [], isLoading: histLoading, error: historyError, refetch: refetchHistory } = useQuery({
    queryKey: ['publish-history'],
    queryFn: getPublishHistory,
  })
  const { data: publishStatus, error: statusError, refetch: refetchStatus } = useQuery({
    queryKey: ['publish-status'],
    queryFn: getPublishStatus,
    refetchOnMount: 'always',
  })
  const [preview, setPreview] = useState<string | null>(null)
  const [validationResult, setValidationResult] = useState<{ valid: boolean; error?: string } | null>(null)
  const [previewLoading, setPreviewLoading] = useState(false)
  const [validateLoading, setValidateLoading] = useState(false)
  const [applyLoading, setApplyLoading] = useState(false)
  const { data: revisions = [], error: archiveError } = useQuery({
    queryKey: ['revisions'], queryFn: getRevisions, refetchInterval: 30_000,
  })
  const [revision, setRevision] = useState('')
  const [rollbackLoading, setRollbackLoading] = useState(false)
  const actionBusy = previewLoading || validateLoading || applyLoading || rollbackLoading

  const refreshPublication = () => {
    void qc.invalidateQueries({ queryKey: ['revisions'] })
    void qc.invalidateQueries({ queryKey: ['publish-history'] })
    void qc.invalidateQueries({ queryKey: ['publish-status'] })
    void qc.invalidateQueries({ queryKey: ['stats'] })
  }

  const handlePreview = async () => {
    setPreview(null)
    setPreviewLoading(true)
    try {
      const res = await previewConfig()
      setPreview(res.config)
    } catch (err) {
      toast.error(getApiError(err))
    } finally {
      setPreviewLoading(false)
    }
  }

  const handleValidate = async () => {
    setValidationResult(null)
    setValidateLoading(true)
    try {
      const res = await validateConfig()
      setValidationResult(res)
      if (res.valid) toast.success('Saved rules can generate a configuration')
      else toast.error('Saved rules need attention')
    } catch (err) {
      const msg = getApiError(err)
      setValidationResult({ valid: false, error: msg })
      toast.error(msg)
    } finally {
      setValidateLoading(false)
    }
  }

  const handleApply = async () => {
    const ok = await confirm({
      title: 'Apply Configuration',
      message: 'Publish the saved routes to the SNI gateway? New connections will use the updated routes immediately.',
      confirmText: 'Publish Routes',
    })
    if (!ok) return
    setApplyLoading(true)
    try {
      await applyConfig()
      toast.success('Routes published')
      setPreview(null)
      setValidationResult(null)
      refreshPublication()
    } catch (err) {
      toast.error(getApiError(err))
      refreshPublication()
    } finally {
      setApplyLoading(false)
    }
  }

  const missingRevision = revision && !revisions.some(r => r.id === revision)
  const handleRollback = async () => {
    const ok = await confirm({
      title: 'Rollback Configuration',
      message: `Restore ${revision || 'the previous published routes'}? New connections will use that version immediately. Saved edits will stay unchanged.`,
      confirmText: 'Rollback',
      dangerous: true,
    })
    if (!ok) return
    setRollbackLoading(true)
    try {
      await rollbackConfig(revision || undefined)
      setRevision('')
      toast.success('Published routes restored')
      setPreview(null)
      setValidationResult(null)
      refreshPublication()
    } catch (err) {
      toast.error(getApiError(err))
      refreshPublication()
    } finally {
      setRollbackLoading(false)
    }
  }

  const actionCards = [
    {
      label: '1. Preview routes',
      desc: 'See the configuration that saved rules will generate',
      icon: Eye,
      onClick: handlePreview,
      loading: previewLoading,
    },
    {
      label: '2. Check saved rules',
      desc: 'Confirm saved rules can generate a configuration',
      icon: CheckCircle,
      onClick: handleValidate,
      loading: validateLoading,
    },
    {
      label: '3. Publish routes',
      desc: 'Activate saved routes for new connections',
      icon: Upload,
      onClick: handleApply,
      loading: applyLoading,
    },
  ]

  return (
    <div className="space-y-6">
      {confirmModal}

      <div>
        <h1 className="page-title">Publish routes</h1>
        <p className="page-subtitle">Saved routing changes take effect after you publish them.</p>
      </div>

      {statusError ? (
        <div className="card border-yellow-200 text-yellow-700 text-sm" role="alert">
          Could not compare saved routes with the written configuration: {getApiError(statusError)}
          <button className="btn-secondary ml-3" onClick={() => void refetchStatus()}>Retry</button>
        </div>
      ) : publishStatus ? (
        <div role="status" className={`card text-sm ${publishStatus.pending ? 'border-amber-200 bg-amber-50 text-amber-700' : 'border-green-200 bg-green-50 text-green-700'}`}>
          {publishStatus.pending
            ? 'Saved routes differ from the active routes. Publish to apply them.'
            : 'Saved routes match the active routes.'}
        </div>
      ) : null}

      {/* Action cards */}
      <div className="publish-actions">
        {actionCards.map(({ label, desc, icon: Icon, onClick, loading }) => (
          <button
            key={label}
            className="publish-action"
            onClick={onClick}
            disabled={actionBusy}
          >
            <div className="step-icon">
              {loading ? (
                <svg className="animate-spin h-4 w-4 text-slate-600" viewBox="0 0 24 24" fill="none">
                  <circle className="opacity-25" cx="12" cy="12" r="10" stroke="currentColor" strokeWidth="4" />
                  <path className="opacity-75" fill="currentColor" d="M4 12a8 8 0 018-8V0C5.373 0 0 5.373 0 12h4z" />
                </svg>
              ) : (
                <Icon size={18} aria-hidden="true" />
              )}
            </div>
            <div><strong>{label}</strong><p>{desc}</p></div>
          </button>
        ))}
      </div>

      {/* Validation result */}
      {validationResult && (
        <div className={`card flex items-start gap-3 ${
          validationResult.valid
            ? 'border-green-200 bg-green-50'
            : 'border-red-200 bg-red-50'
        }`}>
          {validationResult.valid ? (
            <CheckCircle size={18} className="text-green-700 mt-0.5 flex-shrink-0" />
          ) : (
            <XCircle size={18} className="text-red-700 mt-0.5 flex-shrink-0" />
          )}
          <div>
            <div className={`text-sm font-medium ${validationResult.valid ? 'text-green-700' : 'text-red-700'}`}>
              {validationResult.valid ? 'Saved rules can generate a configuration' : 'Saved rules need attention'}
            </div>
            {validationResult.valid && <p className="text-xs text-green-700 mt-1">Rules are checked again when you publish.</p>}
            {validationResult.error && (
              <pre className="text-xs text-red-700 mt-1.5 whitespace-pre-wrap font-mono bg-red-50 px-2 py-1.5 rounded-lg">
                {validationResult.error}
              </pre>
            )}
          </div>
          <button
            className="ml-auto text-slate-500 hover:text-slate-600 transition-colors flex-shrink-0"
            onClick={() => setValidationResult(null)}
            title="Dismiss"
            aria-label="Dismiss validation result"
          >
            <XCircle size={14} />
          </button>
        </div>
      )}

      {/* Config preview */}
      {preview && (
        <div className="card p-0 overflow-hidden" role="region" aria-label="Generated configuration">
          <div className="flex items-center justify-between px-5 py-3 border-b border-slate-200">
            <span className="text-sm font-medium text-slate-700 flex items-center gap-2">
              <Eye size={14} className="text-blue-700" />
              Generated configuration
            </span>
            <button
              className="btn-ghost text-xs p-1.5"
              onClick={() => setPreview(null)}
              aria-label="Close configuration preview"
            >
              <XCircle size={14} />
            </button>
          </div>
          <pre className="p-5 text-xs font-mono text-green-700 bg-black/40 overflow-auto max-h-96 whitespace-pre-wrap leading-relaxed">
            {preview}
          </pre>
        </div>
      )}

      <div className="publish-test"><RouteTest /></div>

      {/* History */}
      <div className="card p-0 overflow-hidden">
        <div className="flex flex-wrap items-center gap-2 px-5 py-4 border-b border-slate-200">
          <History size={15} className="text-slate-600" />
          <h2 className="text-sm font-semibold text-slate-700">Publish history</h2>
          {history.length > 0 && (
            <span className="badge-gray">{history.length}</span>
          )}
        </div>
        <div className="flex flex-wrap gap-3 px-5 py-3 items-center">
          {archiveError && <span role="alert">Could not load saved revisions.</span>}
          {(revisions.length > 0 || missingRevision) && <label className="min-w-0">
            <span className="label">Restore published routes</span>
            <select className="select" value={revision} disabled={actionBusy}
              onChange={e => setRevision(e.target.value)}>
              <option value="">Previous configuration</option>
              {missingRevision && <option disabled value={revision}>Revision expired</option>}
              {revisions.map(r => <option key={r.id} value={r.id}>
                {new Date(r.created_at).toLocaleString()} · {r.id.slice(-8)}
              </option>)}
            </select>
          </label>}
          <button className="btn-secondary text-xs ml-auto" disabled={actionBusy || !!missingRevision} onClick={handleRollback}>
            <RotateCcw size={13} /> {rollbackLoading ? 'Restoring…' : revision ? 'Restore selected revision' : 'Restore previous configuration'}
          </button>
        </div>
        {historyError && <div role="alert" className="px-5 py-3 border-b border-red-200 text-sm text-red-700">
          Could not load publish history: {getApiError(historyError)}
          <button className="underline ml-2" onClick={() => void refetchHistory()}>Retry</button>
          {history.length > 0 && <span className="ml-2">Showing earlier results.</span>}
        </div>}
        {histLoading ? (
          <div className="px-5 py-8 text-center text-slate-500 text-sm">Loading history...</div>
        ) : historyError && history.length === 0 ? null : history.length === 0 ? (
          <div className="px-5 py-10 text-center">
            <Clock size={24} className="mx-auto text-slate-500 mb-2" />
            <p className="text-slate-600 text-sm">No publish history yet</p>
          </div>
        ) : (
          <div role="region" aria-label="Publication history" tabIndex={0} className="overflow-x-auto">
            <table className="adaptive-table w-full text-sm">
              <thead>
                <tr className="border-b border-slate-200">
                  <th scope="col" className="px-5 py-3 text-left text-xs font-medium text-slate-600">Version</th>
                  <th scope="col" className="px-5 py-3 text-left text-xs font-medium text-slate-600">Status</th>
                  <th scope="col" className="px-5 py-3 text-left text-xs font-medium text-slate-600">Message</th>
                  <th scope="col" className="px-5 py-3 text-left text-xs font-medium text-slate-600">Time</th>
                </tr>
              </thead>
              <tbody>
                {history.map(h => (
                  <HistoryRow key={h.id} h={h} />
                ))}
              </tbody>
            </table>
          </div>
        )}
      </div>
    </div>
  )
}

function HistoryRow({ h }: { h: PublishHistory }) {
  const isSuccess = h.status === 'success'
  const isFailed = h.status === 'failed'
  const isRollback = h.status === 'rollback'

  return (
    <tr className="border-b border-slate-200 last:border-0 table-row-hover">
      <td data-label="Version" className="px-5 py-3 font-mono text-slate-600 text-xs">{h.version}</td>
      <td data-label="Status" className="px-5 py-3">
        <div className="flex items-center gap-1.5">
          {isSuccess && <CheckCircle size={13} className="text-green-700" />}
          {isFailed && <XCircle size={13} className="text-red-700" />}
          {isRollback && <RotateCcw size={13} className="text-yellow-700" />}
          {!isSuccess && !isFailed && !isRollback && <Clock size={13} className="text-slate-600" />}
          <span className={`text-xs font-medium ${
            isSuccess ? 'text-green-700' : isFailed ? 'text-red-700' : isRollback ? 'text-yellow-700' : 'text-slate-600'
          }`}>
            {h.status}
          </span>
        </div>
      </td>
      <td data-label="Message" className="px-5 py-3 text-slate-600 text-xs max-w-sm whitespace-pre-wrap break-words">{h.message}</td>
      <td data-label="Time" className="px-5 py-3 text-slate-500 text-xs whitespace-nowrap">
        {new Date(h.created_at).toLocaleString()}
      </td>
    </tr>
  )
}
