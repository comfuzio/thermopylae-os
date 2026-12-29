# thermopylae-os Phase 2: Architecture

Status: approved 2026-12-15. The tech stack is in [phase-1-tech-stack.md](phase-1-tech-stack.md).

**Changed on 2026-12-29:** there is no database. Revisions are files, and PostgreSQL and its schema were removed because nothing used them. What this document says about them is history.

The nftables example and the multi-WAN rules are tested: see `tests/net`. The Hetzner, commit and cloud sections are design only.

## 1. Core model

```
 UI / API / cloud ──> draft revision ──> validate ──> compile ──> generation on disk
                       (PostgreSQL)                                     │
                                                                        ▼
       thermo-guard  <── arm timer ──  commit  ──>  thermo-netd applies to kernel
            │
            └── no confirmation in time ──> re-apply last confirmed generation
```

Four rules hold everywhere:

1. **PostgreSQL is where config is edited. Disk is what the router boots from.** Each accepted revision compiles into a self-contained directory called a *generation*.
2. **Revisions are immutable** once committed. Rollback moves a pointer and never rewrites rows.
3. **The rollback path needs no database, web server or network.**
4. **Each subsystem owns its own nftables tables.** A drop in any table is final, so Docker or CrowdSec can restrict traffic but never open a hole in ours.

## 2. Database schema

| Schema | Content | In rollback? | In cloud backup? |
|---|---|---|---|
| `cfg` | Versioned router config | Yes | Yes |
| `ops` | Hardware inventory, commits, audit log, secrets, cloud identity | No | Secrets only, encrypted |
| `tele` | Rollups and events | No | No |

Every `cfg` row carries a `revision_id`. A draft is a full copy of its parent revision. Configs are small, so copies are cheap, and foreign keys stay valid within a revision. The last 50 revisions are kept.

### 2.1 Configuration

