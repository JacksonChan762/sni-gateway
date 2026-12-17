import { useState } from 'react'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import {
  createExit, updateExit, deleteExit, startExit, stopExit, stopAllExits, restartExit,
  getExitLogs, getExitConfig, getExitStatus, getApiError, type Exit, type ExitInput,
} from '../../api/client'
import { useToast } from '../../components/Toast'
import { useConfirm } from '../../components/ConfirmModal'
import { buildComposeYaml, extractEnvironmentBlock, parseEnvYamlBlock } from './config'

export type ExitOperation = 'check' | 'start' | 'stop' | 'restart' | 'save' | 'copy' | 'delete'

export function useExitActions(exits: Exit[]) {
  const qc = useQueryClient()
  const toast = useToast()
  const { confirm, modal: confirmModal } = useConfirm()
  const [showForm, setShowForm] = useState(false)
  const [logModal, setLogModal] = useState<{ exit: Exit; logs: string } | null>(null)
  const [editExit, setEditExit] = useState<Exit | null>(null)
  const [checkingExitId, setCheckingExitId] = useState<number | null>(null)

  const invalidate = async () => {
    await Promise.all([
      qc.invalidateQueries({ queryKey: ['exits'] }),
      qc.invalidateQueries({ queryKey: ['stats'] }),
      qc.invalidateQueries({ queryKey: ['publish-status'] }),
    ])
  }

  const createMut = useMutation({
    mutationFn: createExit,
    onSuccess: async result => {
      await invalidate()
      setShowForm(false)
      if (result.status === 'unhealthy') toast.error('Exit saved, but VPN connection failed. Check its logs and retry.')
      else toast.success(result.status === 'running' ? `VPN connected (${result.public_ip})` : 'Exit created')
    },
    onError: err => toast.error(getApiError(err)),
  })
  const updateMut = useMutation({
    mutationFn: ({ id, data }: { id: number; data: ExitInput }) =>
      updateExit(id, data),
    onSuccess: async (result, vars) => {
      setEditExit(null)
      qc.removeQueries({ queryKey: ['exit-config', vars.id] })
      await invalidate()
      if (result.status === 'unhealthy') toast.error('Exit updated, but VPN connection failed. Check its logs and retry.')
      else toast.success('Exit updated')
    },
    onError: err => toast.error(getApiError(err)),
  })
  const deleteMut = useMutation({
    mutationFn: deleteExit,
    onSuccess: async (_, id) => {
      qc.setQueryData<Exit[]>(['exits'], prev => (prev ?? []).filter(e => e.id !== id))
      await invalidate()
      toast.success('Exit deleted')
    },
    onError: err => toast.error(getApiError(err)),
  })
  const startMut = useMutation({
    mutationFn: startExit,
    onSuccess: async result => {
      await invalidate()
      if (result.status === 'running') toast.success(`VPN connected (${result.public_ip})`)
      else toast.error('VPN connection failed. Check the exit logs and retry.')
    },
    onError: err => toast.error(getApiError(err)),
  })
  const stopMut = useMutation({
    mutationFn: stopExit,
    onSuccess: () => toast.success('Exit stopped'),
    onSettled: invalidate,
    onError: err => toast.error(getApiError(err)),
  })
  const restartMut = useMutation({
    mutationFn: restartExit,
    onSuccess: async result => {
      await invalidate()
      if (result.status === 'running') toast.success(`VPN connected (${result.public_ip})`)
      else toast.error('VPN connection failed after restart. Check the exit logs.')
    },
    onError: err => toast.error(getApiError(err)),
  })

  const [stopFailures, setStopFailures] = useState<string[]>([])
  const stopAllMut = useMutation({
    mutationFn: stopAllExits,
    onSuccess: result => {
      setStopFailures(result.results.filter(r => r.error).map(r => `${r.name}: ${r.error}`))
      if (result.failed_count) toast.error(`${result.failed_count} exits could not be fully stopped`)
      else toast.success('All VPN exits stopped')
    },
    onError: err => toast.error(getApiError(err)),
    onSettled: invalidate,
  })
  const handleStopAll = async () => {
    const ok = await confirm({
      title: 'Stop All Exits',
      message: 'Stop all VPN exits? Routed connections will disconnect. Rules and subscriptions are kept; start exits again to resume.',
      confirmText: 'Stop All',
      dangerous: true,
    })
    if (ok) { setStopFailures([]); stopAllMut.mutate() }
  }

  const handleLogs = async (exit: Exit) => {
    try {
      const res = await getExitLogs(exit.id)
      setLogModal({ exit, logs: res.logs })
    } catch (err) {
      toast.error(getApiError(err))
    }
  }

  const handleCheckStatus = async (exit: Exit) => {
    setCheckingExitId(exit.id)
    try {
      const result = await getExitStatus(exit.id)
      qc.setQueryData<Exit[]>(['exits'], previous => previous?.map(item =>
        item.id === exit.id ? { ...item, status: result.status, public_ip: result.public_ip } : item
      ))
      void qc.invalidateQueries({ queryKey: ['stats'] })
      const message = `${exit.name}: ${result.status}${result.public_ip ? ` (${result.public_ip})` : ''}`
      if (result.status === 'unhealthy') toast.error(message)
      else toast.success(message)
    } catch (err) {
      toast.error(`Could not check ${exit.name}: ${getApiError(err)}`)
    } finally {
      setCheckingExitId(null)
    }
  }

  const handleDelete = async (exit: Exit) => {
    const ok = await confirm({
      title: 'Delete Exit',
      message: `Delete exit "${exit.name}"? This action cannot be undone.`,
      confirmText: 'Delete',
      dangerous: true,
    })
    if (ok) deleteMut.mutate(exit.id)
  }

  const uniqueCopyName = (name: string) => {
    const existing = new Set(exits.map(exit => exit.name))
    let candidate = `${name}-copy`
    let suffix = 2
    while (existing.has(candidate)) {
      candidate = `${name}-copy-${suffix}`
      suffix += 1
    }
    return candidate
  }

  const copyMut = useMutation({
    mutationFn: async (exit: Exit) => {
      const config = await getExitConfig(exit.id)
      if (config.protocol === 'socks5' || config.protocol === 'http') {
        if (!config.proxy) throw new Error('Proxy configuration missing')
        return createExit({ name: uniqueCopyName(exit.name), enabled: false, runtime: 'sing-box',
          provider: 'custom', protocol: config.protocol, proxy: config.proxy })
      }
      if (exit.provider !== 'custom' && (config.auto_server || exit.runtime === 'gluetun')) {
        const env = parseEnvYamlBlock(extractEnvironmentBlock(config.config_yaml))
        return createExit({
          name: uniqueCopyName(exit.name), runtime: 'sing-box', protocol: exit.protocol, enabled: false,
          auto_server: true,
          provider: exit.provider, country: exit.country, city: exit.city,
          ...(exit.protocol === 'openvpn' ? {
            openvpn_user: config.openvpn_user, openvpn_password: config.openvpn_password,
            openvpn_cert: config.openvpn_cert, openvpn_key: config.openvpn_key,
            openvpn_key_passphrase: config.openvpn_key_passphrase,
          } : {
            wireguard_private_key: env.WIREGUARD_PRIVATE_KEY,
            wireguard_addresses: env.WIREGUARD_ADDRESSES,
            wireguard_preshared_key: env.WIREGUARD_PRESHARED_KEY,
          }),
        })
      }
      if (exit.protocol === 'openvpn') return createExit({
        name: uniqueCopyName(exit.name), runtime: 'sing-box', protocol: 'openvpn', enabled: false,
        provider: exit.provider, country: exit.country, city: exit.city,
        openvpn_profile: config.openvpn_profile, openvpn_user: config.openvpn_user, openvpn_password: config.openvpn_password,
      })
      return createExit({
        name: uniqueCopyName(exit.name),
        enabled: false,
        config_yaml: buildComposeYaml(false, extractEnvironmentBlock(config.config_yaml)),
      })
    },
    onSuccess: async () => { await invalidate(); toast.success('Exit copied') },
    onError: err => toast.error(getApiError(err)),
  })

  const pendingOperations: [ExitOperation, number | null | undefined][] = [
    ['check', checkingExitId],
    ['start', startMut.isPending ? startMut.variables : null],
    ['stop', stopMut.isPending ? stopMut.variables : null],
    ['restart', restartMut.isPending ? restartMut.variables : null],
    ['save', updateMut.isPending ? updateMut.variables?.id : null],
    ['copy', copyMut.isPending ? copyMut.variables?.id : null],
    ['delete', deleteMut.isPending ? deleteMut.variables : null],
  ]
  const runtimeBusy = createMut.isPending || stopAllMut.isPending || pendingOperations.some(([, exitId]) => exitId != null)

  return {
    confirmModal, showForm, setShowForm, editExit, setEditExit, logModal, setLogModal,
    stopFailures, handleStopAll, handleLogs, handleCheckStatus, handleDelete,
    createMut, updateMut, startMut, stopMut, restartMut, stopAllMut, copyMut,
    pendingOperations, runtimeBusy,
  }
}
