# The project's server

One small server in Helsinki (Hetzner, arm64, 2 cores, 4 GB of memory, 40 GB of disk) runs:

| Name | What |
|---|---|
| `updates.thermopylae-os.eu` | Signed updates for routers, see [server/updates](../updates/README.md) |
| `download.thermopylae-os.eu` | Signed images, and in `source/` the source code of everything in them |
| `git.thermopylae-os.eu` | A read-only copy of the source, with Forgejo, updated every hour from GitHub |
| `thermopylae-os.eu`, `www` | The website, behind Cloudflare |

**No signing key ever goes on it.** Routers and people check the signatures, so nothing on this server has to be trusted. Caddy keeps no visitor logs.

**One thing is counted:** how many checks for updates come each day. A router checks once a day, and again if somebody clicks, so this is about the number of routers that are on. Each check adds one line with the day and the kind of processor, and nothing else: no address, no time, no version. `./count-updates` shows the numbers. `tests/server/count.sh` checks what is written.

## Set it up again

On Ubuntu 26.04, as root:

1. SSH with keys only: `PasswordAuthentication no` in `/etc/ssh/sshd_config.d/00-keys-only.conf`.
2. `ufw`: allow 22, 80 and 443 (TCP), and 443 (UDP). Deny everything else that comes in.
3. `apt install docker.io docker-compose-v2`
4. Copy this directory to `/opt/thermopylae`, and `server/site` to `/srv/site`. What changes on the website goes into `server/changes.txt`; `node web/build-site.ts` puts it on the changelog page. Then `cd /opt/thermopylae && docker compose up -d`.
5. Copy the two `thermopylae-update.*` files to `/etc/systemd/system`, then `systemctl enable --now thermopylae-update.timer`. It fetches fixed container versions every Sunday.
6. Make the Forgejo administrator with `docker compose exec forgejo forgejo admin user create --admin ...`, then a pull mirror of the GitHub repository.

Publish updates with [`server/updates/publish`](../updates/publish) to `/srv/updates`. Nothing deletes old releases by itself: after each release, follow "Which versions stay online" in [release/README.md](../../release/README.md).
