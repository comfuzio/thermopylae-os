// The pages in a real browser, against the pretend router. SPDX-License-Identifier: AGPL-3.0-or-later
import { expect, test, type Page } from '@playwright/test'
import type { Control } from '../../mock/plugin.ts'
import type { Status } from '../../src/lib/types.ts'

const steer = (p: Page, c: Control) => p.request.post('/mock', { data: c })
const button = (p: Page, name: string | RegExp) => p.getByRole('button', { name, exact: typeof name === 'string' })

async function login(p: Page) {
  await p.getByLabel('User name').fill('admin')
  await p.getByLabel('Password').fill('correct')
  await button(p, 'Log in').click()
}
async function open(p: Page, path: string) {
  await p.goto(path)
  await login(p)
  await expect(p.getByRole('navigation', { name: 'Main menu' })).toBeVisible()
  await expect(p.locator('main h1')).toBeVisible()
}
async function rename(p: Page, name: string) {
  await p.getByRole('link', { name: 'Settings' }).click()
  await p.getByRole('link', { name: 'System' }).click()
  await p.getByLabel('Name of the router').fill(name)
}
async function apply(p: Page) {
  await button(p, 'Review and apply').click()
  await button(p, 'Apply changes').click()
}

let trouble: string[]
test.beforeEach(async ({ page }) => {
  trouble = []
  page.on('pageerror', (e) => trouble.push(e.message))
  await steer(page, { reset: true, still: true })
})
test.afterEach(() => expect(trouble).toEqual([]))

test('log in, look around, log out', async ({ page: p }) => {
  await p.goto('/')
  await p.getByLabel('User name').fill('admin')
  await p.getByLabel('Password').fill('wrong')
  await button(p, 'Log in').click()
  await expect(p.getByRole('alert')).toHaveText('wrong user name or password')
  await login(p)
  await expect(p.getByText('198.51.100.2/24')).toBeVisible()
  await steer(p, { down: ['wan2', 'sweden'] })
  await expect(p.getByText('Online, but a connection is down')).toBeVisible()
  await expect(p.getByText('The VPN is down, so guest is offline.', { exact: false })).toBeVisible()
  await expect(p.getByText('Internet connection wan2 is down')).toBeVisible()
  for (const name of ['Ports', 'Devices', 'History', 'Settings']) {
    await p.getByRole('navigation', { name: 'Main menu' }).getByRole('link', { name }).click()
    await expect(p.locator('main h1')).toBeVisible()
  }
  await button(p, 'Log out').click()
  await expect(button(p, 'Log in')).toBeVisible()
})

test('apply a change and keep it', async ({ page: p }) => {
  await open(p, '/')
  await rename(p, 'pass')
  await button(p, 'Review and apply').click()
  await expect(p.getByText('Router: name gate → pass')).toBeVisible()
  await button(p, 'Apply changes').click()
  await expect(p.getByText('This page still reaches the router.')).toBeVisible()
  await expect(p.getByRole('timer')).toHaveText(/^[45]\d$/)
  await button(p, 'Keep changes').click()
  await expect(p.getByText('Changes saved')).toBeVisible()
  await button(p, 'Close').last().click()
  await expect(button(p, 'Review and apply')).toBeHidden()
  await p.reload()
  await expect(p.locator('header').getByText('pass')).toBeVisible()
})

test('undo a change, and still have the draft', async ({ page: p }) => {
  await open(p, '/')
  await rename(p, 'pass')
  await apply(p)
  await button(p, 'Undo now').click()
  await expect(p.getByText('The previous configuration is active again.')).toBeVisible()
  await expect(p.getByText('Your changes are still here')).toBeVisible()
  await button(p, 'Close').last().click()
  await expect(button(p, 'Review and apply')).toBeEnabled()
})

test('a change that cuts the connection is undone and explained', async ({ page: p }) => {
  await open(p, '/')
  await steer(p, { cutOnApply: true })
  await rename(p, 'cut')
  await apply(p)
  await expect(p.getByText(/cannot reach the router right now|connection was interrupted/)).toBeVisible({ timeout: 15000 })
  await steer(p, { timeUp: true })
  await expect(p.getByText('Your change cut the connection, so the router undid it.')).toBeVisible({ timeout: 15000 })
  await button(p, 'Close').last().click()
  await expect(button(p, 'Review and apply')).toBeEnabled()
})

