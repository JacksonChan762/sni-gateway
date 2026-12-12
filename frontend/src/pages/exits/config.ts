const customWireguardOrder = [
  'VPN_SERVICE_PROVIDER', 'VPN_TYPE',
  'AUTO_SERVER',
  'WIREGUARD_ENDPOINT_IP', 'WIREGUARD_ENDPOINT_PORT',
  'WIREGUARD_PUBLIC_KEY', 'WIREGUARD_PRIVATE_KEY',
  'WIREGUARD_PRESHARED_KEY', 'WIREGUARD_ADDRESSES',
  'WIREGUARD_DNS', 'WIREGUARD_ALLOWED_IPS',
  'WIREGUARD_MTU', 'WIREGUARD_PERSISTENT_KEEPALIVE_INTERVAL',
]
export const wireguardRequiredFields = [
  'WIREGUARD_ENDPOINT_IP', 'WIREGUARD_ENDPOINT_PORT',
  'WIREGUARD_PUBLIC_KEY', 'WIREGUARD_PRIVATE_KEY', 'WIREGUARD_ADDRESSES',
]
const openvpnOrder = [
  'VPN_SERVICE_PROVIDER', 'VPN_TYPE', 'SERVER_COUNTRIES', 'SERVER_CITIES',
  'OPENVPN_USER', 'OPENVPN_PASSWORD',
]
export const envLabels: Record<string, string> = {
  VPN_SERVICE_PROVIDER: 'VPN Provider',
  VPN_TYPE: 'Protocol',
  AUTO_SERVER: 'Select server automatically',
  SERVER_COUNTRIES: 'Country',
  SERVER_CITIES: 'City',
  WIREGUARD_ENDPOINT_IP: 'Endpoint address',
  WIREGUARD_ENDPOINT_PORT: 'UDP port',
  WIREGUARD_PUBLIC_KEY: 'Server public key',
  WIREGUARD_PRIVATE_KEY: 'Client private key',
  WIREGUARD_PRESHARED_KEY: 'Pre-shared key',
  WIREGUARD_ADDRESSES: 'Tunnel addresses',
  WIREGUARD_DNS: 'VPN DNS',
  WIREGUARD_ALLOWED_IPS: 'Allowed IPs',
  WIREGUARD_MTU: 'MTU (bytes)',
  WIREGUARD_PERSISTENT_KEEPALIVE_INTERVAL: 'Persistent keepalive (seconds)',
  OPENVPN_USER: 'OpenVPN Username',
  OPENVPN_PASSWORD: 'OpenVPN Password',
}
export const wireguardFieldHints: Record<string, string> = {
  WIREGUARD_MTU: 'Default is 1408. Try a lower value if large transfers stall.',
  WIREGUARD_PERSISTENT_KEEPALIVE_INTERVAL: 'Off by default. Try 25 seconds if the tunnel drops while idle behind NAT.',
}

export function getOrderedEnvKeys(env: Record<string, string>, protocol: 'wireguard' | 'openvpn') {
  if (protocol === 'openvpn') return openvpnOrder
  return customWireguardOrder
}

export function parseEnvYamlBlock(input: string): Record<string, string> {
  const result: Record<string, string> = {}
  for (const rawLine of input.split('\n')) {
    const line = rawLine.trim()
    if (!line || line.startsWith('#')) continue
    const idx = line.includes('=') ? line.indexOf('=') : line.indexOf(':')
    if (idx === -1) continue
    const key = line.slice(0, idx).trim()
    let value = line.slice(idx + 1).trim()
    if ((value.startsWith('"') && value.endsWith('"')) ||
        (value.startsWith("'") && value.endsWith("'"))) {
      value = value.slice(1, -1)
    }
    result[key] = value
  }
  return result
}

export function stringifyEnvYamlBlock(
  env: Record<string, string>,
  protocol: 'wireguard' | 'openvpn'
) {
  const order = getOrderedEnvKeys(env, protocol)
  const orderedKeys = new Set(order)
  const extraKeys = Object.keys(env).filter(key => !orderedKeys.has(key))
  return [...order, ...extraKeys].map(key => `${key}=${env[key] ?? ''}`).join('\n') + '\n'
}

