// Run after npm run build. All requests are fulfilled in-process.
const { chromium } = require('playwright-core')
const { resolve, sep } = require('node:path')
const assert = require('node:assert/strict')
const { mkdirSync } = require('node:fs')

const root = resolve(__dirname, '../../backend/public')
const origin = 'http://gateway.test'
const exits = ['Tokyo', 'Hong Kong', 'Amsterdam', 'Seattle'].map((name, i) => ({
  id: i + 1, name, provider: 'custom', protocol: i === 2 ? 'openvpn' : 'wireguard',
  public_ip: '192.0.2.' + (i + 1), enabled: true, runtime: 'sing-box',
  country: ['Japan', 'Hong Kong', 'Netherlands', 'United States'][i],
  status: ['running', 'running', 'unhealthy', 'stopped'][i],
}))
const last = { id: 2, version: 'v042', status: 'success', message: 'Routes published', created_at: '2026-12-11T13:00:00Z' }
const rule = { id: 1, pattern: 'example.com', type: 'suffix', exit_id: 1, exit: exits[0], enabled: true, priority: 10 }
const fixtures = {
  '/stats': { rule_count: 172, sub_count: 1, running_exit_count: 2, exit_count: 4, last_publish: last,
    tls: { active: 316, limit: 1024, rejected: 0 } },
  '/publish/status': { pending: false },
  '/exits': exits,
  '/rules': { total: 1, rules: [rule] },
  '/rule-folders': [],
  '/access-control': {
    revision: 2, mode: 'protected', counts: { allowed: 467, denied: 13 }, geoip: { state: 'ready' },
    settings: { enabled: true, manual_ip_allowlist: [{ network: '192.0.2.0/24', description: 'Example' }],
      country_filter: { enabled: false }, allowed_countries: [] },
  },
  '/publish/revisions': [{ id: '1234567890123456789-abcd1234', created_at: last.created_at }],
  '/publish/history': [last],
  '/subscriptions': [{ id: 1, name: 'Media routes', url: 'https://example.org/domains/test.list',
    enabled: true, rule_count: 83, interval_minutes: 360, last_sync_status: 'success',
    last_sync_at: last.created_at, exit: exits[0] }],
  '/providers': { providers: [] },
  '/rules/test': { host: 'example.com', matched: true, rule, exit: exits[0] },
  '/exits/1/logs': { logs: 'Sample logs' },
}
const pages = [
  ['login', '/', '#username'], ['overview', '/', '.inventory li'], ['exits', '/exits', 'article'],
  ['rules', '/rules', 'tbody td'], ['subscriptions', '/subscriptions', '.source-row'],
  ['publish', '/publish', 'tbody td'], ['access', '/access-control', '.policy-editor'],
]