```sql
CREATE EXTENSION IF NOT EXISTS btree_gist;
CREATE SCHEMA cfg;
CREATE SCHEMA ops;
CREATE SCHEMA tele;

-- Hardware inventory: describes the machine, so it is not versioned.
CREATE TABLE ops.nic (
  id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  perm_mac    macaddr NOT NULL,
  bus_path    text NOT NULL,              -- e.g. pci-0000:06:12.0
  driver      text NOT NULL,
  max_mbps    integer,
  features    jsonb NOT NULL DEFAULT '{}', -- queues, xdp, sriov_vfs, tc_offload
  present     boolean NOT NULL DEFAULT true,
  UNIQUE (perm_mac, bus_path)
);

CREATE TABLE cfg.revision (
  id          bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  parent_id   bigint REFERENCES cfg.revision(id) ON DELETE SET NULL,
  state       text NOT NULL DEFAULT 'draft' CHECK (state IN ('draft','frozen')),
  origin      text NOT NULL CHECK (origin IN ('factory','local','cloud','recovery')),
  doc_sha256  bytea,                      -- hash of the canonical JSON export
  author      text NOT NULL,
  comment     text,
  created_at  timestamptz NOT NULL DEFAULT now(),
  CHECK (state = 'draft' OR doc_sha256 IS NOT NULL)
);

CREATE TABLE cfg.zone (
  revision_id bigint NOT NULL REFERENCES cfg.revision(id) ON DELETE CASCADE,
  id          uuid NOT NULL DEFAULT gen_random_uuid(),
  name        text NOT NULL,
  kind        text NOT NULL CHECK (kind IN ('wan','lan','dmz','guest','vpn','container','mgmt')),
  PRIMARY KEY (revision_id, id),
  UNIQUE (revision_id, name)
);

CREATE TABLE cfg.interface (
  revision_id bigint NOT NULL REFERENCES cfg.revision(id) ON DELETE CASCADE,
  id          uuid NOT NULL DEFAULT gen_random_uuid(),
  name        text NOT NULL CHECK (name ~ '^[a-z][a-z0-9._-]{0,14}$'),
  kind        text NOT NULL CHECK (kind IN ('physical','vlan','bond','pppoe',
                'wireguard','tailscale','netbird','zerotier','dummy')),
  nic_id      uuid REFERENCES ops.nic(id),
  parent_id   uuid,
  vlan_id     smallint CHECK (vlan_id BETWEEN 1 AND 4094),
  role        text NOT NULL DEFAULT 'disabled'
              CHECK (role IN ('wan','lan','trunk','disabled','overlay')),
  mtu         integer CHECK (mtu BETWEEN 1280 AND 9216),
  mac_override macaddr,
  offload     text NOT NULL DEFAULT 'shaped'
              CHECK (offload IN ('shaped','flowtable','hardware')),
  PRIMARY KEY (revision_id, id),
  UNIQUE (revision_id, name),
  UNIQUE (revision_id, nic_id),
  FOREIGN KEY (revision_id, parent_id) REFERENCES cfg.interface(revision_id, id),
  CHECK ((kind = 'physical') = (nic_id IS NOT NULL)),
  CHECK ((kind = 'vlan') = (vlan_id IS NOT NULL)),
  CHECK (kind NOT IN ('vlan','pppoe') OR parent_id IS NOT NULL)
);

-- A LAN segment: one VLAN, one gateway, one zone.
CREATE TABLE cfg.network (
  revision_id bigint NOT NULL REFERENCES cfg.revision(id) ON DELETE CASCADE,
  id          uuid NOT NULL DEFAULT gen_random_uuid(),
  name        text NOT NULL,
  vlan_id     smallint NOT NULL CHECK (vlan_id BETWEEN 1 AND 4094),
  zone_id     uuid NOT NULL,
  ipv4_gw     inet CHECK (family(ipv4_gw) = 4),     -- e.g. 10.0.20.1/24
  ipv4_net    cidr GENERATED ALWAYS AS (network(ipv4_gw)) STORED,
  ipv6_mode   text NOT NULL DEFAULT 'none'
              CHECK (ipv6_mode IN ('none','static','delegated')),
  ipv6_gw     inet CHECK (family(ipv6_gw) = 6),
  dhcp        jsonb NOT NULL DEFAULT '{"enabled": true}',
  dns_policy_id uuid,
  PRIMARY KEY (revision_id, id),
  UNIQUE (revision_id, vlan_id),
  FOREIGN KEY (revision_id, zone_id) REFERENCES cfg.zone(revision_id, id),
  EXCLUDE USING gist (revision_id WITH =, (ipv4_net::inet) inet_ops WITH &&)
);

-- Which networks a LAN or trunk port carries.
CREATE TABLE cfg.port_network (
  revision_id  bigint NOT NULL REFERENCES cfg.revision(id) ON DELETE CASCADE,
  interface_id uuid NOT NULL,
  network_id   uuid NOT NULL,
  tagged       boolean NOT NULL,
  PRIMARY KEY (revision_id, interface_id, network_id),
  FOREIGN KEY (revision_id, interface_id) REFERENCES cfg.interface(revision_id, id) ON DELETE CASCADE,
  FOREIGN KEY (revision_id, network_id)   REFERENCES cfg.network(revision_id, id)   ON DELETE CASCADE
);
CREATE UNIQUE INDEX one_untagged_network_per_port
  ON cfg.port_network (revision_id, interface_id) WHERE NOT tagged;

-- A path is any way out: an ISP link or a VPN tunnel.
CREATE TABLE cfg.path (
  revision_id  bigint NOT NULL REFERENCES cfg.revision(id) ON DELETE CASCADE,
  id           uuid NOT NULL DEFAULT gen_random_uuid(),
  name         text NOT NULL,
  path_no      smallint NOT NULL CHECK (path_no BETWEEN 1 AND 250), -- mark and table number
  interface_id uuid NOT NULL,
  zone_id      uuid NOT NULL,
  addressing   text NOT NULL CHECK (addressing IN ('dhcp','static','pppoe','tunnel')),
  ipv4_addr    inet,                    -- may be a /32
  ipv4_gw      inet,
  gw_onlink    boolean NOT NULL DEFAULT false,
  ipv6_addr    inet,
  ipv6_gw      inet,                    -- e.g. fe80::1
  snat_mode    text NOT NULL DEFAULT 'masquerade'
               CHECK (snat_mode IN ('masquerade','static','none')),
  underlay_path_id uuid,                -- which WAN carries this tunnel
  down_kbit    integer CHECK (down_kbit > 0),
  up_kbit      integer CHECK (up_kbit > 0),
  PRIMARY KEY (revision_id, id),
  UNIQUE (revision_id, path_no),
  UNIQUE (revision_id, interface_id),
  FOREIGN KEY (revision_id, interface_id) REFERENCES cfg.interface(revision_id, id),
  FOREIGN KEY (revision_id, zone_id) REFERENCES cfg.zone(revision_id, id),
  FOREIGN KEY (revision_id, underlay_path_id) REFERENCES cfg.path(revision_id, id)
);

CREATE TABLE cfg.health_check (
  revision_id bigint NOT NULL REFERENCES cfg.revision(id) ON DELETE CASCADE,
  id          uuid NOT NULL DEFAULT gen_random_uuid(),
  path_id     uuid NOT NULL,
  method      text NOT NULL CHECK (method IN ('icmp','http','dns')),
  target      text NOT NULL,
  interval_ms integer NOT NULL DEFAULT 2000 CHECK (interval_ms >= 500),
  fail_after  smallint NOT NULL DEFAULT 3 CHECK (fail_after > 0),
  rise_after  smallint NOT NULL DEFAULT 5 CHECK (rise_after > 0),
  PRIMARY KEY (revision_id, id),
  FOREIGN KEY (revision_id, path_id) REFERENCES cfg.path(revision_id, id) ON DELETE CASCADE
);

-- Failover and load balancing: lowest healthy tier wins; weights split within a tier.
CREATE TABLE cfg.path_group (
  revision_id  bigint NOT NULL REFERENCES cfg.revision(id) ON DELETE CASCADE,
  id           uuid NOT NULL DEFAULT gen_random_uuid(),
  name         text NOT NULL,
  sticky       text NOT NULL DEFAULT 'src_dst'
               CHECK (sticky IN ('src','src_dst','connection')),
  when_all_down text NOT NULL DEFAULT 'block'
               CHECK (when_all_down IN ('block','default_group')),
  is_default   boolean NOT NULL DEFAULT false,
  PRIMARY KEY (revision_id, id),
  UNIQUE (revision_id, name)
);
CREATE UNIQUE INDEX one_default_group ON cfg.path_group (revision_id) WHERE is_default;

CREATE TABLE cfg.path_group_member (
  revision_id bigint NOT NULL REFERENCES cfg.revision(id) ON DELETE CASCADE,
  group_id    uuid NOT NULL,
  path_id     uuid NOT NULL,
  tier        smallint NOT NULL DEFAULT 1,
  weight      smallint NOT NULL DEFAULT 1 CHECK (weight BETWEEN 1 AND 100),
  PRIMARY KEY (revision_id, group_id, path_id),
  FOREIGN KEY (revision_id, group_id) REFERENCES cfg.path_group(revision_id, id) ON DELETE CASCADE,
  FOREIGN KEY (revision_id, path_id)  REFERENCES cfg.path(revision_id, id)
);

CREATE TABLE cfg.address_set (
  revision_id bigint NOT NULL REFERENCES cfg.revision(id) ON DELETE CASCADE,
  id          uuid NOT NULL DEFAULT gen_random_uuid(),
  name        text NOT NULL,
  source      text NOT NULL CHECK (source IN ('static','dns','geo','asn')),
  entries     jsonb NOT NULL DEFAULT '[]',   -- CIDRs, or domains when source = dns
  PRIMARY KEY (revision_id, id),
  UNIQUE (revision_id, name)
);

-- Policy routing. A NULL match field means "any".
CREATE TABLE cfg.traffic_rule (
  revision_id    bigint NOT NULL REFERENCES cfg.revision(id) ON DELETE CASCADE,
  id             uuid NOT NULL DEFAULT gen_random_uuid(),
  position       integer NOT NULL,
  enabled        boolean NOT NULL DEFAULT true,
  src_network_id uuid,
  src_cidr       inet,
  src_mac        macaddr,
  dst_cidr       inet,
  dst_set_id     uuid,
  protocol       text CHECK (protocol IN ('tcp','udp','icmp')),
  dst_ports      int4multirange,
  group_id       uuid NOT NULL,
  PRIMARY KEY (revision_id, id),
  UNIQUE (revision_id, position) DEFERRABLE INITIALLY DEFERRED,
  FOREIGN KEY (revision_id, src_network_id) REFERENCES cfg.network(revision_id, id),
  FOREIGN KEY (revision_id, dst_set_id) REFERENCES cfg.address_set(revision_id, id),
  FOREIGN KEY (revision_id, group_id) REFERENCES cfg.path_group(revision_id, id),
  CHECK (dst_ports IS NULL OR coalesce(protocol, '') IN ('tcp','udp'))
);

-- Public blocks routed to us by the provider (Hetzner /29, /28, /64, /56).
CREATE TABLE cfg.routed_block (
  revision_id bigint NOT NULL REFERENCES cfg.revision(id) ON DELETE CASCADE,
  id          uuid NOT NULL DEFAULT gen_random_uuid(),
  path_id     uuid NOT NULL,
  prefix      cidr NOT NULL,
  delivery    text NOT NULL
              CHECK (delivery IN ('network','host_routes','nat_1to1','snat_pool')),
  network_id  uuid,
  PRIMARY KEY (revision_id, id),
  FOREIGN KEY (revision_id, path_id) REFERENCES cfg.path(revision_id, id),
  FOREIGN KEY (revision_id, network_id) REFERENCES cfg.network(revision_id, id),
  EXCLUDE USING gist (revision_id WITH =, (prefix::inet) inet_ops WITH &&),
  CHECK (delivery NOT IN ('network','host_routes') OR network_id IS NOT NULL)
);

CREATE TABLE cfg.firewall_rule (
  revision_id bigint NOT NULL REFERENCES cfg.revision(id) ON DELETE CASCADE,
  id          uuid NOT NULL DEFAULT gen_random_uuid(),
  position    integer NOT NULL,
  enabled     boolean NOT NULL DEFAULT true,
  src_zone_id uuid,                        -- NULL = any
  dst_zone_id uuid,                        -- NULL = the router itself
  match       jsonb NOT NULL DEFAULT '{}', -- validated by the API against a JSON schema
  action      text NOT NULL CHECK (action IN ('accept','drop','reject')),
  log         boolean NOT NULL DEFAULT false,
  PRIMARY KEY (revision_id, id),
  UNIQUE (revision_id, position) DEFERRABLE INITIALLY DEFERRED,
  FOREIGN KEY (revision_id, src_zone_id) REFERENCES cfg.zone(revision_id, id),
  FOREIGN KEY (revision_id, dst_zone_id) REFERENCES cfg.zone(revision_id, id)
);

CREATE TABLE cfg.port_forward (
  revision_id bigint NOT NULL REFERENCES cfg.revision(id) ON DELETE CASCADE,
  id          uuid NOT NULL DEFAULT gen_random_uuid(),
  path_id     uuid NOT NULL,
  protocol    text NOT NULL CHECK (protocol IN ('tcp','udp')),
  ext_addr    inet,                        -- NULL = the path's own address
  ext_ports   int4range NOT NULL,
  int_addr    inet NOT NULL,
  int_port    integer NOT NULL CHECK (int_port BETWEEN 1 AND 65535),
  PRIMARY KEY (revision_id, id),
  FOREIGN KEY (revision_id, path_id) REFERENCES cfg.path(revision_id, id)
);

CREATE TABLE cfg.wg_peer (
  revision_id  bigint NOT NULL REFERENCES cfg.revision(id) ON DELETE CASCADE,
  id           uuid NOT NULL DEFAULT gen_random_uuid(),
  interface_id uuid NOT NULL,
  public_key   text NOT NULL CHECK (length(public_key) = 44),
  psk_secret_id uuid,                      -- ops.secret
  endpoint     text,
  allowed_ips  cidr[] NOT NULL,
  keepalive_s  smallint,
  PRIMARY KEY (revision_id, id),
  UNIQUE (revision_id, interface_id, public_key),
  FOREIGN KEY (revision_id, interface_id) REFERENCES cfg.interface(revision_id, id) ON DELETE CASCADE
);

CREATE TABLE cfg.dns_policy (
  revision_id bigint NOT NULL REFERENCES cfg.revision(id) ON DELETE CASCADE,
  id          uuid NOT NULL DEFAULT gen_random_uuid(),
  name        text NOT NULL,
  upstreams   jsonb NOT NULL,              -- DoT servers
  via_path_id uuid,                        -- send queries through this path
  blocklists  text[] NOT NULL DEFAULT '{}',
  split_zones jsonb NOT NULL DEFAULT '{}', -- domain -> resolver
  PRIMARY KEY (revision_id, id),
  FOREIGN KEY (revision_id, via_path_id) REFERENCES cfg.path(revision_id, id)
);
ALTER TABLE cfg.network ADD FOREIGN KEY (revision_id, dns_policy_id)
  REFERENCES cfg.dns_policy(revision_id, id);

-- Settings for optional modules: suricata, crowdsec, docker, caddy, tailscale, frr, vrrp ...
CREATE TABLE cfg.module (
  revision_id bigint NOT NULL REFERENCES cfg.revision(id) ON DELETE CASCADE,
  name        text NOT NULL,
  enabled     boolean NOT NULL DEFAULT false,
  settings    jsonb NOT NULL DEFAULT '{}',
  PRIMARY KEY (revision_id, name)
);
```