export function convertEnvironmentBlock(
  input: string,
  protocol: 'wireguard' | 'openvpn'
) {
  const env = parseEnvYamlBlock(input)
  env.VPN_TYPE = protocol
  return stringifyEnvYamlBlock(env, protocol)
}

function applyCustomWireguardDefaults(env: Record<string, string>) {
  const next = { ...env }
  next.VPN_SERVICE_PROVIDER = 'custom'
  next.VPN_TYPE = 'wireguard'
  for (const key of customWireguardOrder) {
    if (!(key in next)) next[key] = ''
  }
  return next
}

export function buildComposeYaml(enabled: boolean, environmentYaml: string) {
  const envLines = environmentYaml
    .trimEnd()
    .split('\n')
    .filter(Boolean)
    .map(line => `      - ${line.trim()}`)
    .join('\n')
  return `enabled: ${enabled ? 'true' : 'false'}
services:
  singbox:
    environment:
${envLines}
`
}

export function extractEnvironmentBlock(configYaml: string) {
  const lines = configYaml.split('\n')
  const envIndex = lines.findIndex(l => l.trim() === 'environment:')
  if (envIndex === -1) {
    return stringifyEnvYamlBlock({
      VPN_SERVICE_PROVIDER: 'custom', VPN_TYPE: 'wireguard',
      WIREGUARD_ENDPOINT_IP: '', WIREGUARD_ENDPOINT_PORT: '',
      WIREGUARD_PUBLIC_KEY: '', WIREGUARD_PRIVATE_KEY: '', WIREGUARD_ADDRESSES: '',
    }, 'wireguard')
  }
  const envIndent = lines[envIndex].search(/\S/)
  const extracted: string[] = []
  for (let i = envIndex + 1; i < lines.length; i++) {
    const line = lines[i]
    if (!line.trim()) continue
    const indent = line.search(/\S/)
    if (indent <= envIndent) break
    let entry = line.trim()
    if (entry.startsWith('- ')) entry = entry.slice(2).trim()
    if (!entry) continue
    if (!entry.includes('=')) entry = entry.replace(/:\s*/, '=')
    extracted.push(entry)
  }
  return extracted.length > 0 ? extracted.join('\n') + '\n' : ''
}

