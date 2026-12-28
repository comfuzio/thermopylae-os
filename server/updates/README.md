# Update server

Routers fetch updates from `https://updates.thermopylae-os.eu/stable/<architecture>/`, as named in `image/mkosi.extra/usr/lib/sysupdate.d/`. `<architecture>` is systemd's name: `x86-64` or `arm64`.

The server is not trusted. A router installs nothing unless `SHA256SUMS` carries a valid signature, and every file matches it. So the server holds **no signing key**, and nothing is signed on it. It also keeps **no visitor logs**, because each request reveals a router's address.

Routers ask once a day, unless the owner turned that off, and show a notice with `thermopylae-os_<version>.txt`, which says what is new. They install a version only when someone tells them to.

| File | What it does |
|---|---|
| `compose.yaml` | Caddy, serving static files only: read-only, no capabilities beyond the web ports |
| `Caddyfile` | `/stable/` and `/pool/` only, no directory listings, no access log |
| `publish` | Uploads a signed release from the machine where it was signed |
| `publish-sources` | Uploads the source code of a release, to `https://download.thermopylae-os.eu/source/`: see [release](../../release/README.md) |
| `publish-packages` | The same for optional packages, into `stable/packages/`: see [packages](../../packages/README.md) |

## Run the server

On a host that answers for `updates.thermopylae-os.eu`, with ports 80 and 443 open:

```
mkdir -p /srv/updates
docker compose -f server/updates/compose.yaml up -d
```

Caddy gets its certificate by itself. `UPDATES_SITE` and `UPDATES_ROOT` override the name and the directory.

### Behind a reverse proxy

On a home server, ports 80 and 443 usually belong to a reverse proxy already. Then Caddy listens on plain HTTP on `127.0.0.1:8080`, without any capability. The proxy does TLS, and forwards only `updates.thermopylae-os.eu` to it:

```
docker compose -f server/updates/compose.yaml -f server/updates/compose.proxy.yaml up -d
```

`UPDATES_PORT` picks another port. This needs Docker Compose 2.24 or newer, for `!override` and `!reset`.

Two things matter in the proxy's own configuration:

- **No access log for this name.** Otherwise the proxy logs what Caddy doesn't: every router's address.
- **No buffering of large files.** Updates are several hundred MB.

Caddy as the proxy:

```
updates.thermopylae-os.eu {
	log_skip
	reverse_proxy 127.0.0.1:8080
}
```

nginx:

```
server {
    listen 443 ssl;
    server_name updates.thermopylae-os.eu;
    ssl_certificate     /etc/letsencrypt/live/updates.thermopylae-os.eu/fullchain.pem;
    ssl_certificate_key /etc/letsencrypt/live/updates.thermopylae-os.eu/privkey.pem;
    access_log off;
    location / {
        proxy_pass http://127.0.0.1:8080;
        proxy_buffering off;
    }
}
```

Traefik, or another proxy in Docker: put the service on the proxy's network instead of publishing the port. Use its labels or file configuration to route the name to port 8080, and turn its access log off for this router.

The proxy only ever sees signed files, so it needs no more trust than this server.

## Publish a release

Run this where the release was built and signed, never on the server:

```
PUBRING=/path/to/import-pubring.pgp server/updates/publish out/0.2.0/update user@updates.thermopylae-os.eu:/srv/updates stable x86-64
```

The script:

1. checks the signature of `SHA256SUMS` with the **public** key routers use, and refuses anything else;
2. uploads the files into `pool/ARCHITECTURE/`, where every earlier release stays available;
3. on the server, builds a new snapshot from hard links and checks every file again, then adds `SHA256SUMS` and `SHA256SUMS.gpg` last;
4. points `stable/<architecture>` at it in one rename, so a router sees the old release or the complete new one, never a mix.

To go back, point the link at an earlier snapshot:

```
ln -sfn ../snapshots/x86-64-20261216T120000Z /srv/updates/stable/.x86-64 && mv -T /srv/updates/stable/.x86-64 /srv/updates/stable/x86-64
```

A router does not install an older version than it runs, so going back only stops the newest release from spreading.

## Test

`tests/vm/test_update.py` runs this Caddyfile, publishes with this script, and updates a router from it:
- a good update;
- a forged manifest, which `publish` refuses and which the router also refuses when an attacker puts it on the server directly;
- an unhealthy update and an unbootable one, which both fall back.

It also checks that old versions stay in the pool and that Caddy logs no visitors.

`tests/server/updates.sh` starts `compose.yaml` with the real `caddy:2` image, on its own and behind a proxy, and checks:
- the files are served, and nothing else is;
- the root file system and the releases are read-only;
- no capabilities are left, except `NET_BIND_SERVICE` when it serves ports 80 and 443 itself;
- no visitors are logged.