### 2.2 Making revisions immutable

```sql
CREATE FUNCTION cfg.reject_frozen() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
  touched bigint[];
BEGIN
  IF TG_OP = 'INSERT' THEN    touched := ARRAY[NEW.revision_id];
  ELSIF TG_OP = 'DELETE' THEN touched := ARRAY[OLD.revision_id];
  ELSE                        touched := ARRAY[OLD.revision_id, NEW.revision_id];
  END IF;
  -- When an old revision is pruned its parent row is already gone, so cascades pass.
  IF EXISTS (SELECT 1 FROM cfg.revision WHERE id = ANY (touched) AND state = 'frozen') THEN
    RAISE EXCEPTION 'revision is frozen';
  END IF;
  RETURN CASE WHEN TG_OP = 'DELETE' THEN OLD ELSE NEW END;
END $$;

DO $$
DECLARE t regclass;
BEGIN
  FOR t IN
    SELECT a.attrelid::regclass FROM pg_attribute a JOIN pg_class c ON c.oid = a.attrelid
    WHERE c.relnamespace = 'cfg'::regnamespace AND c.relkind = 'r' AND a.attname = 'revision_id'
  LOOP
    EXECUTE format('CREATE TRIGGER frozen BEFORE INSERT OR UPDATE OR DELETE ON %s
                    FOR EACH ROW EXECUTE FUNCTION cfg.reject_frozen()', t);
  END LOOP;
END $$;

-- A frozen revision can never become a draft again.
CREATE FUNCTION cfg.keep_frozen() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  IF NEW.state <> 'frozen' OR NEW.doc_sha256 IS DISTINCT FROM OLD.doc_sha256 THEN
    RAISE EXCEPTION 'revision is frozen';
  END IF;
  RETURN NEW;
END $$;
CREATE TRIGGER keep_frozen BEFORE UPDATE ON cfg.revision
  FOR EACH ROW WHEN (OLD.state = 'frozen') EXECUTE FUNCTION cfg.keep_frozen();
```

### 2.3 Operations and telemetry

