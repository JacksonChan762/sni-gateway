import { useEffect, useId, useState, type ChangeEvent } from 'react'
import { useQuery } from '@tanstack/react-query'
import { Plus, Shield, Trash2, Wifi, X } from 'lucide-react'
import { getExitConfig, type Exit, type ExitInput } from '../../api/client'
import ProviderLocationPicker from '../../components/ProviderLocationPicker'
import ExitDialog from './ExitDialog'
import {
  wireguardRequiredFields, envLabels, wireguardFieldHints, getOrderedEnvKeys,
  parseEnvYamlBlock, stringifyEnvYamlBlock, convertEnvironmentBlock, buildComposeYaml,
  extractEnvironmentBlock, parseWireguardConfig, parseWireguardEndpoint, normalizeWireguardEndpoint,
  validateExitForm, normalizeEnvKey, nextCustomEnvKey,
} from './config'

export default function ExitFormModal({
  exit, onClose, onSubmit, loading, error,
}: {
  exit: Exit | null
  onClose: () => void
  onSubmit: (data: ExitInput) => void
  loading: boolean
  error?: string
}) {
  const { data: configData, error: configError, isLoading: configLoading, refetch: reloadConfig } = useQuery({
    queryKey: ['exit-config', exit?.id],
    queryFn: () => getExitConfig(exit!.id),
    enabled: Boolean(exit),
    // A background refetch would replace the operator's unsaved edits.
    staleTime: Infinity,
    gcTime: 0,
  })
  const formId = useId()
  const [proxyType, setProxyType] = useState<'socks5' | 'http' | null>(null)
  const [proxy, setProxy] = useState({ server: '', port: '', username: '', password: '' })

  const [form, setForm] = useState({
    name: exit?.name ?? '',
    enabled: exit?.enabled ?? true,
    protocol: 'wireguard' as 'wireguard' | 'openvpn',
    runtime: exit?.runtime ?? 'sing-box',
    openvpn_profile: '',
    openvpn_user: '',
    openvpn_password: '',
    openvpn_cert: '',
    openvpn_key: '',
    openvpn_key_passphrase: '',
    provider: exit?.provider ?? 'custom',
    country: exit?.country ?? '',
    city: exit?.city ?? '',
    auto_server: false,
    environment_yaml: stringifyEnvYamlBlock({
      VPN_SERVICE_PROVIDER: 'custom', VPN_TYPE: 'wireguard',
      WIREGUARD_ENDPOINT_IP: '', WIREGUARD_ENDPOINT_PORT: '',
      WIREGUARD_PUBLIC_KEY: '', WIREGUARD_PRIVATE_KEY: '', WIREGUARD_ADDRESSES: '',
    }, 'wireguard'),
  })
  const [localError, setLocalError] = useState('')
  const [importFeedback, setImportFeedback] = useState<{ type: 'success' | 'warning' | 'error'; text: string } | null>(null)
  const [importing, setImporting] = useState(false)
  const [showPreview, setShowPreview] = useState(false)

  const env = parseEnvYamlBlock(form.environment_yaml)
  const providerMode = form.provider !== 'custom' && (form.auto_server || form.runtime === 'gluetun')
  const knownFieldSet = new Set([...getOrderedEnvKeys(env, form.protocol), 'SERVER_COUNTRIES', 'SERVER_CITIES'])
  const knownFields = getOrderedEnvKeys(env, form.protocol).filter(key => {
    if (['VPN_SERVICE_PROVIDER', 'VPN_TYPE', 'AUTO_SERVER'].includes(key)) return false
    if (!providerMode) return true
    if (key === 'WIREGUARD_PRIVATE_KEY') return true
    if (key === 'WIREGUARD_ADDRESSES') return !['protonvpn', 'nordvpn'].includes(form.provider)
    return key === 'WIREGUARD_PRESHARED_KEY' && form.provider === 'airvpn'
  })
  const customFields = Object.keys(env).filter(key => !knownFieldSet.has(key))
  const wireguardFields = knownFields.filter(key => !['WIREGUARD_ENDPOINT_IP', 'WIREGUARD_ENDPOINT_PORT'].includes(key))
  const optionalWireguardFields = wireguardFields.filter(key => !wireguardRequiredFields.includes(key))

  const updateEnvFields = (updates: Record<string, string>) => {
    setForm(f => {
      const next = { ...parseEnvYamlBlock(f.environment_yaml), ...updates }
      next.VPN_TYPE ||= f.protocol
      return { ...f, environment_yaml: stringifyEnvYamlBlock(next, f.protocol) }
    })
    setLocalError('')
  }

  const renameEnvField = (oldKey: string, rawKey: string) => {
    const newKey = normalizeEnvKey(rawKey)
    if (!newKey || newKey === oldKey) return
    const next = parseEnvYamlBlock(form.environment_yaml)
    const value = next[oldKey] ?? ''
    delete next[oldKey]
    next[newKey] = value
    if (!next.VPN_TYPE) next.VPN_TYPE = form.protocol
    setForm(f => ({ ...f, environment_yaml: stringifyEnvYamlBlock(next, f.protocol) }))
  }

  const removeEnvField = (key: string) => {
    const next = parseEnvYamlBlock(form.environment_yaml)
    delete next[key]
    if (!next.VPN_TYPE) next.VPN_TYPE = form.protocol
    setForm(f => ({ ...f, environment_yaml: stringifyEnvYamlBlock(next, f.protocol) }))
  }

  const addEnvField = () => {
    const next = parseEnvYamlBlock(form.environment_yaml)
    next[nextCustomEnvKey(next)] = ''
    if (!next.VPN_TYPE) next.VPN_TYPE = form.protocol
    setForm(f => ({ ...f, environment_yaml: stringifyEnvYamlBlock(next, f.protocol) }))
  }

  const handleImportFile = async (event: ChangeEvent<HTMLInputElement>) => {
    const file = event.currentTarget.files?.[0]
    if (!file) return
    event.currentTarget.value = ''
    setImporting(true)
    setImportFeedback(null)
    let content: string
    try {
      content = await file.text()
    } catch {
      setImportFeedback({ type: 'error', text: `Could not read ${file.name}. Choose the file again.` })
      return
    } finally {
      setImporting(false)
    }
    if (!content.trim()) {
      setImportFeedback({ type: 'error', text: `${file.name} is empty.` })
      return
    }
    if (file.name.toLowerCase().endsWith('.ovpn') || /^\s*(client|remote|proto)\s/m.test(content)) {
      setForm(f => ({ ...f, protocol: 'openvpn', runtime: 'sing-box', provider: 'custom', country: '', city: '', auto_server: false, openvpn_profile: content }))
      setLocalError('')
      setImportFeedback({ type: 'success', text: `Imported ${file.name} as an OpenVPN profile.` })
      return
    }
    let importedEnv: Record<string, string>
    try {
      importedEnv = /^\s*\[\s*(interface|peer)\s*\]/im.test(content)
        ? parseWireguardConfig(content)
        : parseEnvYamlBlock(content)
    } catch (err) {
      setImportFeedback({ type: 'error', text: (err as Error).message })
      return
    }
    if (!wireguardRequiredFields.some(key => importedEnv[key])) {
      setImportFeedback({ type: 'error', text: 'Choose a WireGuard client profile or a file with WireGuard connection variables.' })
      return
    }
    const protocol = 'wireguard'
    importedEnv.VPN_SERVICE_PROVIDER = 'custom'
    importedEnv.VPN_TYPE = 'wireguard'
    importedEnv = normalizeWireguardEndpoint(importedEnv)
    setForm(f => ({ ...f, protocol, runtime: 'sing-box', provider: 'custom', country: '', city: '', auto_server: false,
      environment_yaml: stringifyEnvYamlBlock(importedEnv, protocol) }))
    setLocalError('')
    const missing = wireguardRequiredFields.filter(key => !importedEnv[key])
    setImportFeedback(missing.length ? {
      type: 'warning', text: `Imported ${file.name}. Before saving, fill in ${missing.map(key => envLabels[key].toLowerCase()).join(', ')}.`,
    } : { type: 'success', text: `Imported ${file.name}. Review the settings before saving.` })
  }

  useEffect(() => {
    if (!exit || !configData?.config_yaml) return
    if (configData.protocol === 'socks5' || configData.protocol === 'http') {
      setProxyType(configData.protocol)
      const p = configData.proxy
      if (p) setProxy({ server: p.server, port: String(p.port), username: p.username ?? '', password: p.password ?? '' })
      return
    }
    if (configData.protocol === 'openvpn') {
      setForm(f => ({ ...f, name: exit.name, enabled: exit.enabled, protocol: 'openvpn', runtime: exit.runtime,
        provider: exit.provider, country: exit.country, city: exit.city,
        auto_server: configData.auto_server,
        openvpn_profile: configData.openvpn_profile ?? '', openvpn_user: configData.openvpn_user ?? '', openvpn_password: configData.openvpn_password ?? '',
        openvpn_cert: configData.openvpn_cert ?? '', openvpn_key: configData.openvpn_key ?? '',
        openvpn_key_passphrase: configData.openvpn_key_passphrase ?? '' }))
      setLocalError('')
      return
    }
    const environmentYaml = extractEnvironmentBlock(configData.config_yaml)
    const env = parseEnvYamlBlock(environmentYaml)
    const protocol = env.VPN_TYPE === 'openvpn' ? 'openvpn' : 'wireguard'
    setForm(f => ({ ...f, name: exit.name, enabled: exit.enabled, protocol, runtime: exit.runtime,
      provider: exit.provider, country: exit.country, city: exit.city, auto_server: configData.auto_server,
      environment_yaml: stringifyEnvYamlBlock(env, protocol) }))
    setLocalError('')
  }, [configData, exit])

  const handleSubmit = () => {
    if (loading || importing || configLoading || configError) return
    if (proxyType) {
      const port = Number(proxy.port)
      if (!form.name.trim() || !proxy.server.trim()) return setLocalError('Enter an exit name and proxy server')
      if (!/^\d+$/.test(proxy.port) || port < 1 || port > 65535) return setLocalError('Enter a port from 1 to 65535')
      if (Boolean(proxy.username) !== Boolean(proxy.password)) return setLocalError('Enter both credentials or leave both blank')
      setLocalError('')
      onSubmit({ name: form.name.trim(), enabled: form.enabled, provider: 'custom', runtime: 'sing-box',
        protocol: proxyType, proxy: { ...proxy, server: proxy.server.trim(), port } })
      return
    }
    const environmentYaml = form.protocol === 'wireguard' && !providerMode
      ? stringifyEnvYamlBlock(normalizeWireguardEndpoint(env), 'wireguard')
      : form.environment_yaml
    const err = validateExitForm(form.name, providerMode, form.protocol, environmentYaml, form.openvpn_profile, form.provider, form.country, form.city,
      form.openvpn_user, form.openvpn_password, form.openvpn_cert, form.openvpn_key, form.openvpn_key_passphrase)
    if (err) { setLocalError(err); return }
    setLocalError('')
    if (providerMode) {
      const credentials = parseEnvYamlBlock(form.environment_yaml)
      onSubmit({ name: form.name, enabled: form.enabled, runtime: 'sing-box', protocol: form.protocol,
        provider: form.provider, country: form.country, city: form.city, auto_server: true,
        ...(form.protocol === 'wireguard' ? {
          wireguard_private_key: credentials.WIREGUARD_PRIVATE_KEY ?? '',
          wireguard_addresses: credentials.WIREGUARD_ADDRESSES ?? '',
          wireguard_preshared_key: credentials.WIREGUARD_PRESHARED_KEY ?? '',
        } : {
          openvpn_user: form.openvpn_user, openvpn_password: form.openvpn_password,
          openvpn_cert: form.openvpn_cert, openvpn_key: form.openvpn_key, openvpn_key_passphrase: form.openvpn_key_passphrase,
        }),
      })
      return
    }
    if (form.protocol === 'openvpn') {
      onSubmit({ name: form.name, enabled: form.enabled, runtime: 'sing-box', protocol: 'openvpn',
        provider: form.provider, country: form.country, city: form.city,
        auto_server: form.auto_server,
        openvpn_profile: form.openvpn_profile, openvpn_user: form.openvpn_user, openvpn_password: form.openvpn_password })
      return
    }
    onSubmit({ name: form.name, enabled: form.enabled, runtime: 'sing-box', config_yaml: buildComposeYaml(form.enabled, environmentYaml) })
  }

  const displayError = localError || error

  const selectLocation = (provider: string, country: string, city: string) => {
    const auto_server = provider !== 'custom' && provider !== ''
    const next = parseEnvYamlBlock(form.environment_yaml)
    next.VPN_SERVICE_PROVIDER = provider
    next.SERVER_COUNTRIES = country
    next.SERVER_CITIES = city
    next.AUTO_SERVER = String(auto_server)
    setForm(f => ({ ...f, provider, country, city, auto_server, runtime: 'sing-box',
      environment_yaml: stringifyEnvYamlBlock(next, 'wireguard') }))
    setLocalError('')
    setImportFeedback(null)
  }

  const renderWireguardField = (key: string) => {
    const id = `${formId}-${key}`
    const required = providerMode || wireguardRequiredFields.includes(key)
    const secret = key === 'WIREGUARD_PRIVATE_KEY' || key === 'WIREGUARD_PRESHARED_KEY'
    const hint = wireguardFieldHints[key]
    return (
      <div key={key}>
        <label className="label" htmlFor={id}>{envLabels[key] ?? key}{required && ' *'}</label>
        <input
          id={id}
          className="input font-mono text-xs"
          type={secret ? 'password' : 'text'}
          autoComplete={secret ? 'new-password' : 'off'}
          spellCheck={false}
          aria-required={required}
          aria-describedby={hint ? `${id}-hint` : undefined}
          value={env[key] ?? ''}
          placeholder={key === 'WIREGUARD_ADDRESSES' ? '10.2.0.2/32' : undefined}
          onChange={e => updateEnvFields({ [key]: e.target.value })}
        />
        {hint && <p className="mt-1.5 text-xs text-slate-600" id={`${id}-hint`}>{hint}</p>}
      </div>
    )
  }

  const splitEndpointInput = (value: string) => {
    const { host, port } = parseWireguardEndpoint(value)
    if (!port && host === value.trim()) return false
    updateEnvFields({ WIREGUARD_ENDPOINT_IP: host, ...(port && { WIREGUARD_ENDPOINT_PORT: port }) })
    return true
  }

  return (
    <ExitDialog titleId={`${formId}-title`} onClose={onClose} busy={loading || importing}>
      <form className="bg-white border border-slate-200 rounded-2xl shadow-2xl flex flex-col max-h-[90vh]" noValidate
        onSubmit={event => { event.preventDefault(); handleSubmit() }}>
        {/* Header */}
        <div className="flex items-center justify-between px-5 py-4 border-b border-slate-200 flex-shrink-0">
          <h3 className="font-semibold text-slate-950" id={`${formId}-title`}>{exit ? 'Edit Exit' : 'New Exit'}</h3>
          <button type="button" className="btn-ghost p-1" aria-label="Close exit form" disabled={loading || importing} onClick={onClose}><X size={16} /></button>
        </div>

        {/* Body */}
        <div className="p-5 space-y-4 overflow-y-auto flex-1">
          {configLoading && <p className="text-xs text-slate-600" role="status">Loading current configuration…</p>}
          {configError && <div className="text-sm text-red-700" role="alert">
            Could not load the current configuration.
            <button type="button" className="btn-secondary ml-2 text-xs" onClick={() => void reloadConfig()}>Retry</button>
          </div>}
          {/* Name + enabled */}
          <div className="grid grid-cols-2 gap-4">
            <div>
              <label className="label" htmlFor={`${formId}-name`}>Exit Name *</label>
              <input
                id={`${formId}-name`}
                className="input"
                placeholder="us"
                autoFocus
                aria-required="true"
                value={form.name}
                onChange={e => { setForm(f => ({ ...f, name: e.target.value })); setLocalError('') }}
              />
            </div>
            <div className="flex items-end pb-1">
              <label className="flex items-center gap-2 cursor-pointer select-none">
                <input type="checkbox" role="switch" className="peer sr-only" checked={form.enabled}
                  onChange={e => setForm(f => ({ ...f, enabled: e.target.checked }))} />
                <span aria-hidden="true" className="relative h-6 w-10 rounded-full bg-slate-300 transition-colors
                  before:absolute before:left-1 before:top-1 before:h-4 before:w-4 before:rounded-full before:bg-white before:shadow before:transition-transform
                  peer-checked:bg-indigo-600 peer-checked:before:translate-x-4 peer-focus-visible:ring-2 peer-focus-visible:ring-indigo-400" />
                <span className="text-sm text-slate-700">Enabled</span>
              </label>
            </div>
          </div>

          {/* Protocol */}
          <div>
            <label className="label">Exit protocol</label>
            <div className="flex flex-wrap gap-2">
              <button
                type="button"
                className={!proxyType && form.protocol === 'wireguard' ? 'btn-primary' : 'btn-secondary'}
                aria-pressed={!proxyType && form.protocol === 'wireguard'}
                onClick={() => {
                  setProxyType(null)
                  if (!proxyType && form.protocol === 'wireguard') return
                  setLocalError('')
                  setImportFeedback(null)
                  setForm(f => ({
                    ...f, protocol: 'wireguard', runtime: 'sing-box', provider: 'custom', country: '', city: '', auto_server: false,
                    environment_yaml: stringifyEnvYamlBlock({ ...parseEnvYamlBlock(convertEnvironmentBlock(f.environment_yaml, 'wireguard')),
                      VPN_SERVICE_PROVIDER: 'custom', SERVER_COUNTRIES: '', SERVER_CITIES: '', AUTO_SERVER: 'false' }, 'wireguard'),
                  }))
                }}
              >
                <Wifi size={14} /> WireGuard
              </button>
              <button type="button" className={!proxyType && form.protocol === 'openvpn' ? 'btn-primary' : 'btn-secondary'} aria-pressed={!proxyType && form.protocol === 'openvpn'}
                onClick={() => {
                  setProxyType(null)
                  if (!proxyType && form.protocol === 'openvpn') return
                  setLocalError('')
                  setImportFeedback(null)
                  setForm(f => ({ ...f, protocol: 'openvpn', runtime: 'sing-box', provider: 'custom', country: '', city: '', auto_server: false }))
                }}>
                <Shield size={14} /> OpenVPN
              </button>
              {(['socks5', 'http'] as const).map(type => (
                <button key={type} type="button" aria-pressed={proxyType === type}
                  className={proxyType === type ? 'btn-primary' : 'btn-secondary'}
                  onClick={() => { setProxyType(type); setLocalError(''); setImportFeedback(null) }}>
                  {type === 'socks5' ? 'SOCKS5' : 'HTTP CONNECT'}
                </button>
              ))}
            </div>
          </div>

          {proxyType ? <section className="space-y-3">
            <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
              {(['server', 'port', 'username', 'password'] as const).map(key => (
                <label key={key} className="block">
                  <span className="label">{{ server: 'Proxy host *', port: 'Port *', username: 'Username', password: 'Password' }[key]}</span>
                  <input className="input" type={key === 'password' ? 'password' : 'text'}
                    autoComplete={key === 'password' ? 'new-password' : 'off'}
                    inputMode={key === 'port' ? 'numeric' : undefined}
                    placeholder={key === 'server' ? 'proxy.example.org' : key === 'port' ? (proxyType === 'http' ? '8080' : '1080') : 'Optional'}
                    value={proxy[key]} onChange={e => {
                      const value = e.currentTarget.value
                      setProxy(prev => ({ ...prev, [key]: value }))
                      setLocalError('')
                    }} />
                </label>
              ))}
            </div>
            <p className="text-xs text-slate-600">Use a trusted private link. Proxy credentials travel without encryption. The proxy must allow HTTPS to 1.1.1.1 for DNS.</p>
          </section> : <>
          {/* Import file */}
          {!providerMode && <div>
            <label className="label" htmlFor={`${formId}-profile`}>Import VPN profile</label>
            <input
              id={`${formId}-profile`}
              className="input text-xs"
              type="file"
              accept=".env,.txt,.conf,.ini,.wg,.ovpn"
              onChange={handleImportFile}
              disabled={importing || configLoading}
              aria-describedby={`${formId}-import-help`}
            />
            <p className="mt-1.5 text-xs text-slate-600" id={`${formId}-import-help`}>WireGuard .conf or an OpenVPN .ovpn with inline certificates.</p>
            {importing && <p role="status" className="mt-1.5 text-xs text-slate-600">Reading profile…</p>}
            {importFeedback && <p role={importFeedback.type === 'error' ? 'alert' : 'status'}
              className={`mt-1.5 break-words text-xs ${importFeedback.type === 'success' ? 'text-green-700' : importFeedback.type === 'warning' ? 'text-amber-700' : 'text-red-700'}`}>
              {importFeedback.text}
            </p>}
          </div>}

          {/* Environment fields */}
          <ProviderLocationPicker protocol={form.protocol} provider={form.provider} country={form.country}
            city={form.city} providerMode={providerMode} onChange={selectLocation} />
          {form.protocol === 'openvpn' ? <div className="space-y-3">
            {!providerMode && <div>
              <label className="label" htmlFor="exits-openvpn-profile">OpenVPN profile *</label>
              <textarea id="exits-openvpn-profile" className="input font-mono text-xs min-h-[180px]" value={form.openvpn_profile}
                placeholder={'client\ndev tun\nremote 203.0.113.10 1194\n<ca>\n...\n</ca>'}
                onChange={e => setForm(f => ({ ...f, openvpn_profile: e.target.value }))} />
              <p className="text-xs text-slate-500 mt-1">Embed CA, client certificate, and keys in the profile. External file paths are not supported.</p>
            </div>}
            {(!providerMode || !['airvpn', 'vpnsecure'].includes(form.provider)) && <div><label className="label" htmlFor="exits-openvpn-username">OpenVPN username {!providerMode ? '(if required)' : '*'}</label><input id="exits-openvpn-username" className="input" value={form.openvpn_user}
              onChange={e => setForm(f => ({ ...f, openvpn_user: e.target.value }))} /></div>}
            {(!providerMode || !['airvpn', 'vpnsecure'].includes(form.provider)) && <div><label className="label" htmlFor="exits-openvpn-password">OpenVPN password {!providerMode || form.provider === 'ivpn' ? '(if required)' : '*'}</label><input id="exits-openvpn-password" className="input" type="password" value={form.openvpn_password}
              onChange={e => setForm(f => ({ ...f, openvpn_password: e.target.value }))} /></div>}
            {providerMode && ['airvpn', 'cyberghost', 'vpnsecure', 'vpn unlimited'].includes(form.provider) && <>
              <div><label className="label" htmlFor="exits-client-certificate">Client certificate *</label><textarea id="exits-client-certificate" className="input font-mono text-xs min-h-24" value={form.openvpn_cert}
                placeholder="Paste PEM certificate" onChange={e => setForm(f => ({ ...f, openvpn_cert: e.target.value }))} /></div>
              <div><label className="label" htmlFor="exits-openvpn-key">{form.provider === 'vpnsecure' ? 'Encrypted client key *' : 'Client key *'}</label><textarea id="exits-openvpn-key" className="input font-mono text-xs min-h-24" value={form.openvpn_key}
                placeholder="Paste PEM private key" onChange={e => setForm(f => ({ ...f, openvpn_key: e.target.value }))} /></div>
              <div><label className="label" htmlFor="exits-key-passphrase">Key passphrase {form.provider === 'vpnsecure' ? '*' : '(if encrypted)'}</label><input id="exits-key-passphrase" className="input" type="password" value={form.openvpn_key_passphrase}
                onChange={e => setForm(f => ({ ...f, openvpn_key_passphrase: e.target.value }))} /></div>
            </>}
          </div> : <section aria-labelledby={`${formId}-wireguard`}>
            <h4 className="label" id={`${formId}-wireguard`}>WireGuard connection</h4>
            <div className="space-y-3 bg-slate-100 rounded-xl p-4 border border-slate-200">
              {!providerMode && <div>
                <div className="grid gap-3 sm:grid-cols-[minmax(0,1fr)_7rem]">
                  <div>
                    <label className="label" htmlFor={`${formId}-endpoint`}>Endpoint address *</label>
                    <input
                      id={`${formId}-endpoint`}
                      className="input font-mono text-xs"
                      aria-required="true"
                      aria-describedby={`${formId}-endpoint-help`}
                      autoCapitalize="none"
                      autoComplete="off"
                      spellCheck={false}
                      placeholder="vpn.example.com"
                      value={env.WIREGUARD_ENDPOINT_IP ?? ''}
                      onChange={e => updateEnvFields({ WIREGUARD_ENDPOINT_IP: e.target.value })}
                      onPaste={e => { if (splitEndpointInput(e.clipboardData.getData('text/plain'))) e.preventDefault() }}
                      onBlur={e => splitEndpointInput(e.currentTarget.value)}
                    />
                  </div>
                  <div>
                    <label className="label" htmlFor={`${formId}-port`}>UDP port *</label>
                    <input id={`${formId}-port`} className="input font-mono text-xs" inputMode="numeric"
                      aria-required="true" placeholder="51820" value={env.WIREGUARD_ENDPOINT_PORT ?? ''}
                      onChange={e => updateEnvFields({ WIREGUARD_ENDPOINT_PORT: e.target.value })} />
                  </div>
                </div>
                <p className="mt-1.5 text-xs text-slate-600" id={`${formId}-endpoint-help`}>
                  Use an IP address or DDNS hostname. Paste <code>vpn.example.com:51820</code> or <code>[2001:db8::1]:51820</code> to fill both fields.
                </p>
              </div>}
              {wireguardFields.filter(key => providerMode || wireguardRequiredFields.includes(key)).map(renderWireguardField)}
              {!providerMode && <details className="border-t border-slate-200 pt-3">
                <summary className="cursor-pointer rounded font-medium text-sm text-slate-700 hover:text-slate-950">
                  Advanced settings
                </summary>
                <div className="mt-3 space-y-3">
                  {optionalWireguardFields.map(renderWireguardField)}
                  {customFields.map(key => (
                    <div key={key} className="grid grid-cols-[minmax(0,0.9fr)_minmax(0,1fr)_auto] gap-2 items-end">
                      <div>
                        <label className="label" htmlFor={`${formId}-${key}-custom-key`}>Key</label>
                        <input id={`${formId}-${key}-custom-key`} className="input font-mono text-xs" defaultValue={key}
                          onBlur={e => renameEnvField(key, e.target.value)} />
                      </div>
                      <div>
                        <label className="label" htmlFor={`${formId}-${key}-custom-value`}>Value</label>
                        <input id={`${formId}-${key}-custom-value`} className="input font-mono text-xs"
                          type={key.includes('PASSWORD') || key.includes('PRIVATE_KEY') ? 'password' : 'text'}
                          value={env[key] ?? ''}
                          onChange={e => updateEnvFields({ [key]: e.target.value })} />
                      </div>
                      <button type="button" className="btn-ghost p-2 mb-0.5 text-red-700 hover:text-red-700 hover:bg-red-50"
                        onClick={() => removeEnvField(key)} aria-label={`Remove ${key}`} title="Remove variable">
                        <Trash2 size={13} />
                      </button>
                    </div>
                  ))}
                  <button type="button" className="btn-secondary text-xs" onClick={addEnvField}>
                    <Plus size={13} /> Add Variable
                  </button>
                </div>
              </details>}
            </div>
            {providerMode && <p className="text-xs text-slate-600 mt-1.5">The provider catalog supplies the server endpoint and port.</p>}
          </section>}

          </>}

          {/* Configuration preview toggle */}
          {!proxyType && form.protocol === 'wireguard' && <div>
            <button
              type="button"
              className="btn-ghost text-xs"
              aria-expanded={showPreview}
              onClick={() => setShowPreview(v => !v)}
            >
              {showPreview ? 'Hide' : 'Show'} Configuration Preview
            </button>
            {showPreview && (
              <pre className="mt-2 input min-h-[140px] font-mono text-xs text-slate-600 whitespace-pre-wrap">
                {buildComposeYaml(form.enabled, form.environment_yaml)}
              </pre>
            )}
          </div>}

        </div>

        {/* Footer */}
        <div className="space-y-3 px-5 py-4 border-t border-slate-200 flex-shrink-0">
          {displayError && <p role="alert" className="text-red-700 text-sm bg-red-50 border border-red-200 px-3 py-2.5 rounded-xl">
            {displayError}
          </p>}
          <div className="flex justify-end gap-2">
            <button type="button" className="btn-secondary" disabled={loading || importing} onClick={onClose}>Cancel</button>
            <button type="submit" className="btn-primary" disabled={loading || importing || configLoading || Boolean(configError)}>
              {loading ? 'Saving...' : exit ? 'Update Exit' : 'Create Exit'}
            </button>
          </div>
        </div>
      </form>
    </ExitDialog>
  )
}
