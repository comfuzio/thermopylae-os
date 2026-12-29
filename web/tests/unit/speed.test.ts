import { expect, it } from 'vitest'
import { computer, runs } from '../../src/lib/speed.ts'

it('knows the computer', () => {
  expect(computer('Mozilla/5.0 (Windows NT 10.0; Win64; x64)')).toBe('windows')
  expect(computer('Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7)')).toBe('mac')
  expect(computer('Mozilla/5.0 (X11; Linux x86_64)')).toBe('linux')
  expect(computer('Mozilla/5.0 (Linux; Android 16; Pixel 9)')).toBe('windows')
})
it('downloads are towards the computer', () => {
  expect(Object.fromEntries(runs('10.0.10.1'))).toEqual({ down: 'iperf3 -c 10.0.10.1 -R', up: 'iperf3 -c 10.0.10.1', many: 'iperf3 -c 10.0.10.1 -R -P 8' })
})