export function parseWireguardConfig(input: string) {
  const env: Record<string, string> = {
    VPN_SERVICE_PROVIDER: 'custom',
    VPN_TYPE: 'wireguard',
  }
  let section = ''
  let peers = 0

  for (const rawLine of input.split('\n')) {
    const line = rawLine.replace(/[;#].*$/, '').trim()
    if (!line) continue
    const sectionMatch = line.match(/^\[(.+)]$/)
    if (sectionMatch) {
      section = sectionMatch[1].trim().toLowerCase()
      if (section === 'peer' && ++peers > 1) {
        throw new Error('This profile has multiple peers. Import a client profile with one peer.')
      }
      continue
    }

    const [rawKey, ...rawValue] = line.split('=')
    if (!rawKey || rawValue.length === 0) continue
    const key = rawKey.trim().toLowerCase()
    const value = rawValue.join('=').trim()
    if (!value) continue

    if (section === 'interface') {
      if (key === 'privatekey') env.WIREGUARD_PRIVATE_KEY = value
      if (key === 'address') env.WIREGUARD_ADDRESSES = value
      if (key === 'dns') env.WIREGUARD_DNS = value
      if (key === 'mtu') env.WIREGUARD_MTU = value
      continue
    }

    if (section === 'peer') {
      if (key === 'publickey') env.WIREGUARD_PUBLIC_KEY = value
      if (key === 'presharedkey') env.WIREGUARD_PRESHARED_KEY = value
      if (key === 'allowedips') env.WIREGUARD_ALLOWED_IPS = value
      if (key === 'persistentkeepalive') env.WIREGUARD_PERSISTENT_KEEPALIVE_INTERVAL = value
      if (key === 'endpoint') {
        const endpoint = parseWireguardEndpoint(value)
        if (endpoint.host) env.WIREGUARD_ENDPOINT_IP = endpoint.host
        if (endpoint.port) env.WIREGUARD_ENDPOINT_PORT = endpoint.port
      }
    }
  }

  return applyCustomWireguardDefaults(env)
}

export function parseWireguardEndpoint(value: string) {
  const trimmed = value.trim()
  const bracketed = trimmed.match(/^\[([^\[\]]*:[^\[\]]*)\](?::(\d+))?$/)
  if (bracketed) return { host: bracketed[1], port: bracketed[2] ?? '' }
  const hostWithPort = trimmed.match(/^([^:/\s]+):(\d+)$/)
  if (hostWithPort) return { host: hostWithPort[1], port: hostWithPort[2] }
  return { host: trimmed, port: '' }
}

export function normalizeWireguardEndpoint(env: Record<string, string>) {
  const { host, port } = parseWireguardEndpoint(env.WIREGUARD_ENDPOINT_IP ?? '')
  return { ...env, WIREGUARD_ENDPOINT_IP: host, WIREGUARD_ENDPOINT_PORT: port || env.WIREGUARD_ENDPOINT_PORT || '' }
}

export function validateExitForm(
  name: string,
  providerMode: boolean,
  protocol: 'wireguard' | 'openvpn',
  environmentYaml: string,
  openvpnProfile: string,
  provider: string,
  country: string,
  city: string,
  openvpnUser: string,
  openvpnPassword: string,
  openvpnCert: string,
  openvpnKey: string,
  openvpnKeyPassphrase: string
) {
  if (!/^[a-zA-Z0-9][a-zA-Z0-9_-]{0,62}$/.test(name.trim())) return 'Use 1–63 letters, numbers, hyphens, or underscores for the name'
  if (provider !== 'custom' && !country && !city) return 'Choose a country or city for automatic server selection'
  if (protocol === 'openvpn') {
    if (!providerMode) return openvpnProfile.trim() ? '' : 'Import or paste a complete .ovpn profile'
    const needsUser = !['airvpn', 'vpnsecure'].includes(provider)
    if (needsUser && !openvpnUser.trim()) return 'Enter your provider OpenVPN username'
    if (needsUser && !openvpnPassword.trim() && !(provider === 'ivpn' && /^(i|ivpn)-[a-zA-Z0-9]{4}-[a-zA-Z0-9]{4}-[a-zA-Z0-9]{4}$/.test(openvpnUser.trim()))) return 'Enter your provider OpenVPN password'
    if (['airvpn', 'cyberghost', 'vpnsecure', 'vpn unlimited'].includes(provider) && (!openvpnCert.trim() || !openvpnKey.trim())) return 'This provider also requires your OpenVPN client certificate and key'
    if (provider === 'vpnsecure' && !openvpnKeyPassphrase.trim()) return 'VPN Secure requires the encrypted key passphrase'
    return ''
  }
  const env = parseEnvYamlBlock(environmentYaml)
  if (!providerMode) {
    const missing = wireguardRequiredFields.find(key => !env[key])
    if (missing) return `Enter the ${envLabels[missing].toLowerCase()}.`
    const port = env.WIREGUARD_ENDPOINT_PORT
    if (!/^\d+$/.test(port) || Number(port) < 1 || Number(port) > 65535) return 'Enter a UDP port from 1 to 65535.'
    return ''
  }
  if (!env.WIREGUARD_PRIVATE_KEY) return 'Enter the WireGuard client private key.'
  if (!['protonvpn', 'nordvpn'].includes(provider) && !env.WIREGUARD_ADDRESSES) return 'Enter the tunnel addresses required by this provider.'
  if (provider === 'airvpn' && !env.WIREGUARD_PRESHARED_KEY) return 'Enter the pre-shared key required by AirVPN.'
  return ''
}

export function normalizeEnvKey(key: string) {
  return key.trim().toUpperCase().replace(/[^A-Z0-9_]/g, '_')
}

export function nextCustomEnvKey(env: Record<string, string>) {
  let key = 'CUSTOM_KEY'
  let i = 2
  while (Object.prototype.hasOwnProperty.call(env, key)) {
    key = `CUSTOM_KEY_${i}`
    i += 1
  }
  return key
}