```sql
CREATE TABLE ops.commit_txn (
  id             uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  from_revision  bigint REFERENCES cfg.revision(id) ON DELETE SET NULL,
  to_revision    bigint REFERENCES cfg.revision(id) ON DELETE SET NULL,
  state          text NOT NULL CHECK (state IN
                 ('validated','armed','applied','confirmed','reverted','failed')),
  timeout_s      smallint NOT NULL DEFAULT 60 CHECK (timeout_s BETWEEN 30 AND 600),
  revert_reason  text,
  started_at     timestamptz NOT NULL DEFAULT now(),
  finished_at    timestamptz
);
-- Public keys allowed to sign changes sent through the cloud (section 8.5).
CREATE TABLE ops.admin_key (
  id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  label         text NOT NULL,
  credential_id bytea NOT NULL UNIQUE,
  public_key    bytea NOT NULL,
  last_counter  bigint NOT NULL DEFAULT 0,
  revoked_at    timestamptz,
  created_at    timestamptz NOT NULL DEFAULT now()
);
ALTER TABLE ops.commit_txn ADD COLUMN signed_by uuid REFERENCES ops.admin_key(id);

-- Only one commit may be in flight.
CREATE UNIQUE INDEX one_open_commit ON ops.commit_txn ((true))
  WHERE state IN ('validated','armed','applied');

-- A mirror of on-disk state, for the UI. The disk is authoritative.
CREATE TABLE ops.active (
  only_row     boolean PRIMARY KEY DEFAULT true CHECK (only_row),
  running_rev  bigint REFERENCES cfg.revision(id),
  confirmed_rev bigint REFERENCES cfg.revision(id)
);

-- Encrypted private keys and tokens. Config refers to them by id.
CREATE TABLE ops.secret (
  id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  purpose     text NOT NULL,
  ciphertext  bytea NOT NULL,   -- key held in the TPM, or in a root-only file
  created_at  timestamptz NOT NULL DEFAULT now()
);

-- Append-only. Each row hashes the previous one, so edits are detectable.
CREATE TABLE ops.audit_log (
  id         bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  at         timestamptz NOT NULL DEFAULT now(),
  actor      text NOT NULL,
  source_ip  inet,
  action     text NOT NULL,
  detail     jsonb NOT NULL DEFAULT '{}',
  prev_hash  bytea NOT NULL,
  row_hash   bytea NOT NULL
);

CREATE TABLE ops.cloud_identity (
  only_row     boolean PRIMARY KEY DEFAULT true CHECK (only_row),
  device_id    uuid NOT NULL,
  org_id       uuid NOT NULL,
  cert_pem     text NOT NULL,
  cert_expires timestamptz NOT NULL,
  last_backup_rev bigint,
  last_backup_at  timestamptz
);

CREATE TABLE tele.sample_1m (
  at      timestamptz NOT NULL,
  metric  text NOT NULL,       -- if.rx_bytes, path.rtt_us, path.loss_pct ...
  object  text NOT NULL,       -- wan0, path:2 ...
  avg     double precision NOT NULL,
  max     double precision NOT NULL,
  PRIMARY KEY (at, metric, object)
) PARTITION BY RANGE (at);     -- daily partitions; old ones are dropped
```

Retention is 14 days on the 2 GB profile and 90 days on larger ones.

**Why secrets are not versioned:** rolling back must not resurrect a revoked key. A secret is deleted only once no kept revision refers to it.

## 3. Dynamic port assignment

### 3.1 Identity

Interface names can change when hardware is added. Each port is therefore bound to its NIC by permanent MAC plus bus path. If only one of the two matches, for example after cloning a VM, the UI asks you to confirm the mapping. An unknown NIC always starts as **Disabled**.

### 3.2 What each role compiles to

All LAN and trunk ports join one VLAN-aware bridge, `br0`. Each network gets a gateway interface such as `br0.20`.

| Role | Bridge | L3 configuration |
|---|---|---|
| **WAN** | Never a member | Own address, path number, routing table, NAT, health checks |
| **LAN** | Member, one untagged VLAN | None on the port; the gateway lives on `br0.<vlan>` |
| **Trunk** | Member, many tagged VLANs, optional untagged | Same as LAN |
| **Disabled** | Removed | Link down, no addresses |

A VLAN on a WAN port, such as an ISP that needs VLAN 7, is a `vlan` interface with role `wan` on a disabled parent. A port used for both WAN VLANs and LAN VLANs is not supported in v1.

### 3.3 Changing a role

Changes run in a fixed order, so a port is never in two roles at once:

1. Load the new firewall ruleset, with the port in no zone. Traffic on it is dropped.
2. Remove old state: DHCP client, addresses, routes, bridge membership, connection tracking entries.
3. Add new state for the new role.
4. Load the final ruleset, with the port in its zone.
5. Start services: DHCP, router advertisements, SQM, health checks.

### 3.4 Validation before commit

thermopylae-os needs **at least two network interfaces**, physical or virtual. The installer refuses to continue with fewer. WAN and LAN VLANs on one port are not supported. A Hetzner Cloud server has one public interface, so it also needs a private network attached. If a NIC fails later, the router keeps running and raises an alert.

A draft is **rejected** if:

- it has no WAN port, or no LAN or trunk port
- no interface would still allow management access
- a WAN port has no path, or a LAN port has no network
- a trunk port carries the same VLAN both tagged and untagged
- a WAN subnet overlaps a LAN subnet
- Tailscale and NetBird are both enabled with overlapping `100.64.0.0/10` ranges
- hardware offload is combined with SQM or IPS on the same path

A draft **warns** if it changes the port you are currently connected through. The suggested timer then rises to 120 seconds, because your computer may need a new DHCP lease.

## 4. Packet marks and routing tables

### 4.1 Mark layout

| Bits | Mask | Use |
|---|---|---|
| 0–7 | `0x000000ff` | Path number, 1 to 250 |
| 8–23 | `0x00ffff00` | Never used by us. Tailscale and NetBird place their marks here |
| 24 | `0x01000000` | Suricata has finished with this flow |
| 25 | `0x02000000` | Accept mark for Docker |
| 26–31 | | Reserved |

Tailscale uses mark `0x80000` with table 52.

NetBird 0.85.2, checked in its source and in a lab:
- Its own sockets and its WireGuard device carry mark `0x1BD00`: bits 8–16, with a low byte of 0. Our path rules (`fwmark N/0xff`) do not match it, so its own traffic follows the main table.
- With its firewall and client routes off, as the router runs it, it sets no other mark, no `ct mark`, no ip rules, and nothing in its table 7120.
- If they were on, it would clash with us, so they stay off and the router checks this at every start:
  - its marks `0x1BD10`–`0x1BD22` use bits 0–7, our path number, and are written without a mask;
  - its rules 105 and 110 (`not fwmark 0x1bd00 lookup 7120`, which compares all 32 bits) would come before our rule 200.