test('the answer gets lost, but the change can be kept', async ({ page: p }) => {
  await open(p, '/')
  await steer(p, { loseAnswer: true })
  await rename(p, 'lost')
  await apply(p)
  await button(p, 'Keep changes').click({ timeout: 15000 })
  await expect(p.getByText('Changes saved')).toBeVisible()
})

test('reloading the page or losing the session does not lose the change', async ({ page: p }) => {
  await open(p, '/')
  await rename(p, 'again')
  await apply(p)
  await expect(p.getByRole('timer')).toBeVisible()
  p.on('dialog', (d) => void d.accept())
  await p.reload()
  await expect(p.getByRole('timer')).toBeVisible()
  await steer(p, { logout: true })
  await expect(p.getByText('Log in to keep the change you just made.')).toBeVisible({ timeout: 15000 })
  await login(p)
  await button(p, 'Keep changes').click()
  await expect(p.getByText('Changes saved')).toBeVisible()
})

test('a new address of the router is confirmed over a link', async ({ page: p }) => {
  await p.route('**/api/config', async (r) => {
    // The page believes that it is open at the address of the router.
    if (r.request().method() !== 'GET') return r.continue()
    const a = await r.fetch(), v = await a.json()
    if (v.config.networks[0].address === '10.0.10.1/24') v.config.networks[0].address = '127.0.0.1/24'
    await r.fulfill({ response: a, json: v })
  })
  await open(p, '/settings/networks')
  await button(p, 'home').click()
  await p.getByLabel('Router address').fill('10.0.99.1/24')
  await p.getByLabel('Router address').press('Tab')
  await expect(p.getByLabel('First address')).toHaveValue('10.0.99.100')
  await button(p, 'Done').click()
  await button(p, 'Review and apply').click()
  await expect(p.getByText('The router gets a new address: 10.0.99.1.', { exact: false })).toBeVisible()
  const link = await p.getByLabel('Link to the new address').inputValue()
  expect(link).toMatch(/^https:\/\/10\.0\.99\.1\/#confirm=[0-9a-f]{32}$/)
  await expect(p.getByLabel('Time to confirm')).toHaveValue('300')
  await button(p, 'Apply changes').click()
  await expect(p.getByRole('link', { name: 'https://10.0.99.1' })).toBeVisible()

  const there = await p.context().browser()!.newPage({ baseURL: test.info().project.use.baseURL! })
  await there.goto('/' + new URL(link).hash)
  await expect(there.getByText('Log in to keep the change you just made.')).toBeVisible()
  expect(there.url()).not.toContain('confirm')
  await login(there)
  await button(there, 'Keep changes').click()
  await expect(there.getByText('Changes saved')).toBeVisible()
  await there.close()
})

test('the router refuses a configuration', async ({ page: p }) => {
  await open(p, '/settings/networks')
  await button(p, 'home').click()
  await p.getByLabel('May manage this router').uncheck()
  await button(p, 'Done').click()
  await button(p, 'Review and apply').click()
  await expect(p.getByText('so you would lock yourself out')).toBeVisible()
  await expect(p.getByText('This affects the connection that you are using right now.', { exact: false })).toBeVisible()
  await expect(button(p, 'Apply changes')).toBeDisabled()
})

test('someone else changed the configuration meanwhile', async ({ page: p }) => {
  await open(p, '/')
  await rename(p, 'mine')
  await steer(p, { someoneElse: true })
  await expect(p.getByText('Someone else changed the configuration.', { exact: false })).toBeVisible()
  await expect(button(p, 'Review and apply')).toBeDisabled()
  await button(p, 'Load the new one and discard mine').click()
  await expect(p.getByLabel('Name of the router')).toHaveValue('other')
  await steer(p, { someoneElse: true })
  await expect(p.getByText('Someone else changed')).toBeHidden()
})

test('send a network through a new VPN, without storing its key', async ({ page: p }) => {
  await open(p, '/settings/vpn')
  await button(p, 'Add a VPN').click()
  await p.locator('input[type=file]').setInputFiles({ name: 'CH Zürich.conf', mimeType: 'text/plain', buffer: Buffer.from('[Interface]\nPrivateKey = SECRETSECRET\nAddress = 10.66.0.2/32\nDNS = 10.64.0.1\nPostUp = rm -rf /\n[Peer]\nPublicKey = abc\nEndpoint = 192.0.2.9:51820\n') })
  await expect(p.getByLabel('Name', { exact: true })).toHaveValue('ch-z-rich')
  await p.getByLabel('Name', { exact: true }).fill('swiss')
  await button(p, 'Read the file').click()
  await expect(p.getByText('PostUp is ignored', { exact: false })).toBeVisible()
  await p.getByLabel('iot').check()
  await expect(p.getByText('If the VPN is down, these networks are offline.', { exact: false })).toBeVisible()
  await button(p, 'Done').click()
  await button(p, 'Review and apply').click()
  await expect(p.getByText('Routing: iot, everything, through swiss')).toBeVisible()
  await expect(p.getByText('All open connections end', { exact: false })).toBeVisible()
  expect(await p.locator('body').innerHTML()).not.toContain('SECRETSECRET')
  expect(await p.evaluate(() => JSON.stringify([{ ...localStorage }, { ...sessionStorage }]))).not.toContain('SECRETSECRET')
  await button(p, 'Apply changes').click()
  await button(p, 'Keep changes').click()
  await expect(p.getByText('Changes saved')).toBeVisible()
  expect(await p.evaluate(() => JSON.stringify([{ ...localStorage }, { ...sessionStorage }]))).not.toContain('SECRETSECRET')
  await button(p, 'Close').last().click()
  await button(p, 'swiss').click()
  await expect(button(p, 'Delete')).toBeDisabled()
})

test('what is in use cannot be deleted, and mistakes are pointed out', async ({ page: p }) => {
  await open(p, '/settings/lists')
  await button(p, 'web').click()
  await expect(button(p, 'Delete')).toBeDisabled()
  await p.keyboard.press('Escape')
  await p.getByRole('link', { name: 'Port forwards' }).click()
  await button(p, 'TCP 443').click()
  await p.getByLabel('Send to device').fill('192.0.2.1')
  await button(p, 'Done').click()
  await expect(p.getByText('This address is not in one of your networks.')).toBeVisible()
  await expect(p.getByLabel('Send to device')).toBeFocused()
})

test('change a port from the dashboard', async ({ page: p }) => {
  await open(p, '/')
  await p.getByRole('button', { name: /^Port enp9s0/ }).click()
  await p.getByRole('dialog').getByRole('radio', { name: 'Internet' }).check()
  await button(p, 'Done').click()
  await p.getByRole('link', { name: 'Settings' }).click()
  await p.getByRole('link', { name: 'Internet', exact: true }).click()
  await expect(button(p, 'enp9s0')).toBeVisible()
})

test('log in to a provider with PPPoE', async ({ page: p }) => {
  await open(p, '/settings/internet')
  const edit = () => button(p, 'wan2').click()
  await edit()
  await p.getByRole('radio', { name: 'With a user name and password (PPPoE)' }).check()
  await button(p, 'Done').click()
  await expect(p.getByText('Your provider gave you this. Please enter it.')).toHaveCount(2)
  await p.getByRole('textbox', { name: 'User name' }).fill('me@isp')
  await p.getByRole('textbox', { name: 'Password' }).fill('wrong')
  await p.getByRole('textbox', { name: 'VLAN' }).fill('7')
  await button(p, 'Done').click()
  await button(p, 'Review and apply').click()
  await expect(p.getByText('Internet connection wan2: address automatic → PPPoE as me@isp')).toBeVisible()
  await expect(p.getByRole('dialog')).not.toContainText('wrong')
  await button(p, 'Apply changes').click()
  await button(p, 'Keep changes').click()
  await p.getByRole('dialog').getByText('Close', { exact: true }).click()
  await expect(p.getByText('Your provider refused the user name or password.')).toBeVisible()

  await edit()
  await expect(p.getByRole('textbox', { name: 'Password' })).toHaveValue('')
  await expect(p.getByRole('textbox', { name: 'Password' })).toHaveAttribute('placeholder', 'Unchanged')
  await p.getByRole('textbox', { name: 'Password' }).fill('right')
  await button(p, 'Done').click()
  await button(p, 'Review and apply').click()
  await expect(p.getByText('Internet connection wan2: password unchanged → new')).toBeVisible()
  await button(p, 'Apply changes').click()
  await button(p, 'Keep changes').click()
  await p.getByRole('dialog').getByText('Close', { exact: true }).click()
  await expect(p.getByText('203.0.113.77/32')).toBeVisible()
})

test('IPv6 for networks and internet connections', async ({ page: p }) => {
  await open(p, '/settings/networks')
  const row = (n: string) => p.getByRole('row').filter({ has: button(p, n) })
  await expect(row('home')).toContainText('2001:db8:a00::/64, 2001:db8:b00::/64')
  await expect(row('guest')).toContainText('Off, because this network uses the VPN sweden, which has no IPv6.')

  // A subnet number can only be used once.
  await button(p, 'iot').click()
  await p.getByText('Advanced', { exact: true }).click()
  await p.getByLabel('IPv6 subnet number').fill('0')
  await button(p, 'Done').click()
  await expect(p.getByText('The network home already uses this number.')).toBeVisible()
  await p.getByLabel('IPv6 subnet number').fill('5')
  await button(p, 'Done').click()
  await button(p, 'Review and apply').click()
  await expect(p.getByText('Network iot: IPv6 subnet 1 → 5')).toBeVisible()
  await button(p, 'Apply changes').click()
  await button(p, 'Keep changes').click()
  await p.getByRole('dialog').getByText('Close', { exact: true }).click()
  await expect(row('iot')).toContainText('2001:db8:a00:5::/64, 2001:db8:b00:5::/64')

  // Without IPv6 from the second provider, the networks have only the first one's.
  await p.getByRole('link', { name: 'Internet' }).click()
  await expect(p.getByTitle('IPv6 prefix').first()).toHaveText('2001:db8:a00::/56')
  await button(p, 'wan2').click()
  await p.getByRole('switch', { name: 'IPv6' }).uncheck()
  await button(p, 'Done').click()
  await button(p, 'Review and apply').click()
  await expect(p.getByText('Internet connection wan2: IPv6 on → off')).toBeVisible()
  await button(p, 'Apply changes').click()
  await button(p, 'Keep changes').click()
  await p.getByRole('dialog').getByText('Close', { exact: true }).click()
  await p.getByRole('link', { name: 'Networks' }).click()
  await expect(row('home')).toContainText('2001:db8:a00::/64')
  await expect(row('home')).not.toContainText('2001:db8:b00')
})

test('go back to an older configuration', async ({ page: p }) => {
  await steer(p, { someoneElse: true })
  await open(p, '/history')
  await button(p, '1').click()
  await expect(p.getByText('Router: name other → gate')).toBeVisible()
  await button(p, 'Go back to this').click()
  await apply(p)
  await button(p, 'Keep changes').click()
  await expect(p.getByText('Changes saved')).toBeVisible()
  await expect(p.locator('header').getByText('gate')).toBeVisible()
})

test('a broken configuration is announced', async ({ page: p }) => {
  await steer(p, { mode: 'rescue' })
  await open(p, '/')
  await expect(p.getByText('No configuration works.', { exact: false })).toBeVisible()
})

test('a phone', async ({ page: p }) => {
  await p.setViewportSize({ width: 360, height: 700 })
  await open(p, '/')
  for (const path of ['/', '/ports', '/devices', '/history', ...['networks', 'internet', 'vpn', 'routing', 'firewall', 'forwards', 'lists', 'system'].map((x) => `/settings/${x}`)]) {
    await p.goto(path)
    await expect(p.locator('main h1')).toBeVisible()
    await p.waitForTimeout(200)
    expect(await p.evaluate(() => document.documentElement.scrollWidth), path).toBeLessThanOrEqual(360)
  }
  await p.getByLabel('Name of the router').fill('small')
  await apply(p)
  await button(p, 'Keep changes').click()
  await expect(p.getByText('Changes saved')).toBeVisible()
  const s: Status = await (await p.request.get('/api/status')).json()
  expect(s.pending).toBeNull()
})
