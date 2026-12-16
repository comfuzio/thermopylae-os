-- Each block proves one rule from Phase 2, section 2. Any failure aborts.
\set ON_ERROR_STOP on
CREATE FUNCTION pg_temp.must_fail(stmt text, want text) RETURNS void LANGUAGE plpgsql AS $$
DECLARE msg text; con text;
BEGIN
  BEGIN
    EXECUTE stmt;
  EXCEPTION WHEN OTHERS THEN
    GET STACKED DIAGNOSTICS msg = MESSAGE_TEXT, con = CONSTRAINT_NAME;
    IF msg NOT LIKE '%' || want || '%' AND con NOT LIKE '%' || want || '%' THEN
      RAISE EXCEPTION 'wrong error for [%]: %', stmt, msg;
    END IF;
    RAISE NOTICE 'ok, refused: %', msg;
    RETURN;
  END;
  RAISE EXCEPTION 'accepted but must fail: %', stmt;
END $$;

INSERT INTO ops.nic (id, perm_mac, bus_path, driver) VALUES
  ('00000000-0000-0000-0000-0000000000a1','52:54:00:00:00:01','pci-0000:06:12.0','virtio_net'),
  ('00000000-0000-0000-0000-0000000000a2','52:54:00:00:00:02','pci-0000:06:13.0','virtio_net');
INSERT INTO cfg.revision (origin, author) VALUES ('factory','test');           -- revision 1
INSERT INTO cfg.zone (revision_id,id,name,kind) VALUES
  (1,'00000000-0000-0000-0000-0000000000b1','wan','wan'),
  (1,'00000000-0000-0000-0000-0000000000b2','lan','lan');
INSERT INTO cfg.interface (revision_id,id,name,kind,nic_id,role) VALUES
  (1,'00000000-0000-0000-0000-0000000000c1','wan0','physical','00000000-0000-0000-0000-0000000000a1','wan'),
  (1,'00000000-0000-0000-0000-0000000000c2','lan0','physical','00000000-0000-0000-0000-0000000000a2','trunk');
INSERT INTO cfg.network (revision_id,id,name,vlan_id,zone_id,ipv4_gw) VALUES
  (1,'00000000-0000-0000-0000-0000000000d1','office',10,'00000000-0000-0000-0000-0000000000b2','10.0.10.1/24'),
  (1,'00000000-0000-0000-0000-0000000000d2','iot',30,'00000000-0000-0000-0000-0000000000b2','10.0.30.1/24');
INSERT INTO cfg.port_network VALUES
  (1,'00000000-0000-0000-0000-0000000000c2','00000000-0000-0000-0000-0000000000d1',false),
  (1,'00000000-0000-0000-0000-0000000000c2','00000000-0000-0000-0000-0000000000d2',true);
INSERT INTO cfg.path (revision_id,id,name,path_no,interface_id,zone_id,addressing) VALUES
  (1,'00000000-0000-0000-0000-0000000000e1','isp',1,'00000000-0000-0000-0000-0000000000c1','00000000-0000-0000-0000-0000000000b1','dhcp');
INSERT INTO cfg.path_group (revision_id,id,name,is_default) VALUES
  (1,'00000000-0000-0000-0000-0000000000f1','default',true);

SELECT pg_temp.must_fail($$INSERT INTO cfg.network (revision_id,name,vlan_id,zone_id,ipv4_gw)
  VALUES (1,'clash',40,'00000000-0000-0000-0000-0000000000b2','10.0.10.129/25')$$, 'network_revision_id_ipv4_net');
SELECT pg_temp.must_fail($$UPDATE cfg.port_network SET tagged=false$$, 'one_untagged_network_per_port');
SELECT pg_temp.must_fail($$INSERT INTO cfg.path_group (revision_id,name,is_default) VALUES (1,'second',true)$$, 'one_default_group');
SELECT pg_temp.must_fail($$INSERT INTO cfg.traffic_rule (revision_id,position,dst_ports,group_id)
  VALUES (1,1,'{[443,444)}','00000000-0000-0000-0000-0000000000f1')$$, 'traffic_rule');
SELECT pg_temp.must_fail($$INSERT INTO cfg.interface (revision_id,name,kind) VALUES (1,'bad name','dummy')$$, 'interface_name_check');

-- Freezing.
SELECT pg_temp.must_fail($$UPDATE cfg.revision SET state='frozen' WHERE id=1$$, 'revision');
UPDATE cfg.revision SET state='frozen', doc_sha256=sha256('x') WHERE id=1;
SELECT pg_temp.must_fail($$UPDATE cfg.zone SET name='x' WHERE revision_id=1$$, 'frozen');
SELECT pg_temp.must_fail($$DELETE FROM cfg.port_network WHERE revision_id=1$$, 'frozen');
SELECT pg_temp.must_fail($$INSERT INTO cfg.module (revision_id,name) VALUES (1,'caddy')$$, 'frozen');
SELECT pg_temp.must_fail($$UPDATE cfg.revision SET state='draft' WHERE id=1$$, 'frozen');

-- The same network may exist in the next revision, and an old one can be pruned.
INSERT INTO cfg.revision (parent_id, origin, author) VALUES (1,'local','test');  -- revision 2
INSERT INTO cfg.zone SELECT 2, id, name, kind FROM cfg.zone WHERE revision_id=1;
INSERT INTO cfg.network (revision_id,id,name,vlan_id,zone_id,ipv4_gw)
  SELECT 2,id,name,vlan_id,zone_id,ipv4_gw FROM cfg.network WHERE revision_id=1;
INSERT INTO ops.commit_txn (from_revision,to_revision,state) VALUES (1,2,'armed');
SELECT pg_temp.must_fail($$INSERT INTO ops.commit_txn (state) VALUES ('validated')$$, 'one_open_commit');
DELETE FROM cfg.revision WHERE id=1;
DO $$ BEGIN
  IF EXISTS (SELECT 1 FROM cfg.network WHERE revision_id=1) THEN RAISE EXCEPTION 'prune left rows'; END IF;
  IF (SELECT count(*) FROM cfg.network WHERE revision_id=2) <> 2 THEN RAISE EXCEPTION 'copy lost rows'; END IF;
END $$;
\echo DB TESTS PASSED