### 4.2 Routing rules

Path *N* uses table *1000 + N*.

```
0      from all lookup local
200    from all lookup main suppress_prefixlength 0
210    not from all fwmark 0x80000/0xff0000 lookup 52 suppress_prefixlength 0
1001   from all fwmark 0x1/0xff  lookup 1001      # WAN1
1002   from all fwmark 0x2/0xff  lookup 1002      # WAN2
1016   from all fwmark 0x10/0xff lookup 1016      # Mullvad
5210+  Tailscale's own rules
32766  from all lookup main                       # default for the router itself
```

- **Rule 200** finds LANs and BGP/OSPF routes first, but ignores default routes. Port-forwarded traffic arriving on WAN2 therefore still reaches the LAN.
- **Rule 210** lets LAN devices reach Tailscale's subnets before path selection. NetBird needs no such rule: with its client routes off, it fills no table.
- Every path table ends in an `unreachable` default. If a tunnel disappears, its traffic stops there instead of reaching the main table.

Rules 1001 and above exist for IPv4 and IPv6. IPv4 `rp_filter` is set to loose, since strict mode breaks multi-WAN. `src_valid_mark` must be 1 so that this check follows the path mark. Otherwise losing WAN1's default route also drops every reply on WAN2.

## 5. Firewall and parallel traffic splitting

### 5.1 How a connection gets its path

1. The **first packet** of a connection is matched against the traffic rules, which select a path group.
2. The group picks a healthy path by weighted hash, and the path number is stored in the connection mark.
3. **Every later packet**, in both directions, restores that mark. Routing follows it.

One connection never moves between WANs, while different connections use all of them at once. A single download cannot exceed the speed of one WAN.

Traffic **arriving** on a WAN gets that WAN's number, so replies leave the way they came in. This is what makes inbound services work on several WANs simultaneously.

**Why not plain kernel ECMP:** when a path fails, ECMP can rehash live flows onto a link with a different public IP, which breaks them. Choosing in nftables gives the same weighting with a fixed choice per connection. Kernel ECMP is still used for BGP/OSPF routes, where no NAT is involved.

### 5.2 Worked example

| Traffic | Path |
|---|---|
| VLAN 30 (IoT) | Mullvad only, blocked if the tunnel is down |
| Host `10.0.20.50` | WAN2 |
| Streaming services, by DNS name | WAN2 |
| SMTP submission, TCP 587 | WAN1, for its fixed IP |
| Everything else | 70% WAN1, 30% WAN2 |

```nft
table inet thermopylae {
  map if_path {
    type ifname : mark
    elements = { "wan0" : 0x01, "wan1" : 0x02, "wg-mullvad" : 0x10 }
  }
  set egress_ifs { type ifname; elements = { "wan0", "wan1", "wg-mullvad" } }
  set lan_ifs    { type ifname; elements = { "br0.10", "br0.20", "br0.30" } }
  set path_egress {
    type mark . ifname
    elements = { 0x01 . "wan0", 0x02 . "wan1", 0x10 . "wg-mullvad" }
  }
  set dns_streaming { type ipv4_addr; flags timeout; }
  set routed_wan0   { type ipv4_addr; flags interval; elements = { 203.0.113.16/29 } }

  flowtable ft {
    hook ingress priority 0
    devices = { "wan0", "wan1", "br0" }
  }

  # --- 1. Choose and restore the path ---
  chain prerouting_mark {
    type filter hook prerouting priority mangle; policy accept;
    ct state new iifname @egress_ifs ct mark set iifname map @if_path
    ct state new iifname @lan_ifs jump choose_path
    meta mark set ct mark & 0x000000ff
  }

  chain choose_path {
    iifname "br0.30" ct mark set 0x10 return
    ip saddr 10.0.20.50 ct mark set 0x02 return
    ip daddr @dns_streaming ct mark set 0x02 return
    tcp dport 587 ct mark set 0x01 return
    jump group_default
  }

  # Regenerated whenever path health changes.
  chain group_default {
    meta nfproto ipv4 ct mark set jhash ip saddr . ip daddr mod 100 map { 0-69 : 0x01, 70-99 : 0x02 }
    meta nfproto ipv6 ct mark set jhash ip6 saddr . ip6 daddr mod 100 map { 0-69 : 0x01, 70-99 : 0x02 }
  }

  # Replies from the router itself leave through the WAN the request used.
  chain output_mark {
    type route hook output priority mangle; policy accept;
    meta mark 0 ct mark & 0x000000ff != 0 meta mark set ct mark & 0x000000ff
  }

  # --- 2. Kill-switch: marked traffic may only leave through its own path ---
  chain egress_guard {
    type filter hook forward priority mangle; policy accept;
    iifname @lan_ifs oifname @egress_ifs meta mark . oifname @path_egress accept
    iifname @lan_ifs oifname @egress_ifs counter drop
    iifname @egress_ifs oifname @egress_ifs counter drop
  }

  # --- 3. Zone policy ---
  chain forward {
    type filter hook forward priority filter; policy drop;
    ct state invalid drop
    tcp flags syn / syn,rst tcp option maxseg size set rt mtu
    ct state established,related ct mark & 0x01000000 == 0x01000000 meta l4proto { tcp, udp } flow add @ft
    ct state established,related jump inspect
    ct status dnat jump inspect
    iifname @lan_ifs oifname @egress_ifs jump inspect
  }

  # With IPS off this chain only accepts, and the flowtable rule drops its mark test.
  chain inspect {
    ct mark & 0x01000000 == 0x01000000 accept
    queue flags bypass to 0-1
  }

  chain input {
    type filter hook input priority filter; policy drop;
    iifname "lo" accept
    ct state established,related accept
    ct state invalid drop
    meta l4proto icmp limit rate 50/second accept
    meta l4proto ipv6-icmp limit rate 200/second accept
    iifname @lan_ifs udp dport { 53, 67, 547 } accept
    iifname @lan_ifs tcp dport { 53, 853 } accept
    iifname "br0.10" tcp dport { 22, 443 } accept
  }

  # --- 4. NAT ---
  chain dstnat {
    type nat hook prerouting priority dstnat; policy accept;
    iifname "wan0" ip daddr 198.51.100.10 tcp dport 8443 dnat ip to 10.0.20.10:443
  }
  chain srcnat {
    type nat hook postrouting priority srcnat; policy accept;
    oifname "wan0" ip saddr @routed_wan0 return
    oifname "wan0" meta nfproto ipv4 snat ip to 198.51.100.10
    oifname { "wan1", "wg-mullvad" } meta nfproto ipv4 masquerade
  }
}
```

