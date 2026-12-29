// How to test the speed with the router's iperf3. SPDX-License-Identifier: AGPL-3.0-or-later
export interface SpeedTest { places: { id: string; name: string; address: string }[]; on: string[]; until?: string; port: number; running: boolean }
export type Computer = 'windows' | 'mac' | 'linux'

/** What this browser runs on. A phone cannot use the commands: then the first one. */
export const computer = (agent: string): Computer => (/Macintosh/.test(agent) ? 'mac' : /Linux|CrOS/.test(agent) && !/Android/.test(agent) ? 'linux' : 'windows')

/** For whom, and the command. */
export const install: Record<Computer, [string, string][]> = {
  windows: [['', 'winget install ar51an.iPerf3']],
  mac: [['', 'brew install iperf3']],
  linux: [['Debian, Ubuntu, Mint', 'sudo apt install iperf3'], ['Fedora', 'sudo dnf install iperf3'], ['Arch', 'sudo pacman -S iperf3']],
}
export const runs = (address: string): ['down' | 'up' | 'many', string][] => [['down', `iperf3 -c ${address} -R`], ['up', `iperf3 -c ${address}`], ['many', `iperf3 -c ${address} -R -P 8`]]
