import assert from 'node:assert/strict'
import test from 'node:test'
import {
  parseWireguardConfig, stringifyEnvYamlBlock, buildComposeYaml, extractEnvironmentBlock,
  parseEnvYamlBlock, parseWireguardEndpoint, validateExitForm,
} from '../src/pages/exits/config.ts'

test('WireGuard configuration round-trips IPv6 and padded values', () => {
  const input = '[Interface]\nAddress=10.0.0.2/32\nPrivateKey=fixture=\n[Peer]\nPublicKey=other=\nEndpoint=[2001:db8::10]:51820'
  const env = parseWireguardConfig(input)
  const yaml = buildComposeYaml(true, stringifyEnvYamlBlock(env, 'wireguard'))
  const parsed = parseEnvYamlBlock(extractEnvironmentBlock(yaml))
  assert.equal(parsed.WIREGUARD_ENDPOINT_IP, '2001:db8::10')
  assert.equal(parsed.WIREGUARD_ENDPOINT_PORT, '51820')
  assert.equal(parsed.WIREGUARD_PRIVATE_KEY, 'fixture=')
  assert.equal(parsed.WIREGUARD_PUBLIC_KEY, 'other=')
  assert.deepEqual(parseWireguardEndpoint('vpn.example.com:123'), { host: 'vpn.example.com', port: '123' })
})

test('multiple peers are rejected rather than silently merged', () => {
  assert.throws(() => parseWireguardConfig('[Peer]\n[Peer]'), /multiple peers/)
})

test('OpenVPN requires a profile in custom mode and credentials for a provider', () => {
  const validate = (providerMode, profile, name, password) => validateExitForm(
    'office', providerMode, 'openvpn', '', profile, providerMode ? 'provider' : 'custom',
    'Japan', '', name, password, '', '', '',
  )
  assert.match(validate(false, '', '', ''), /profile/)
  assert.equal(validate(false, 'fixture', '', ''), '')
  assert.match(validate(true, '', 'user', ''), /password/)
  assert.equal(validate(true, '', 'user', 'fixture'), '')
})