A routed public address leaving through WAN2 **is** translated, because WAN2's provider would discard a foreign source address.

### 5.3 Failover

Detection takes about 6 seconds by default (3 failures at 2-second intervals). Each probe is bound to its own path, so a dead WAN cannot look healthy through another one.

When a path fails, `thermo-netd`:

1. Replaces the group chain, so new connections use only healthy paths.
2. Deletes connection tracking entries for the dead path, which also clears its fast-path flows. Clients reconnect at once instead of waiting for a timeout.
3. Moves the main table's default route to a healthy WAN.
4. Records the event.

Returning paths must pass 5 checks. Only new connections move back, so nothing is interrupted.

**Failover is runtime state, not a config change.** It creates no revision, and a rollback does not undo it.

### 5.4 Kill-switch coverage

| Leak | Protection |
|---|---|
| Tunnel goes down | `unreachable` route in the path's table |
| Interface name disappears | `egress_guard` drops any mismatch of mark and interface |
| DNS | Questions to the router from a network or address whose whole traffic uses a VPN go to the VPN's DNS server, through the tunnel |
| IPv6 | Same rules apply. Without IPv6 in the tunnel, IPv6 is rejected |
| Boot | Forward policy is drop before any interface comes up |
| Rule reload | nftables swaps rulesets atomically |
| Rules change while connections are open | Changing rules or groups ends all forwarded connections, because open ones would keep their old path |

A device that uses its own DoH server still sends it through the tunnel, because the whole VLAN is routed there.

### 5.5 Routing by application

nftables cannot recognize applications by itself. The v1 design uses DNS: when Unbound answers a query for `*.netflix.com`, the addresses enter the matching set with the record's lifetime, before the client connects.

Limits: it misses clients using external DNS, and services sharing CDN addresses can be matched together. It is a routing convenience and must not be used as a security control.

### 5.6 IPv6 with several WANs

Each WAN hands out its own prefix, and an ISP drops packets carrying another ISP's addresses. Rules therefore send each source prefix out of its own WAN. When failover or a policy overrides that, the prefix is translated (NPTv6).

### 5.7 Other tables and hooks

| Owner | Where | Note |
|---|---|---|
| CrowdSec bouncer | Own tables | Drops banned sources before our chains |
| XDP filter | Driver level | Same ban list, dropped before a packet buffer is allocated |
| Docker | `ip docker-bridges`, `ip6 docker-bridges` | Our forward policy also applies. The module `br_netfilter` is blocked: it would send LAN frames past path selection. So no networks with `enable_icc=false` |
| Tailscale, NetBird | Own tables | Their interfaces are assigned to a VPN zone |

XDP defaults to on for bare metal and off for VirtIO. On VirtIO it can disable the large-packet offloads that make VM-to-VM traffic fast. Enable it there only after measuring.

### 5.8 SQM

Downloads are shaped on an IFB device, uploads on the WAN itself. `nat` lets CAKE see the real LAN host behind NAT, which per-host fairness depends on.

```
tc qdisc replace dev wan0 root cake bandwidth 47500kbit diffserv4 dual-srchost nat
tc qdisc add dev wan0 clsact
tc filter add dev wan0 ingress matchall action mirred egress redirect dev ifb-wan0
tc qdisc replace dev ifb-wan0 root cake bandwidth 237500kbit besteffort dual-dsthost nat ingress
```

The default is 95% of the measured rate. Multi-queue NICs with 2 or more vCPUs use `cake_mq`.

## 6. Hetzner and routed subnets

### 6.1 Topologies

| Case | WAN address | Routed block | Needs |
|---|---|---|---|
| **A. Cloud or single IP** | `/32`, gateway `172.31.1.1` | None | On-link gateway |
| **B. Dedicated server, host routes** | Private transit address | Block arrives at the Proxmox host, which forwards it | One route on the host |
| **C. Dedicated server, bridged VM** | Additional IP, `/32` | Block routed to that additional IP | Hetzner's virtual MAC set on the VM NIC |
| **D. vSwitch** | Address from the subnet | None, the subnet is on-link | VLAN tag, MTU 1400 |

In case C, the VM **must** use the virtual MAC assigned in Robot. Frames from an unknown MAC can cause an abuse warning or a blocked port.

### 6.2 Case C in detail

WAN `198.51.100.10/32`, provider gateway `198.51.100.1`, block `203.0.113.16/29`:

```
ip addr  add 198.51.100.10/32 dev wan0
ip route add default via 198.51.100.1 dev wan0 onlink src 198.51.100.10 table 1001
ip route add unreachable default metric 4294967295 table 1001

# Host-routed delivery: all 8 addresses are usable.
ip route add 203.0.113.17/32 dev br0.40
ip route add 203.0.113.18/32 dev br0.40

# Unused addresses stop here.
ip route add blackhole 203.0.113.16/29 metric 4294967295

# IPv6
ip -6 addr  add 2001:db8:10::2/128 dev wan0
ip -6 route add default via fe80::1 dev wan0 table 1001
ip -6 route add 2001:db8:10:1::/64 dev br0.40
```

**The blackhole route matters.** Without it, a packet to an unused address follows the default route back to Hetzner, which returns it, until its TTL runs out.

### 6.3 Delivery modes for a block

| Mode | Result | Usable from a `/29` |
|---|---|---|
| `network` | Normal subnet on a VLAN, router holds one address | 5 |
| `host_routes` | One `/32` per server, no broadcast domain | 8 |
| `nat_1to1` | Public address mapped to a private server | 8 |
| `snat_pool` | Outbound connections spread over the block | 8 |

### 6.4 IPv6

- A single `/64` supports automatic addressing on **one** VLAN only. Smaller pieces need static addresses or DHCPv6.
- For several VLANs, request a `/56`, which gives 256 networks.
- If a provider expects the prefix on-link rather than routed, thermopylae-os answers neighbor discovery by proxy. This is a per-path switch, off by default.

### 6.5 High availability

VRRP moves an address by announcing a new MAC. That works on your own LAN, but **not** for Hetzner public IPs, which are tied to a server or MAC in their network. The design is:

- LAN gateways: VRRP between the two routers, with `conntrackd` syncing connections.
- Hetzner WAN: a `keepalived` hook calls the Hetzner API to move the failover IP. Expect this to take noticeably longer than VRRP.
- Elsewhere: BGP through FRRouting where the provider supports it.

Path numbers must match on both routers, because synced connections carry the mark.

## 7. Dead-man's switch

### 7.1 State machine

```
 draft ──> validated ──> armed ──> applied ──┬─> confirmed
               │                             ├─> reverted   (timeout, cancel, failed check, reboot)
               └─> rejected                  └─> failed     (revert itself failed ──> rescue)
```

