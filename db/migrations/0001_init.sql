-- thermopylae-os configuration schema, version 1 (Phase 2, section 2).
-- SPDX-License-Identifier: AGPL-3.0-or-later
-- Forward-only: later changes go in a new numbered file.
-- The caller wraps each file in one transaction.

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