async function check() {
  mkdirSync('screenshots', { recursive: true })
  const browser = await chromium.launch({ channel: 'chrome' })
  try {
    const page = await browser.newPage({ locale: 'en-US', reducedMotion: 'reduce' })
    page.setDefaultTimeout(6000)
    const errors = []
    const approvals = []
    const digest = 'a'.repeat(64)
    page.on('pageerror', error => errors.push(error.message))
    await page.route('**/*', async route => {
      const request = route.request()
      const url = new URL(request.url())
      if (url.origin !== origin) return route.abort()
      const path = url.pathname
      if (path.startsWith('/api/')) {
        const key = path.slice(4)
        if (key === '/rules/test' && request.postDataJSON().host === 'new.example.net:443') {
          return route.fulfill({ json: { matched: false, host: 'new.example.net' } })
        }
        if (key === '/rules/test' && request.postDataJSON().host === 'sub.example.com') {
          return route.fulfill({ json: { ...fixtures['/rules/test'], host: 'sub.example.com',
            rule: { ...rule, id: 1000 } } })
        }
        if (key === '/rules' && url.searchParams.get('q') === rule.pattern) {
          assert.equal(url.searchParams.get('source'), 'manual')
          const page = Number(url.searchParams.get('page'))
          const limit = Number(url.searchParams.get('limit'))
          // Higher-priority partial matches push the actual rule onto page two.
          const rules = page === 1 ? Array.from({ length: limit }, (_, i) => ({
            ...rule, id: i + 2, pattern: i + '.' + rule.pattern, priority: 20,
          })) : page === 2 ? [rule] : []
          return route.fulfill({ json: { page, limit, total: limit + 1, rules } })
        }
        if (key === '/rules/1' && request.method() === 'PUT') {
          assert.equal(request.postDataJSON().exit_id, 2)
          rule.exit_id = 2
          rule.exit = exits[1]
          fixtures['/rules/test'].exit = exits[1]
          return route.fulfill({ json: rule })
        }
        if (key === '/subscriptions/1/sync' && request.method() === 'POST') {
          const header = request.headers()['x-confirm-subscription-sha256']
          approvals.push(header)
          if (!header) return route.fulfill({ status: 409, json: { sha256: digest, before: 100, after: 3 } })
          return route.fulfill({ json: { message: 'sync completed' } })
        }
        if (!Object.hasOwn(fixtures, key) || (request.method() !== 'GET' && key !== '/rules/test')) {
          errors.push(request.method() + ' ' + key)
          return route.abort()
        }
        return route.fulfill({ json: fixtures[key] })
      }
      const file = resolve(root, request.isNavigationRequest() ? 'index.html' : '.' + path)
      if (!file.startsWith(root + sep)) return route.abort()
      return route.fulfill({ path: file })
    })
    for (const width of [1366, 390, 320]) {
      rule.exit_id = 1
      rule.exit = exits[0]
      fixtures['/rules/test'].exit = exits[0]
      await page.setViewportSize({ width, height: 960 })
      for (const [name, path, ready] of pages) {
        await page.goto(origin + path)
        await page.locator(ready).first().waitFor()
        assert.equal(await page.evaluate(() => [document.documentElement, document.querySelector('main')]
          .every(el => el.scrollWidth <= el.clientWidth + 1)), true, name + ' overflow at ' + width)
        if (width !== 320) await page.screenshot({ path: 'screenshots/' + name + '-' + width + '.png' })
        if (name === 'login') {
          await page.evaluate(() => {
            localStorage.sni_token = 'fixture'
            localStorage.sni_username = 'admin'
            localStorage.sni_expires_at = String(Date.now() + 600000)
          })
        } else if (name === 'overview') {
          await page.keyboard.press('Control+k')
          await page.getByLabel('Search pages').fill('rules')
          await page.locator('.picker a').getByText('Rules').waitFor()
          await page.keyboard.press('ArrowDown')
          await page.locator('.picker a:focus').waitFor()
          await page.keyboard.press('Escape')
          await page.locator('.routing-map').getByRole('button', { name: /Running/ }).click()
          await page.getByText('Show all exits').waitFor()
          assert.equal(await page.locator('.inventory li').count(), 2)
          await page.getByText('Show all exits').click()
          await page.getByRole('button', { name: '1 unhealthy' }).click()
          await page.getByText('Show all exits').waitFor()
          assert.equal(await page.locator('.inventory li').count(), 1)
          await page.locator('#route-host').fill('example.com')
          await page.getByRole('button', { name: 'Test', exact: true }).click()
          await page.locator('.match').getByText(/Tokyo/).waitFor()
          await page.getByText('Edit matching rule').click()
          await page.locator('dialog[open] select').filter({ hasText: 'Hong Kong' }).selectOption('2')
          await page.getByRole('button', { name: 'Update Rule' }).click()
          await page.locator('.match').getByText('Hong Kong').waitFor()
          await page.locator('#route-host').fill('sub.example.com')
          await page.getByRole('button', { name: 'Test', exact: true }).click()
          await page.getByText('View subscriptions', { exact: true }).waitFor()
          assert.equal(await page.getByText('Edit matching rule').count(), 0)
          await page.locator('#route-host').fill('new.example.net:443')
          await page.getByRole('button', { name: 'Test' }).click()
          await page.getByText('Create exact rule').click()
          assert.equal(await page.getByRole('dialog').locator('textarea').inputValue(), 'new.example.net')
          await page.getByRole('dialog').getByText('Cancel').click()
          if (width < 1050) {
            await page.getByLabel('Open navigation').click()
            await page.locator('dialog[open] nav').waitFor()
            await page.keyboard.press('Escape')
          }
        } else if (name === 'exits') {
          const status = page.getByRole('group', { name: 'Exit status' })
          await status.getByRole('button', { name: /Unhealthy/ }).click()
          await status.getByRole('button', { name: /Unhealthy/, pressed: true }).waitFor()
          assert.equal(await page.locator('article').count(), 1)
          await status.getByRole('button', { name: /All statuses/ }).click()
          await status.getByRole('button', { name: /All statuses/, pressed: true }).waitFor()
          assert.equal(await page.locator('article').count(), exits.length)
          for (const label of ['New Exit', 'Logs']) {
            await page.getByRole('button', { name: label, exact: true }).first().click()
            await page.locator('dialog[open]').waitFor()
            await page.keyboard.press('Escape')
            await page.locator('dialog[open]').waitFor({ state: 'hidden' })
          }
        } else if (name === 'subscriptions') {
          await page.getByRole('button', { name: /Last sync failed/ }).click()
          await page.getByText('Clear filters').click()
          await page.locator('.source-row').waitFor()
          const sync = page.getByRole('button', { name: 'Sync Media routes' })
          approvals.length = 0
          await sync.click()
          const dialog = page.getByRole('dialog')
          await dialog.getByText(/100 rules with 3/).waitFor()
          await dialog.getByText('Cancel').click()
          await sync.click()
          await dialog.getByText('Replace and publish').click()
          await page.getByText(/synced successfully/).waitFor()
          assert.deepEqual(approvals, [undefined, undefined, digest])
        } else if (name === 'publish') {
          await page.getByLabel('Restore published routes').selectOption({ index: 1 })
          await page.getByText('Restore selected revision').click()
          await page.getByRole('dialog').getByText(/abcd1234/).waitFor()
          await page.getByRole('dialog').getByText('Cancel').click()
          await page.getByText('3. Publish routes').click()
          await page.getByRole('dialog').getByText('Cancel').click()
        } else if (name === 'access') {
          await page.getByText('Add address').click()
          await page.getByText('Unsaved changes').waitFor()
          await page.evaluate(() => localStorage.clear())
        }
        console.log(name, width, 'OK')
      }
    }
    assert.deepEqual(errors, [])
  } finally {
    await browser.close()
  }
}

check().catch(error => { console.error(error); process.exitCode = 1 })