### 7.2 Files on disk

```
/var/lib/thermopylae/gen/1042/     manifest.json (SHA-256 of each file), config.json,
                               ruleset.nft, kea.json, unbound.conf
/var/lib/thermopylae/confirmed     -> gen/1042
/var/lib/thermopylae/pending.json  from, to, deadline, boot id, nonce
/var/lib/thermopylae/history.jsonl what happened to each change
```

### 7.3 Commit sequence

1. **Validate** the draft: schema, section 3.4 rules, and `nft --check`.
2. **Compile** it to `gen/1043` and flush to disk.
3. **Arm:** `thermo-guard` writes `pending.json`, flushes it, and starts the timer on a clock that ignores time changes. Nothing is applied until it acknowledges.
4. **Apply:** `thermo-netd` applies the generation.
5. **Check automatically:** rules loaded, interfaces exist, management listener answers. A failure reverts at once.
6. **Confirm:** the browser must reach the router over a **new** connection and return the nonce. Existing connections do not count, because they can survive a rule that blocks all new ones.
7. **Finish:** the guard atomically switches the `confirmed` link, deletes `pending.json`, then PostgreSQL is updated.

The UI shows a countdown and asks you to keep or revert the change. Reaching the page alone does not confirm it. On the console, use `thermo confirm` or `thermo rollback`.

### 7.4 Failure cases

| Failure | Result |
|---|---|
| Admin loses access | Timer expires, previous generation restored |
| Power loss or crash before confirming | Boot always loads `confirmed`, so the change is gone |
| `thermo-api` or PostgreSQL dies | Guard still reverts; it depends on neither |
| The browser loses the connection while applying | The browser chose the nonce before, so it can still confirm |
| `thermo-guard` dies | systemd restarts it and it resumes from `pending.json` |
| Confirm arrives as the timer fires | The guard handles events one at a time. Exactly one wins |
| Crash between disk and database update | On start, the database is corrected from disk |
| Revert fails | Rescue config: management on the last known port, WAN closed, console message |
| Second admin commits meanwhile | Rejected while a commit is open |

A lost WAN does not trigger an automatic revert by default, since the cause may be the ISP. "Require internet after change" is available per commit, and is forced on for changes made through the cloud.

### 7.5 What rollback covers

**Covered:** ports, VLANs, addresses, routes, firewall, NAT, VPN, DNS, DHCP and module settings.

**Not covered:** OS version, container data, Homebrew packages, telemetry, issued DHCP leases. Connections broken by a change are not restored, but clients can reconnect.

### 7.6 OS updates and the database

Both OS slots share `/var`. If a new OS migrates the database and then fails to boot, the old OS could be unable to read it. Therefore:

1. `/var/lib/pgsql` is snapshotted before the update reboot.
2. Migrations stay backward compatible with the previous release.
3. If boot falls back, the old slot restores the snapshot if the schema is too new.
4. A PostgreSQL major upgrade runs only **after** the new slot is marked good, with both versions in the image.

## 8. Cloud agent (`thermopylae-os.eu`)

What exists today is smaller: a link that shows the router's state and can start an update, described in [cloud.md](cloud.md). The rest of this section is the plan for backups, changes and repair from afar.

### 8.1 Principles

- **Optional.** An unadopted router has every local feature and contacts nothing.
- **Outbound only**, over TCP 443. No open ports.
- **No remote shell.** The cloud can send only a fixed list of typed commands.
- **Cloud changes need the admin's signature** and use the same timed commit. The cloud only delivers them.
- **Backups are encrypted on the router.** The cloud cannot read them.

### 8.2 Adoption

```
 Admin                  Router                          Cloud
   │── create token ────────────────────────────────────>│  single use, 15 minutes
   │── paste in local UI ─>│                              │
   │                       │ create key (TPM if present)  │
   │                       │── token + CSR ──────────────>│  server checked against pinned CA
   │                       │<── device cert, device ID ───│  valid 30 days
   │                       │── mTLS stream ──────────────>│
   │<── show fingerprint ──│── fingerprint ──────────────>│  admin compares and approves
```

The private key never leaves the router. Certificates renew after half their life. An expired certificate can only be used to request renewal, and that needs approval in the cloud UI.

### 8.3 Messages

| Direction | Type | Purpose |
|---|---|---|
| Up | `Hello`, `Heartbeat` | Version, running revision, health, every 25 s |
| Up | `Telemetry`, `Event` | Summaries and alerts, opt-in |
| Up | `BackupPut` | Encrypted config |
| Down | `ConfigPropose` | Admin-signed config. Creates a draft, then a timed commit |
| Down | `Repair` | Admin-signed quick repair (section 8.6) |
| Up | `Diagnostics` | Port, WAN and health state while in recovery |
| Down | `UpdateOffer` | Points to an image. The router verifies the signature itself |
| Down | `BackupRestore` | Restores a chosen backup |
| Both | `Ack`, `Error` | Every command has an ID, so repeats are harmless |

The transport is a bidirectional gRPC stream over mTLS. Reconnects use random delays, so an outage does not end in thousands of routers reconnecting at once.

**WireGuard is the second transport**, on UDP 443, used when TLS is blocked. Its interface, `thmgmt0`, sits in its own zone, reaches only the agent, and never forwards LAN traffic.

### 8.4 Backups

- Created when a revision is confirmed **and** the router has then been healthy for 10 minutes.
- Signed by the router's key, with an increasing counter so an old backup cannot be passed off as the latest.
- Encrypted for two recipients: the router, for unattended recovery, and your **recovery key**, for replacing dead hardware.

If you lose both the router and the recovery key, the backup is unreadable. The UI must say so during adoption.

### 8.5 Who authorizes a change

Approval comes from the **admin's key**, not from someone standing next to the router. A router that is unreachable from its LAN can still verify a signature that arrives through the cloud.

**At adoption**, the admin registers at least two passkeys or security keys. The router stores their public keys in `ops.admin_key` after the fingerprints are confirmed in the local UI. The cloud can carry signed changes but cannot create them.

**For each change**, the admin signs a hash of: device ID, the revision it is based on, the new config, a counter and an expiry time. The router rejects anything altered, replayed, expired or meant for another device.

| Situation | Authorization | Who confirms the commit |
|---|---|---|
| Router restores its own backup | The router's own signature on that backup | The router, by health checks |
| Correction while in recovery | Admin signature | The router, by health checks |
| Normal change from the cloud | Admin signature | The router, once it is back online through its normal path |
| Change in the local UI | Local login | The admin, as in section 7 |

Every case still uses the timed commit, so a bad correction is undone and the router returns to recovery.

