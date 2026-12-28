// SPDX-License-Identifier: AGPL-3.0-or-later
import { expect, it } from 'vitest'
import { contains6, formatIP6, isLinkLocal, isUsual, parseIP6, parsePrefix6 } from '../../src/lib/ip6.ts'

it('reads and writes IPv6 addresses', () => {
  for (const [from, to] of [['2001:DB8:0:0:1:0:0:1', '2001:db8::1:0:0:1'], ['::', '::'], ['::1', '::1'], ['fe80::', 'fe80::'], ['1:2:3:4:5:6:7:8', '1:2:3:4:5:6:7:8'], ['1:0:3:4:5:6:7:8', '1:0:3:4:5:6:7:8'], ['2001:0db8::', '2001:db8::'], ['1::2:3:4:5:6:7', '1:0:2:3:4:5:6:7']]) expect(formatIP6(parseIP6(from!)!)).toBe(to)
  for (const x of ['', ':', ':::', '1::2::3', '1:2:3:4:5:6:7', '1:2:3:4:5:6:7:8:9', '1::2:3:4:5:6:7:8', '12345::', 'g::', '10.0.0.1', '::ffff:1.2.3.4', 'fe80::1%eth0']) expect(parseIP6(x), x).toBeNull()
})
it('reads subnets', () => {
  const p = parsePrefix6('2001:db8:1:2::2/64')!
  expect(formatIP6(p.first)).toBe('2001:db8:1:2::')
  expect(contains6(p, parseIP6('2001:db8:1:2:ffff::')!)).toBe(true)
  expect(contains6(p, parseIP6('2001:db8:1:3::')!)).toBe(false)
  for (const x of ['2001:db8::', '2001:db8::/129', '2001:db8::/', '2001:db8::/64/1', '10.0.0.0/8']) expect(parsePrefix6(x)).toBeNull()
  expect([isLinkLocal(parseIP6('fe80::1')!), isLinkLocal(parseIP6('fec0::1')!), isUsual(parseIP6('ff02::1')!), isUsual(parseIP6('2a01:4f8::1')!), isUsual(parseIP6('::1')!)]).toEqual([true, false, false, true, false])
})
