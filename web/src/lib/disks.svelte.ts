// The disks in the router, used or not. SPDX-License-Identifier: AGPL-3.0-or-later
import { get, message, post } from './api.ts'
import type { Disk, DiskInfo } from './types.ts'

class Disks {
  list = $state<DiskInfo[] | null>(null)
  problem = $state('')
  async load() {
    try { this.list = await get<DiskInfo[]>('/api/disks', 20); this.problem = '' } catch (e) { this.problem = message(e) }
  }
  /** Bytes, or 0 if the disk is not in the router. */
  size = (d: Disk) => this.list?.find((x) => x.ready === d.uuid)?.size ?? 0
  /** Deletes everything on x. */
  async erase(x: DiskInfo, name: string): Promise<Disk> {
    const d = await post<Disk>('/api/disks/prepare', { path: x.path, serial: x.serial, size: x.size, name }, 200)
    await this.load()
    return d
  }
  /** Stops asking about x, which stays as it is. */
  async leave(x: DiskInfo) {
    await post('/api/disks/leave', { path: x.path, serial: x.serial, size: x.size })
    await this.load()
  }
}
export const disks = new Disks()
