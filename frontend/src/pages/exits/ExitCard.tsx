import { useId } from 'react'
import { Activity, Copy, Pencil, Play, RotateCcw, Shield, Square, Terminal, Trash2, Wifi } from 'lucide-react'
import type { Exit } from '../../api/client'
import type { ExitOperation } from './useExitActions'

function StatusDot({ status }: { status: string }) {
  if (status === 'running') return <span className="status-dot-running" />
  if (status === 'unhealthy') return <span className="status-dot-unhealthy" />
  return <span className="status-dot-stopped" />
}

function StatusBadge({ status }: { status: string }) {
  if (status === 'running') return <span className="badge-green">Running</span>
  if (status === 'stopped') return <span className="badge-gray">Stopped</span>
  if (status === 'unhealthy') return <span className="badge-yellow">Unhealthy</span>
  return <span className="badge-gray">{status}</span>
}

export default function ExitCard({
  exit, onStart, onStop, onRestart, onEdit, onCopy, onDelete, onLogs, onCheck, busy, operation,
}: {
  exit: Exit
  onStart: () => void
  busy: boolean
  onStop: () => void
  onRestart: () => void
  onEdit: () => void
  onCopy: () => void
  onDelete: () => void
  onLogs: () => void
  onCheck: () => void
  operation?: ExitOperation
}) {
  const nameId = useId()
  return (
    <article aria-labelledby={nameId} className="card exit-row">
      <div className="flex flex-col gap-4 lg:flex-row lg:items-start lg:justify-between">
        <div className="flex min-w-0 items-start gap-3">
          <div className="mt-1.5 shrink-0">
            <StatusDot status={exit.status} />
          </div>
          <div className="min-w-0">
            <div className="mb-1 flex flex-wrap items-center gap-2">
              <h2 id={nameId} className="min-w-0 font-semibold text-white [overflow-wrap:anywhere]">{exit.name}</h2>
              <StatusBadge status={exit.status} />
              {exit.runtime !== 'sing-box' && exit.runtime !== 'gluetun' && <span className="badge-yellow">Needs VPN config</span>}
              {!exit.enabled && <span className="badge-gray">Disabled</span>}
            </div>
            <div className="text-xs text-gray-500 flex items-center gap-2 flex-wrap">
              <span className="flex items-center gap-1">
                {exit.protocol === 'wireguard' ? <Wifi size={11} /> : <Shield size={11} />}
                {exit.protocol}
              </span>
              <span>·</span>
              <span>{exit.provider}</span>
              {(exit.country || exit.city) && <>
                <span>·</span>
                <span>{[exit.country, exit.city].filter(Boolean).join(' · ')}</span>
              </>}
            </div>
            {exit.public_ip && (
              <div className="mt-1.5 font-mono text-xs text-indigo-400 [overflow-wrap:anywhere]">
                Public IP: {exit.public_ip}
              </div>
            )}
            {exit.endpoint_ip && <div className="mt-1 font-mono text-xs text-gray-400 [overflow-wrap:anywhere]">VPN endpoint: {exit.endpoint_ip}</div>}
          </div>
        </div>

        <div role="group" aria-label={`Actions for ${exit.name}`} className="exit-actions">
          <button disabled={busy} className="btn-secondary text-xs" onClick={onCheck}>
            <Activity size={12} className={operation === 'check' ? 'animate-pulse' : ''} /> {operation === 'check' ? 'Checking…' : 'Check status'}
          </button>
          {exit.status !== 'running' && (
            <button disabled={busy || !exit.enabled || !['sing-box', 'gluetun'].includes(exit.runtime)} className="btn-success text-xs" onClick={onStart}>
              <Play size={12} /> {operation === 'start' ? 'Starting…' : 'Start'}
            </button>
          )}
          {exit.status !== 'stopped' && exit.status !== 'not_found' && (
            <button disabled={busy} className="btn-secondary text-xs" onClick={onStop}>
              <Square size={12} /> {operation === 'stop' ? 'Stopping…' : 'Stop'}
            </button>
          )}
          <button disabled={busy || !exit.enabled || !['sing-box', 'gluetun'].includes(exit.runtime)} className="btn-secondary text-xs" onClick={onRestart}>
            <RotateCcw size={12} /> {operation === 'restart' ? 'Restarting…' : 'Restart'}
          </button>
          <button className="btn-ghost text-xs" disabled={busy} onClick={onEdit}>
            <Pencil size={12} /> {operation === 'save' ? 'Saving…' : 'Edit'}
          </button>
          <button className="btn-ghost text-xs" disabled={busy || !['sing-box', 'gluetun'].includes(exit.runtime)} onClick={onCopy}>
            <Copy size={12} /> {operation === 'copy' ? 'Copying…' : 'Copy'}
          </button>
          <button className="btn-ghost text-xs" onClick={onLogs}>
            <Terminal size={12} /> Logs
          </button>
          <button
            className="btn-ghost text-xs text-red-500 hover:text-red-400 hover:bg-red-950/30"
            aria-label={`Delete ${exit.name}`} disabled={busy} onClick={onDelete}
          >
            <Trash2 size={12} /> {operation === 'delete' && 'Deleting…'}
          </button>
        </div>
      </div>
    </article>
  )
}