Adding or removing an admin key needs the local UI, the console, or a signature from an existing admin key.

### 8.6 Recovery ladder

| Trigger | Response |
|---|---|
| Management or WAN broken for 5 minutes **after** a recent config or OS change | R1 to R5 |
| WAN broken for 15 minutes with **no** recent change | R4 in connect-only mode: an admin can step in, but nothing is restored automatically |

| Step | Action |
|---|---|
| R1 | Revert a pending change |
| R2 | Re-apply the confirmed generation, in case the live state drifted |
| R3 | Try up to 3 older confirmed generations |
| R4 | Open a fallback path to the cloud and follow the steps below |
| R5 | Rescue config. Keep retrying R4 every few minutes, and wait for an admin |

**Local copies come first** because they are faster and need no network.

**The fallback path in R4** ignores the broken config:

1. Each port that was ever a WAN is tried in turn, with its last working settings and then plain DHCP.
2. Traffic uses a separate routing table, and the sockets are bound to that port.
3. Cloud addresses are stored on the router, so broken DNS does not matter.
4. A wrong clock does not block TLS: time is never taken as earlier than the image build date, and NTP is tried first.
5. Only the agent can use this path. LAN devices cannot.

**Once connected**, the cloud UI shows the router as "In recovery", with diagnostics. The admin can:

- **Restore** a known-good backup. After a recent change, the latest verified one is restored automatically, at most once per 24 hours.
- **Run a quick repair**, such as "set this port to WAN with DHCP", "reset the firewall to defaults" or "go back to revision 1041".
- **Edit the config.** The browser decrypts it with the recovery key, the admin corrects it, then signs it. The cloud service never sees it in readable form.

**This is on by default for adopted routers** and can be turned off. The adoption screen must say that the agent may bypass VPN-only policies for its own traffic.

**What this cannot fix:** the cloud is unreachable if no port can get online at all, for example after an ISP outage, a dead cable, or lost PPPoE or static-IP details. Then the options are the Proxmox or serial console, a USB stick with a signed config, or a local connection to the rescue UI. A router that was never adopted also has no cloud recovery.

### 8.7 If the cloud is compromised

| Attack | Limit |
|---|---|
| Read configs | Backups are encrypted with keys the cloud does not have |
| Push malicious firmware | Images need our signing key, which is in a YubiKey |
| Push a malicious config | Rejected without an admin signature |
| Trick an admin into signing | **Remaining risk.** A hacked web page could show one change and request a signature for another, or steal a recovery key typed into it |
| Reach the LAN | No forwarding from the management tunnel |

To reduce the remaining risk, a small open-source signing app can later show and sign changes outside the website.

## 9. EU data residency

### 9.2 Requirements for our own services

1. The controller, database, backups, logs, email, support desk and monitoring run in EU data centers.
2. They are operated by EU-owned providers. A US-owned provider's EU region keeps data in the EU, but the provider may still face US legal demands.
3. Update downloads and time servers are EU-hosted too, since each request reveals a router's IP address.
4. Every subprocessor is listed publicly, with a data processing agreement available.
5. Images are signed in the EU, with keys in YubiKeys that were made offline. Public CI may build images, but it never holds the signing key or customer data.
6. Cloudflare is a US company. Using it only for DNS exposes no customer data, but it must **not** proxy the controller, because it would then decrypt customer traffic and break the routers' mTLS. For a cleaner EU story, move DNS to an EU provider before launch.

### 9.3 Third-party services on the router

Each module shows who runs it and what it sends, **before** it is enabled.

| Module | What leaves the router | EU default |
|---|---|---|
| DNS | Domain names looked up | Local recursive resolver, or DNS4EU over DoT |
| CrowdSec | Offending IPs, scenario names, machine ID | Signal sharing **off** until the admin opts in. Without it there is no community blocklist |
| Suricata rules | Router IP during download | Fetched through our EU mirror, if the rule license allows it |
| NetBird | Peer and policy data, if its hosted service is used | Offer self-hosted management first |
| Tailscale, ZeroTier | Peer and device data | Available, labelled as non-EU companies |
| Docker Hub, Homebrew | Router IP and package names | Off until used, labelled as non-EU services |
| Commercial VPNs | User traffic | Labelled with the provider's country |

An **EU-only mode** switch blocks the modules labelled non-EU and shows the result on one page. This turns the marketing promise into something a customer can check.

CrowdSec's and NetBird's hosting locations are not confirmed. Ask both companies before labelling them.

## 10. Licensing

| Part | License |
|---|---|
| Router core, local interface, cloud agent, build scripts | AGPL-3.0-or-later |
| Agent protocol and shared schemas | Apache-2.0 |
| Cloud controller (separate repository) | BSL 1.1: source available, not open source |

Other software in the image keeps its own license. Owners can enroll their own Secure Boot keys. Security updates, recovery and export of your own backups are never paywalled.

## 11. Decisions and open questions

**Decided on 2026-12-15:** UEFI only. Kernel 7.3 or newer only. At least two network interfaces. Domain `thermopylae-os.eu`.

## 12. What Phase 3 delivers

**Status on 2026-12-16:** items 1 to 3 work for amd64, except the tests that need daemons (power loss during commit, recovery through a test controller). See the README for what is untested.

1. `mkosi` definitions for both architectures, with kernel build and signing.
2. A CI pipeline (GitHub Actions, as requested, or an EU-hosted Forgejo) producing `.qcow2`, `.vma` and installer ISOs. The `.vma` carries the correct CPU type and EFI settings.
3. Automated VM tests: schema load, `nft --check`, two-WAN failover, kill-switch leak test, power loss during commit, failed-update fallback, and recovery of a misconfigured router through a test controller.
4. RAM measurements against the Phase 1 budget.

Daemon code follows once the image boots and passes those tests.

## 13. User interface

The goal is an interface that someone can use without a manual.

- **Is it fine?** The dashboard answers that at a glance: internet health per WAN, live throughput, top clients, alerts.
- **Ports as a picture.** Click a port to see its state and change its role.
- **Side panels instead of new pages.** Details and edits slide in; the list stays visible.
- **Simple first.** Each form shows the few fields most people need. "Advanced" reveals the rest.
- **Sensible defaults.** A new network gets an address range, DHCP and a firewall zone without asking.
- **Zone matrix for the firewall.** Rows and columns are zones; a cell shows what is allowed.
- **Visible timed commits.** After "Apply", a bar counts down from 60 seconds with **Keep** and **Undo**.
- **Plain words first.** "Use both connections at once", with the technical term in the tooltip.
- **No account needed.** Setup never asks for a cloud login. The same interface works locally and through the cloud.

It ships as static files, so the browser does the drawing and the router's memory budget holds.
