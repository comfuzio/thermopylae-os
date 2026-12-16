#!/usr/bin/env python3
"""Write a Proxmox VE backup archive (.vma) without Proxmox tools.

Format: vma_spec.txt in the pve-qemu source. Usage:
  vma.py OUT.vma --config qemu-server.conf --disk drive-scsi0=disk.raw [--disk ...]
"""
import argparse, hashlib, os, struct, time, uuid

CLUSTER, BLOCK, PER_EXTENT = 65536, 4096, 59
ZERO = bytes(BLOCK)


def header(uid, configs, disks):
    blob = bytearray(1)                       # offset 0 means "not used"
    def put(data):
        at = len(blob); blob.extend(struct.pack("<H", len(data)) + data); return at
    names, datas, devs = [0] * 256, [0] * 256, [(0, 0)] * 256
    for i, (name, data) in enumerate(configs):
        names[i], datas[i] = put(name.encode() + b"\0"), put(data)
    for i, (name, _, size) in enumerate(disks, start=1):   # device 0 is reserved
        devs[i] = (put(name.encode() + b"\0"), size)
    blob.extend(bytes(-len(blob) % 512))
    size = 12288 + len(blob)
    def build(md5):
        h = struct.pack(">4sI16sq16sIII", b"VMA\0", 1, uid, ctime, md5, 12288, len(blob), size)
        h += bytes(1984) + struct.pack(">256I", *names) + struct.pack(">256I", *datas) + bytes(4)
        h += b"".join(struct.pack(">IIQQQ", ptr, 0, length, 0, 0) for ptr, length in devs)
        assert len(h) == 12288
        return h + blob
    ctime = int(os.environ.get("SOURCE_DATE_EPOCH", time.time()))
    return build(hashlib.md5(build(bytes(16))).digest())


def clusters(disks):
    for dev, (_, path, size) in enumerate(disks, start=1):
        with open(path, "rb") as f:
            for num in range((size + CLUSTER - 1) // CLUSTER):
                data = f.read(CLUSTER).ljust(CLUSTER, b"\0")
                mask, keep = 0, []
                if data.count(0) != CLUSTER:
                    for b in range(16):
                        part = data[b * BLOCK:(b + 1) * BLOCK]
                        if part != ZERO: mask |= 1 << b; keep.append(part)
                yield struct.pack(">HBBI", mask, 0, dev, num), keep


def main():
    p = argparse.ArgumentParser()
    p.add_argument("out"); p.add_argument("--config", required=True); p.add_argument("--disk", action="append", required=True)
    a = p.parse_args()
    disks = [(n, f, os.path.getsize(f)) for n, f in (d.split("=", 1) for d in a.disk)]
    uid = uuid.uuid4().bytes
    with open(a.out, "wb") as out:
        out.write(header(uid, [("qemu-server.conf", open(a.config, "rb").read())], disks))
        infos, parts = [], []
        def flush():
            if not infos: return
            head = lambda md5: struct.pack(">4sHH16s16s", b"VMAE", 0, len(parts), uid, md5) + b"".join(infos).ljust(PER_EXTENT * 8, b"\0")
            out.write(head(hashlib.md5(head(bytes(16))).digest())); out.writelines(parts)
            infos.clear(); parts.clear()
        for info, keep in clusters(disks):
            infos.append(info); parts.extend(keep)
            if len(infos) == PER_EXTENT: flush()
        flush()


if __name__ == "__main__":
    main()
