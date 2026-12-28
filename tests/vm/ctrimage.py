"""A container image for the VM tests, made here from tests/vm/ctr: no registry, no internet.
Usage as a program: ctrimage.py OUT.tar NAME:TAG VERSION"""
import hashlib, io, json, os, platform, subprocess, sys, tarfile

HERE = os.path.dirname(os.path.abspath(__file__))


def build(out, ref, version, user=""):
    """Writes a docker-archive that `podman load` takes, with one static program as /thermo-test."""
    arch = {"x86_64": "amd64", "aarch64": "arm64"}[platform.machine()]
    binary = f"{out}.app"
    subprocess.run(["go", "build", "-trimpath", "-ldflags", f"-s -w -X main.version={version}", "-o", binary, "./tests/vm/ctr"],
                   check=True, cwd=os.path.join(HERE, "../.."), env={**os.environ, "CGO_ENABLED": "0", "GOOS": "linux", "GOARCH": arch})
    layer = io.BytesIO()
    with tarfile.open(fileobj=layer, mode="w") as t:
        for d in ("data", "tmp"):
            i = tarfile.TarInfo(d); i.type, i.mode = tarfile.DIRTYPE, 0o1777 if d == "tmp" else 0o755; t.addfile(i)
        i = tarfile.TarInfo("thermo-test"); i.mode, i.size = 0o755, os.path.getsize(binary)
        with open(binary, "rb") as f: t.addfile(i, f)
    os.remove(binary)
    layer = layer.getvalue(); diff = "sha256:" + hashlib.sha256(layer).hexdigest()
    config = json.dumps({"architecture": arch, "os": "linux", "config": {"Entrypoint": ["/thermo-test"], "Cmd": ["serve"], "WorkingDir": "/", "User": user},
                         "rootfs": {"type": "layers", "diff_ids": [diff]}, "history": [{"created_by": "tests/vm/ctrimage.py"}]}).encode()
    cname = hashlib.sha256(config).hexdigest() + ".json"
    manifest = json.dumps([{"Config": cname, "RepoTags": [ref], "Layers": ["layer.tar"]}]).encode()
    with tarfile.open(out, "w") as t:
        for name, data in (("layer.tar", layer), (cname, config), ("manifest.json", manifest)):
            i = tarfile.TarInfo(name); i.size = len(data); t.addfile(i, io.BytesIO(data))
    return out


if __name__ == "__main__":
    print(build(*sys.argv[1:4]))
